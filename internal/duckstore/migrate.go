package duckstore

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/record"
)

// MigrateOptions says where the stored files are and how to report.
type MigrateOptions struct {
	Dir string
	// Progress receives the progress lines; nil is silent.
	Progress io.Writer
	// Live: Progress is a terminal, so the current file's line also counts
	// records, redrawn in place.
	Live bool
	// Now is the clock (nil: time.Now).
	Now func() time.Time
}

// step takes stored rows from version from to from+1. oldRows is a SELECT
// over one file's rows in version from's layout; apply writes every one of
// them, changed, through put (in batches, see recordBatches). A step that
// re-normalizes _raw must carry over the values _raw can't reproduce: _id,
// _time, _time_inherited, _source, the app key and the run id (runIDSQL),
// as Rebuild does. put takes
// records and stores them with row(), the current layout: a chain of more
// than one step must give each earlier step its own layout.
type step struct {
	from  int
	apply func(e *Engine, oldRows string, put func([]record.Record) error) error
}

// steps are the migrations Migrate runs, one per version below
// SchemaVersion.
var steps = []step{{from: 1, apply: renormalizeV1}}

// migrator migrates the stored files to version target.
type migrator struct {
	target int
	steps  []step
	// failAfterFiles, when set, fails the file after this many files have
	// been migrated (tests), once it has been written and before it replaces
	// the old one.
	failAfterFiles int
}

// migrateBatch is how many rows recordBatches reads at a time.
var migrateBatch = 20_000

// Migrate brings the stored files in o.Dir (the DuckDB file and the Parquet
// archives) to SchemaVersion. It reads every file's version first, and when
// any is newer returns a *NewerSchemaError having changed nothing. It then
// migrates each file below SchemaVersion on its own: the archives, oldest
// first, then the DuckDB file, whose field tallies cover the archived days.
// A file replaces its old self only once it is complete and validated, so a
// failure (a *MigrationError) leaves every file at the old version or the
// new, and the next call migrates only what's left. With nothing to migrate
// it prints and changes nothing. The caller holds the data folder's lock.
func Migrate(in config.Input, warn func(string), o MigrateOptions) error {
	return migrator{target: SchemaVersion, steps: steps}.run(in, warn, o)
}

func (m migrator) run(in config.Input, warn func(string), o MigrateOptions) error {
	// Its own engine, never hardened: the configuration isn't locked, and
	// the engine reads and writes only o.Dir's files.
	e, err := open(in, warn)
	if err != nil {
		return err
	}
	defer e.closeDB()
	if o.Now == nil {
		o.Now = time.Now
	}
	files, err := e.storedFiles(o.Dir)
	if err != nil {
		return err
	}
	if err := newer(files, m.target); err != nil {
		return err
	}
	var todo []storedFile
	for _, f := range files {
		if f.version < m.target {
			todo = append(todo, f)
		}
	}
	if len(todo) == 0 {
		return nil
	}
	// Spill beside the files, as the store's engine does, not into the
	// working directory.
	if err := e.exec("SET temp_directory = " + lit(filepath.Join(o.Dir, ".duckdb-tmp"))); err != nil {
		return err
	}
	p := &progress{w: o.Progress, live: o.Live, dir: o.Dir, now: o.Now, total: len(todo)}
	defer p.clear()
	start := o.Now()
	p.header(m.target)
	for i, f := range todo {
		var err error
		if f.archive {
			p.begin(i+1, f.path, -1)
			err = m.migrateArchive(e, f, p, i)
		} else {
			err = m.migrateFile(e, f, p, i)
		}
		if err != nil {
			if p.live {
				p.printf("\n")
			}
			return &MigrationError{File: f.path, Err: err, to: m.target}
		}
		p.end()
	}
	p.printf("loghorn: upgrade done in %s\n", fmtDuration(o.Now().Sub(start)))
	return nil
}

// failHere is the failAfterFiles test hook for file i (0-based).
func (m migrator) failHere(i int) error {
	if m.failAfterFiles > 0 && i == m.failAfterFiles {
		return errors.New("migration refused (test)")
	}
	return nil
}

// chain runs the steps from version from to m.target over oldRows, each
// step reading the previous one's output (an in-memory table), the last
// writing through put.
func (m migrator) chain(e *Engine, from int, oldRows string, put func([]record.Record) error) error {
	src := oldRows
	for v := from; v < m.target; v++ {
		var s *step
		for i := range m.steps {
			if m.steps[i].from == v {
				s = &m.steps[i]
			}
		}
		if s == nil {
			return fmt.Errorf("no migration from schema %d", v)
		}
		out := put
		var next string
		if v+1 < m.target {
			name := "mig_v" + itoa(v+1)
			next = "memory.main." + name
			if err := e.exec("DROP TABLE IF EXISTS " + next); err != nil {
				return err
			}
			if err := e.exec(tableDDL(next)); err != nil {
				return err
			}
			defer e.exec("DROP TABLE IF EXISTS " + next)
			out = func(recs []record.Record) error { return e.appendTo("memory", name, recs) }
		}
		if err := s.apply(e, src, out); err != nil {
			return err
		}
		src = "SELECT * FROM " + next
	}
	return nil
}

// migrateArchive rewrites one archive: its rows through the steps into an
// in-memory table, then to a temporary file beside it with the new stamp;
// once that holds the same rows (validateRows, without attributes) and is
// on disk, it replaces the archive.
func (m migrator) migrateArchive(e *Engine, f storedFile, p *progress, i int) error {
	const name = "mig_out"
	ref := "memory.main." + name
	tmp := f.path + ".tmp"
	os.Remove(tmp)
	if err := e.exec("DROP TABLE IF EXISTS " + ref); err != nil {
		return err
	}
	if err := e.exec(tableDDL(ref)); err != nil {
		return err
	}
	defer e.exec("DROP TABLE IF EXISTS " + ref)
	put := func(recs []record.Record) error {
		if err := e.appendTo("memory", name, recs); err != nil {
			return err
		}
		p.add(len(recs))
		return nil
	}
	old := "SELECT * FROM read_parquet(" + lit(f.path) + ")"
	err := m.chain(e, f.version, old, put)
	if err == nil {
		err = m.failHere(i)
	}
	// The rewrite keeps the file's name and its commit and producer.
	var kv []string
	if err == nil {
		kv, err = e.archiveKV(f.path, kvCommitKey, kvProducerKey)
	}
	if err == nil {
		err = e.exec("COPY (SELECT " + columnList() + " FROM " + ref + " ORDER BY _id) TO " + lit(tmp) + " (FORMAT parquet, COMPRESSION zstd" + kvMetadata(m.target, kv...) + ")")
	}
	if err == nil {
		err = e.validateRows(old, tmp, false)
	}
	if err == nil {
		err = syncFile(tmp)
	}
	if err == nil {
		err = os.Chmod(tmp, 0o600)
	}
	if err == nil {
		err = os.Rename(tmp, f.path)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return syncFile(filepath.Dir(f.path))
}

// migAlias is the catalog the migration attaches the DuckDB file as.
const migAlias = "loghorn_migrate"

// migrateFile rewrites the DuckDB file's tables in one transaction: a new
// records table filled through the steps and validated against the old one
// replaces it, the field tallies are rebuilt from the new rows and the
// (already migrated) archives, and the stamp is set. A failure rolls it all
// back.
func (m migrator) migrateFile(e *Engine, f storedFile, p *progress, i int) (err error) {
	if err := e.exec("ATTACH " + lit(f.path) + " AS " + ident(migAlias)); err != nil {
		return errors.New(firstLine(err))
	}
	defer func() {
		if derr := e.exec("DETACH " + ident(migAlias)); err == nil && derr != nil {
			err = derr
		}
	}()
	// estimated_size is only the progress total: it still counts rows that
	// archiving deleted until DuckDB compacts the table, so it can exceed the
	// rows copied. Tests must not assert exact progress counts.
	var n int64
	if err := e.wc.QueryRowContext(bg, "SELECT coalesce(sum(estimated_size), 0) FROM duckdb_tables() WHERE database_name = ? AND schema_name = 'main' AND table_name = ?", migAlias, recordsTable).Scan(&n); err != nil {
		return err
	}
	p.begin(i+1, f.path, n)
	if err := e.exec("BEGIN TRANSACTION"); err != nil {
		return err
	}
	if err := m.fillFile(e, f, p, i); err != nil {
		e.exec("ROLLBACK") // fails harmlessly when DuckDB already aborted it
		return err
	}
	if err := e.exec("COMMIT"); err != nil {
		e.exec("ROLLBACK")
		return err
	}
	// Committed is migrated (the write-ahead log holds it), so a failed
	// checkpoint only leaves the log for the next open to replay.
	e.exec("CHECKPOINT " + ident(migAlias))
	return nil
}

// fillFile is migrateFile's transaction.
func (m migrator) fillFile(e *Engine, f storedFile, p *progress, i int) error {
	pt := &part{alias: migAlias, writable: true, file: true}
	const newName = "records_new"
	newRef := ident(migAlias) + ".main." + newName
	if err := e.exec(tableDDL(newRef)); err != nil {
		return err
	}
	tl := tallies{}
	put := func(recs []record.Record) error {
		if err := e.appendTo(migAlias, newName, recs); err != nil {
			return err
		}
		tl.add(recs)
		p.add(len(recs))
		return nil
	}
	old := "SELECT * FROM " + pt.ref()
	if err := m.chain(e, f.version, old, put); err != nil {
		return err
	}
	if err := m.failHere(i); err != nil {
		return err
	}
	if err := e.compareRows(old, "SELECT * FROM "+newRef, false); err != nil {
		return err
	}
	for _, q := range []string{
		"DROP TABLE " + pt.ref(),
		"ALTER TABLE " + newRef + " RENAME TO " + recordsTable,
		"DROP TABLE IF EXISTS " + pt.fieldsRef(),
		fieldsDDL(pt.fieldsRef()),
	} {
		if err := e.exec(q); err != nil {
			return err
		}
	}
	// The archives are migrated before this file, so they are current, and
	// their tallies come from their rows rebuilt as stored (Rebuild), not
	// from a step's output as the table's do; for a re-normalize step the
	// two are the same. A day still in the table as well (a crash between
	// publishing its archive and deleting its rows) is counted once, as
	// archiveSelects reads it.
	archives, err := listArchives(filepath.Join(filepath.Dir(f.path), ArchiveDir))
	if err != nil {
		return err
	}
	var paths []string
	for _, a := range archives {
		if !a.superseded { // never read (markSuperseded)
			paths = append(paths, a.path)
		}
	}
	if len(paths) > 0 {
		src := archiveSelect(paths) + " WHERE _id NOT IN (SELECT _id FROM " + pt.ref() + ")"
		if err := e.recordBatches(src, func(recs []record.Record) error { tl.add(recs); return nil }); err != nil {
			return err
		}
	}
	if err := e.insertTallies(pt, tl); err != nil {
		return err
	}
	return e.stampFile(migAlias, m.target)
}

// recordBatches reads the rows of oldRows (with today's _id, _time,
// _time_inherited, _app_key, _source, _raw and attributes columns) in batches of
// migrateBatch, by _id, rebuilds their records (Rebuild) and calls f with
// each batch. It reads on the writer's connection, so it sees the writer's
// open transaction, and closes each batch's rows before f runs.
func (e *Engine) recordBatches(oldRows string, f func([]record.Record) error) error {
	return e.rowBatches(oldRows, "_app_key", f)
}

// rowBatches is recordBatches with the app key read from column app (a
// layout before version 2 calls it _service).
func (e *Engine) rowBatches(oldRows, app string, f func([]record.Record) error) error {
	// Each batch is a range of _id, its bounds read first from _id alone. A
	// batch read as "_id > last ORDER BY _id LIMIT n" instead runs out of
	// memory on a large table: every thread keeps its own top n rows, _raw
	// and all, and a 1 GB limit holds no more than a few of them.
	bq := "SELECT _id FROM (SELECT _id, row_number() OVER (ORDER BY _id) AS n FROM (" + oldRows + ") WHERE _id IS NOT NULL) WHERE n % " + itoa(migrateBatch) + " = 0 ORDER BY _id"
	rows, err := e.wc.QueryContext(bg, bq)
	if err != nil {
		return err
	}
	var bounds []int64
	for rows.Next() {
		var b int64
		if err := rows.Scan(&b); err != nil {
			rows.Close()
			return err
		}
		bounds = append(bounds, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// Ranges (lo, hi]; the last one has no upper bound. Rows sharing an _id
	// land in one batch.
	q := "SELECT _id, _time, _time_inherited, " + app + ", _source, _raw, " + runIDSQL + " FROM (" + oldRows + ") WHERE _id > ? AND _id <= ? ORDER BY _id"
	last := "SELECT _id, _time, _time_inherited, " + app + ", _source, _raw, " + runIDSQL + " FROM (" + oldRows + ") WHERE _id > ? ORDER BY _id"
	lo := int64(math.MinInt64)
	for i := 0; i <= len(bounds); i++ {
		var rows *sql.Rows
		var err error
		if i < len(bounds) {
			rows, err = e.wc.QueryContext(bg, q, lo, bounds[i])
		} else {
			rows, err = e.wc.QueryContext(bg, last, lo)
		}
		if err != nil {
			return err
		}
		recs, err := e.scanRecords(rows)
		if err != nil {
			return err
		}
		if i < len(bounds) {
			lo = bounds[i]
		}
		if len(recs) == 0 {
			continue
		}
		if err := f(recs); err != nil {
			return err
		}
	}
	return nil
}
