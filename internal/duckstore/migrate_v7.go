package duckstore

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/record"
)

// The one-time conversion from schema 6 to 7 (cmd/loghorn-migrate-v7). It
// writes a new folder and never changes the old one.

// v7Alias is the catalog ConvertV7 attaches the copied DuckDB file as.
const v7Alias = "v7_db"

// v6Columns are the names of schema 6's columns, in order: today's without
// the standard ones.
func v6Columns() []string {
	var out []string
	for _, c := range columns[:len(columns)-len(record.StandardColumns)] {
		out = append(out, c.name)
	}
	return out
}

// v6Archive is the query of the archive at path, with schema 6's columns.
func v6Archive(path string) string {
	cols := strings.Replace(strings.Join(v6Columns(), ", "), "attributes", "CAST(attributes AS JSON) AS attributes", 1)
	return "SELECT " + cols + " FROM read_parquet(" + lit(path) + ")"
}

// v7Rows is the query of src's rows (schema 6's columns) with today's
// columns, the standard ones read from attributes. They come from one list
// extraction per row: one per path ran out of memory.
func v7Rows(src string) string {
	var ptrs, std []string
	for _, c := range record.StandardColumns {
		x := attrIdentitySQL(c.Name)
		if !c.Resource {
			ptrs = append(ptrs, lit(jsonPointer(c.Name)))
			x = jsonConv("js["+itoa(len(ptrs))+"]", standardField(c))
		}
		std = append(std, x+" AS "+ident(c.Name))
	}
	old := strings.Join(v6Columns(), ", ")
	return "SELECT " + old + ", " + strings.Join(std, ", ") +
		" FROM (SELECT " + old + ", json_extract(attributes, [" + strings.Join(ptrs, ", ") + "]) AS js FROM (" + src + "))"
}

// ConvertV7 writes the records of the schema 6 data folder from to the new
// folder to, at schema 7, with a line per file to progress. The caller holds
// from's lock. from is only read; to must be missing or empty. It refuses a
// folder it can't convert whole before it writes anything; an error after
// that leaves to as it is, and says so.
func ConvertV7(from, to string, progress io.Writer) (err error) {
	from, to, err = v7Folders(from, to)
	if err != nil {
		return err
	}
	e, err := open(config.Input{}, nil)
	if err != nil {
		return err
	}
	spill := filepath.Join(to, ".duckdb-tmp")
	started := false
	defer func() {
		err = errors.Join(err, e.closeDB())
		if started {
			err = errors.Join(err, os.RemoveAll(spill))
		}
		if err != nil && started {
			err = fmt.Errorf("%w\nthe conversion is not complete: delete %s and start again (%s is unchanged)", err, to, from)
		}
	}()
	archives, err := e.checkV6Folder(from)
	if err != nil {
		return err
	}

	started = true
	if err := os.MkdirAll(filepath.Join(to, ArchiveDir), 0o700); err != nil {
		return err
	}
	if err := e.exec("SET temp_directory = " + lit(spill)); err != nil {
		return err
	}
	line := func(name string, before, after int64, start time.Time) {
		fmt.Fprintf(progress, "%-50s %12d -> %12d bytes %7.1f s\n", name, before, after, time.Since(start).Seconds())
	}
	for _, a := range archives {
		start, name := time.Now(), filepath.Base(a.path)
		n, err := e.convertArchive(a.path, filepath.Join(to, ArchiveDir, name))
		if err != nil {
			return fmt.Errorf("%s: %s", name, firstLine(err)) // the rest is a long query
		}
		line(name, a.bytes, n, start)
	}
	if err := syncFile(filepath.Join(to, ArchiveDir)); err != nil {
		return err
	}
	// The DuckDB file last: a folder without one is plainly not complete.
	start := time.Now()
	before, after, err := e.convertFile(from, to)
	if err != nil {
		return fmt.Errorf("%s: %s", FileName, firstLine(err))
	}
	line(FileName, before, after, start)
	if err := syncFile(to); err != nil {
		return err
	}
	f, t, old := shellQuote(from), shellQuote(to), shellQuote(from+".schema6")
	fmt.Fprintf(progress, `
Converted. %s is unchanged. Check the new folder:

  loghorn-migrate-v7 -check -before %s -after %s

Then, with loghorn serve stopped, put it in place. The other files of the
data folder stay where they are:

  mkdir %s &&
  mv %s/%s %s/%s* %s/ &&
  mv %s/%s %s/%s* %s/
`, from, f, t, old, f, ArchiveDir, f, FileName, old, t, ArchiveDir, t, FileName, f)
	return nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// v7Folders are from and to as absolute paths, refused unless to is missing
// or empty and apart from from.
func v7Folders(from, to string) (string, string, error) {
	if from == "" || to == "" {
		return "", "", errors.New("two folders are needed")
	}
	from, err := filepath.Abs(from)
	if err != nil {
		return "", "", err
	}
	if to, err = filepath.Abs(to); err != nil {
		return "", "", err
	}
	src, err := os.Stat(from)
	if err != nil {
		return "", "", err
	}
	// to's nearest existing folder and those above it, links resolved, are
	// compared as files: a path can name one folder in several ways.
	at := to
	for {
		if _, err := os.Stat(at); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) || filepath.Dir(at) == at {
			return "", "", err
		}
		at = filepath.Dir(at)
	}
	if at, err = filepath.EvalSymlinks(at); err != nil {
		return "", "", err
	}
	for {
		fi, err := os.Stat(at)
		if err != nil {
			return "", "", err
		}
		if os.SameFile(fi, src) {
			return "", "", fmt.Errorf("%s is %s or inside it: name a folder apart from it", to, from)
		}
		if filepath.Dir(at) == at {
			break
		}
		at = filepath.Dir(at)
	}
	entries, err := os.ReadDir(to)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", "", err
	}
	if len(entries) > 0 {
		return "", "", fmt.Errorf("%s is not empty", to)
	}
	return from, to, nil
}

// checkV6Folder lists dir's archives, superseded ones too, and fails unless
// dir is a whole schema 6 store with no commit or import under way. It
// changes nothing.
func (e *Engine) checkV6Folder(dir string) ([]archiveFile, error) {
	const settle = "start and stop the loghorn that wrote this folder, then convert it"
	for _, sub := range []string{ArchiveDir, ImportDir} {
		entries, err := os.ReadDir(filepath.Join(dir, sub))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		for _, en := range entries {
			name := en.Name()
			if sub == ArchiveDir && strings.HasPrefix(name, "commit-") && strings.HasSuffix(name, ".json") {
				return nil, fmt.Errorf("%s: an archive commit was cut off: %s", filepath.Join(dir, sub, name), settle)
			}
			if _, ok := importN(name); ok && sub == ImportDir {
				return nil, fmt.Errorf("%s: an import is not published: %s", filepath.Join(dir, sub, name), settle)
			}
		}
	}
	archives, err := readArchives(dir)
	if err != nil {
		return nil, err
	}
	files, err := e.fileVersions(dir, archives)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if f.version != 6 {
			return nil, fmt.Errorf("%s is at schema %d, not 6", f.path, f.version)
		}
	}
	if len(files) != len(archives)+1 {
		return nil, fmt.Errorf("no records in %s", filepath.Join(dir, FileName))
	}
	return archives, nil
}

// convertArchive writes the schema 6 archive from to the new file to, checks
// that it holds from's rows, and returns its size.
func (e *Engine) convertArchive(from, to string) (int64, error) {
	kv, err := e.archiveKV(from)
	if err != nil {
		return 0, err
	}
	var extra []string
	if c, ok := kv[kvCommitKey]; ok {
		extra = []string{kvCommitKey, c}
	}
	src := v7Rows(v6Archive(from))
	if err := e.exportParquet(e.wc, src, to, kvMetadata(SchemaVersion, extra...)); err != nil {
		return 0, err
	}
	if err := e.compareRows(e.wc, src, archiveSelect([]string{to})); err != nil {
		return 0, err
	}
	return finishFile(to)
}

// archiveKV is the Parquet metadata loghorn gave the archive at path, but
// for its schema version.
func (e *Engine) archiveKV(path string) (map[string]string, error) {
	rows, err := e.wc.QueryContext(bg, "SELECT decode(key), decode(value) FROM parquet_kv_metadata("+lit(path)+")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if k != kvVersionKey {
			out[k] = v
		}
	}
	return out, rows.Err()
}

// convertFile copies from's DuckDB file to to, with its write-ahead log, and
// gives the copy's records today's columns; its other tables stay as they
// are. It returns the sizes before and after.
func (e *Engine) convertFile(from, to string) (before, after int64, err error) {
	entries, err := os.ReadDir(from)
	if err != nil {
		return 0, 0, err
	}
	for _, en := range entries {
		// DuckDB keeps .wal beside the file, and after a crash in a
		// checkpoint .wal.checkpoint or .wal.recovery too.
		if name := en.Name(); name == FileName || strings.HasPrefix(name, FileName+".wal") {
			n, err := copyFile(filepath.Join(from, name), filepath.Join(to, name))
			if err != nil {
				return 0, 0, err
			}
			before += n
		}
	}
	path := filepath.Join(to, FileName)
	if err := e.exec("ATTACH " + lit(path) + " AS " + ident(v7Alias)); err != nil {
		return 0, 0, err
	}
	const newTable = "records_v7"
	old, new := ident(v7Alias)+".main."+recordsTable, ident(v7Alias)+".main."+newTable
	src := v7Rows("SELECT " + strings.Join(v6Columns(), ", ") + " FROM " + old)
	convert := func() error {
		for _, q := range []string{tableDDL(new), "INSERT INTO " + new + " (" + columnList() + ") " + src} {
			if err := e.exec(q); err != nil {
				return err
			}
		}
		if err := e.compareRows(e.wc, src, "SELECT * FROM "+new); err != nil {
			return err
		}
		for _, q := range []string{"DROP TABLE " + old, "ALTER TABLE " + new + " RENAME TO " + recordsTable} {
			if err := e.exec(q); err != nil {
				return err
			}
		}
		return e.stampFile(v7Alias, SchemaVersion)
	}
	if err := e.exec("BEGIN TRANSACTION"); err != nil {
		return 0, 0, err
	}
	if err := convert(); err != nil {
		e.exec("ROLLBACK")
		return 0, 0, err
	}
	for _, q := range []string{"COMMIT", "CHECKPOINT " + ident(v7Alias), "DETACH " + ident(v7Alias)} {
		if err := e.exec(q); err != nil {
			return 0, 0, err
		}
	}
	after, err = finishFile(path)
	return before, after, err
}

// copyFile copies from to the new file to, for its owner only.
func copyFile(from, to string) (n int64, err error) {
	in, err := os.Open(from)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	n, err = io.Copy(out, in)
	return n, errors.Join(err, out.Close())
}

// finishFile makes the file at path its owner's only, puts it on disk and
// returns its size.
func finishFile(path string) (int64, error) {
	if err := os.Chmod(path, 0o600); err != nil {
		return 0, err
	}
	if err := syncFile(path); err != nil {
		return 0, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}
