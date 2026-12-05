package duckstore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jimbeveridge/loghorn/internal/record"
)

// ArchiveDir is the directory beside the database file holding the
// Parquet archives of closed days: one file per day, logs and spans alike.
const ArchiveDir = "duckdb-archive"

// archivePrefix starts every archive's name: records-YYYY-MM-DD.parquet.
const archivePrefix = "records-"

type archiveFile struct {
	day  int
	path string
}

type archiveState struct {
	files   []archiveFile
	lastDay int // the latest day written (writer); 0 until Archive runs
}

// dayOf is the day number in an _id.
func dayOf(id int) int { return id >> 32 }

// dayName is a day number's date, YYYY-MM-DD.
func dayName(day int) string { return time.Unix(int64(day)*86400, 0).UTC().Format("2006-01-02") }

func (e *Engine) archiveDir() string { return filepath.Join(e.files.Dir, ArchiveDir) }

func (e *Engine) archivePath(day int) string {
	return filepath.Join(e.archiveDir(), archivePrefix+dayName(day)+".parquet")
}

// loadArchives lists the archives in the files' directory. The writer
// removes exports a crash left unfinished.
func (e *Engine) loadArchives() error {
	files, err := listArchives(e.archiveDir())
	if err != nil {
		return err
	}
	e.arch.files = files
	return nil
}

// listArchives lists the archives in dir, oldest first, removing exports a
// crash left unfinished. A missing dir has none.
func listArchives(dir string) ([]archiveFile, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []archiveFile
	for _, en := range entries {
		name := en.Name()
		if strings.HasSuffix(name, ".parquet.tmp") {
			os.Remove(filepath.Join(dir, name))
			continue
		}
		rest, ok := strings.CutPrefix(name, archivePrefix)
		if !ok || !strings.HasSuffix(rest, ".parquet") {
			continue
		}
		d, err := time.Parse("2006-01-02", strings.TrimSuffix(rest, ".parquet"))
		if err != nil {
			continue
		}
		files = append(files, archiveFile{int(d.Unix() / 86400), filepath.Join(dir, name)})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	return files, nil
}

// archiveSelect reads Parquet archives with the tables' columns.
func archiveSelect(paths []string) string {
	q := make([]string, len(paths))
	for i, p := range paths {
		q[i] = lit(p)
	}
	cols := strings.Replace(columnList(), "attributes", "CAST(attributes AS JSON) AS attributes", 1)
	return "SELECT " + cols + " FROM read_parquet([" + strings.Join(q, ", ") + "], union_by_name = true)"
}

// archiveSelects reads the archives for all_records. An archive whose day
// still has rows in a hot table (a crash between publishing it and deleting
// them) leaves out the rows it shares with them, so nothing is read twice.
func (e *Engine) archiveSelects() []string {
	var out, plain, overlap []string
	hot, known := e.hotDays()
	for _, f := range e.arch.files {
		if hot[f.day] || !known { // unknown: any archive may overlap
			overlap = append(overlap, f.path)
		} else {
			plain = append(plain, f.path)
		}
	}
	if len(plain) > 0 {
		out = append(out, archiveSelect(plain))
	}
	if len(overlap) > 0 {
		out = append(out, archiveSelect(overlap)+" WHERE _id NOT IN ("+e.hotIDs()+")")
	}
	return out
}

// hotIDs selects the ids in the tables (file and memory).
func (e *Engine) hotIDs() string {
	q := make([]string, len(e.parts))
	for i, p := range e.parts {
		q[i] = "SELECT _id FROM " + p.ref()
	}
	return strings.Join(q, " UNION ALL ")
}

// hotDays are the days with rows in a table; ok is false when they can't be
// read.
func (e *Engine) hotDays() (days map[int]bool, ok bool) {
	out := map[int]bool{}
	if e.failHotDays {
		return out, false
	}
	rows, err := e.wc.QueryContext(bg, "SELECT DISTINCT _id >> 32 FROM ("+e.hotIDs()+")")
	if err != nil {
		return out, false
	}
	defer rows.Close()
	for rows.Next() {
		var d int
		if rows.Scan(&d) != nil {
			return out, false
		}
		out[d] = true
	}
	return out, rows.Err() == nil
}

// Archive moves every closed day (before today) from the database file to
// Parquet, then deletes archives older than today − KeepDays (writer only).
// A day whose export fails or doesn't validate stays in the files, with a
// warning, and is tried again next time.
func (e *Engine) Archive(today int) error {
	if e.files == nil {
		return nil
	}
	e.wmu.Lock()
	defer e.wmu.Unlock()
	return e.archive(today)
}

// archiveAtMidnight archives the closed days when batch reaches a later day
// than any written before. Writer side, after the batch is written.
func (e *Engine) archiveAtMidnight(batch []record.Record) {
	if e.files == nil || e.arch.lastDay == 0 {
		return
	}
	d := 0
	for _, r := range batch {
		d = max(d, dayOf(r.Seq))
	}
	if d > e.arch.lastDay {
		e.archive(d)
	}
}

func (e *Engine) archive(today int) error {
	e.arch.lastDay = max(e.arch.lastDay, today)
	if e.failed {
		return nil // the files aren't being written: leave them be
	}
	if err := os.MkdirAll(e.archiveDir(), 0o700); err != nil {
		e.warnOnce("loghorn: DuckDB archive: " + err.Error())
		return err
	}
	var errs []error
	if p := e.dest; p.file {
		for _, d := range e.closedDays(p, today) {
			if err := e.archiveDay(p, d); err != nil {
				e.warnOnce(fmt.Sprintf("loghorn: DuckDB archive of %s failed (%s); its records stay in %s", dayName(d), firstLine(err), FileName))
				errs = append(errs, err)
			}
		}
	}
	e.schemaMu.Lock()
	defer e.schemaMu.Unlock()
	e.expireArchives(today)
	if err := e.rebuildViews(); err != nil {
		errs = append(errs, err)
	}
	// Rows moved and tallies expired: a schema cached since the last write
	// is out of date.
	e.version.Add(1)
	return errors.Join(errs...)
}

func (e *Engine) closedDays(p *part, today int) []int {
	rows, err := e.wc.QueryContext(bg, "SELECT DISTINCT _id >> 32 AS d FROM "+p.ref()+" WHERE _id < ? ORDER BY d", int64(today)<<32)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var d int
		if rows.Scan(&d) == nil {
			out = append(out, d)
		}
	}
	return out
}

// archiveDay exports one day of p, with any rows of an earlier archive of
// that day it doesn't have, to a temporary file; checks the file holds
// exactly those rows; publishes it; and deletes the day's rows from p.
func (e *Engine) archiveDay(p *part, day int) error {
	path := e.archivePath(day)
	tmp := path + ".tmp"
	os.Remove(tmp)
	lo, hi := int64(day)<<32, int64(day+1)<<32
	src := fmt.Sprintf("SELECT %s FROM %s WHERE _id >= %d AND _id < %d", columnList(), p.ref(), lo, hi)
	if _, err := os.Stat(path); err == nil {
		src += " UNION ALL " + archiveSelect([]string{path}) + " WHERE _id NOT IN (SELECT _id FROM " + p.ref() + ")"
	}
	err := e.exec("COPY (" + src + " ORDER BY _id) TO " + lit(tmp) + " (FORMAT parquet, COMPRESSION zstd" + kvMetadata(SchemaVersion) + ")")
	if err == nil {
		err = e.validateRows(src, tmp, true)
	}
	if err == nil {
		err = syncFile(tmp)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	os.Chmod(tmp, 0o600)
	// Readers wait while the archive replaces any earlier one, the rows
	// leave the file and the view starts reading the archive whole.
	e.schemaMu.Lock()
	defer e.schemaMu.Unlock()
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	// The rename must be on disk before the rows leave the file.
	if err := syncFile(e.archiveDir()); err != nil {
		return err
	}
	if !e.hasArchive(path) {
		e.arch.files = append(e.arch.files, archiveFile{day, path})
	}
	if err := e.exec("DELETE FROM "+p.ref()+" WHERE _id >= ? AND _id < ?", lo, hi); err != nil {
		return err
	}
	return e.rebuildViews()
}

func (e *Engine) hasArchive(path string) bool {
	for _, f := range e.arch.files {
		if f.path == path {
			return true
		}
	}
	return false
}

// validateRows compares the rows of query src with the Parquet file: the
// count, the ids, and hashes of every _raw, and of every attributes when
// attrs is set (a migration may change attributes, so it doesn't compare
// them).
func (e *Engine) validateRows(src, file string, attrs bool) error {
	return e.compareRows(src, archiveSelect([]string{file}), attrs)
}

// compareRows compares the rows of queries src and dst as validateRows does.
func (e *Engine) compareRows(src, dst string, attrs bool) error {
	if e.failArchive {
		return errors.New("validation refused (test)")
	}
	agg := "SELECT count(*), min(_id), max(_id), sum(_id), bit_xor(hash(_raw))"
	if attrs {
		agg += ", bit_xor(hash(CAST(attributes AS VARCHAR)))"
	} else {
		agg += ", NULL"
	}
	agg += " FROM "
	var a, b [6]any
	if err := e.wc.QueryRowContext(bg, agg+"("+src+")").Scan(&a[0], &a[1], &a[2], &a[3], &a[4], &a[5]); err != nil {
		return err
	}
	if err := e.wc.QueryRowContext(bg, agg+"("+dst+")").Scan(&b[0], &b[1], &b[2], &b[3], &b[4], &b[5]); err != nil {
		return err
	}
	if fmt.Sprint(a) != fmt.Sprint(b) {
		return fmt.Errorf("rows don't match their source: %v, want %v", b, a)
	}
	return nil
}

// syncFile flushes a file or directory to disk.
func syncFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// expireArchives deletes archives, tallies and _instances rows of days before today −
// KeepDays. Called with schemaMu held: the view is rebuilt next.
func (e *Engine) expireArchives(today int) {
	cutoff := today - e.files.KeepDays
	keep := e.arch.files[:0]
	for _, f := range e.arch.files {
		if f.day < cutoff {
			os.Remove(f.path)
			continue
		}
		keep = append(keep, f)
	}
	e.arch.files = keep
	for _, p := range e.parts {
		if p.file && p.writable {
			if err := e.exec("DELETE FROM "+p.fieldsRef()+" WHERE day < ?", cutoff); err != nil {
				e.warnOnce("loghorn: DuckDB: " + firstLine(err))
			}
			// A record id carries its arrival day in its high 32 bits.
			if err := e.exec("DELETE FROM "+p.instancesRef()+" WHERE last_id < ?", int64(cutoff)<<32); err != nil {
				e.warnOnce("loghorn: DuckDB: " + firstLine(err))
			}
		}
	}
}
