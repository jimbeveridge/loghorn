package duckstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/record"
)

// CheckV7 compares a schema 6 data folder, before, with its converted copy,
// after, and writes a report to w. It reads both and changes neither. ok is
// false when a check failed; err is a folder that can't be read.
//
// Both must hold the same files, at versions 6 and 7, with the same commits,
// the same rows in the old columns, and the same other tables. Each standard
// column of after must be what standardValue makes, in Go, of the row's own
// attributes: the conversion is SQL, so the check doesn't use it.
func CheckV7(before, after string, w io.Writer) (ok bool, err error) {
	e, err := open(config.Input{}, nil)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, e.closeDB()) }()
	tmp, err := os.MkdirTemp("", "loghorn-check-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(tmp)
	if err := e.exec("SET temp_directory = " + lit(tmp)); err != nil {
		return false, err
	}
	c := &checkV7{e: e, w: w}
	if err := c.run(before, after); err != nil {
		return false, err
	}
	if c.failed {
		fmt.Fprintln(w, "The check failed.")
		return false, nil
	}
	fmt.Fprintln(w, "Every check passed.")
	return true, nil
}

type checkV7 struct {
	e      *Engine
	w      io.Writer
	failed bool
}

func (c *checkV7) fail(format string, args ...any) {
	c.failed = true
	fmt.Fprintf(c.w, "FAILED: "+format+"\n", args...)
}

// versions is the schema version of each stored file of dir, by name.
func (c *checkV7) versions(dir string) (map[string]int, error) {
	archives, err := readArchives(dir)
	if err != nil {
		return nil, err
	}
	files, err := c.e.fileVersions(dir, archives)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, f := range files {
		out[filepath.Base(f.path)] = f.version
	}
	if _, ok := out[FileName]; !ok {
		return nil, fmt.Errorf("no records in %s", filepath.Join(dir, FileName))
	}
	return out, nil
}

func (c *checkV7) run(before, after string) error {
	old, err := c.versions(before)
	if err != nil {
		return err
	}
	new, err := c.versions(after)
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(old)) {
		if old[name] != 6 {
			c.fail("before: %s is at schema %d, not 6", name, old[name])
		}
		if _, ok := new[name]; !ok {
			c.fail("after: %s is missing", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(new)) {
		if new[name] != 7 {
			c.fail("after: %s is at schema %d, not 7", name, new[name])
		}
		if _, ok := old[name]; !ok {
			c.fail("before: %s is missing", name)
		}
	}
	if c.failed {
		return nil // the columns to read depend on the versions
	}
	const oldDB, newDB = "v7_before", "v7_after"
	for alias, dir := range map[string]string{oldDB: before, newDB: after} {
		path := filepath.Join(dir, FileName)
		if err := c.e.exec("ATTACH " + lit(path) + " AS " + alias + " (READ_ONLY)"); err != nil {
			return fmt.Errorf("%s: %w", path, errors.New(firstLine(err)))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(old)) {
		a, b := "SELECT * FROM "+oldDB+".main."+recordsTable, "SELECT * FROM "+newDB+".main."+recordsTable
		if name != FileName {
			pa, pb := filepath.Join(before, ArchiveDir, name), filepath.Join(after, ArchiveDir, name)
			a, b = "SELECT * FROM read_parquet("+lit(pa)+")", "SELECT * FROM read_parquet("+lit(pb)+")"
			ka, err := c.e.archiveKV(pa)
			if err != nil {
				return fmt.Errorf("before: %s: %w", name, err)
			}
			kb, err := c.e.archiveKV(pb)
			if err != nil {
				return fmt.Errorf("after: %s: %w", name, err)
			}
			if !maps.Equal(ka, kb) {
				c.fail("%s: another commit: %v before, %v after", name, ka, kb)
			}
		}
		if err := c.file(name, a, b); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return c.otherTables(oldDB, newDB)
}

// file compares one file's rows, before (a) and after (b).
func (c *checkV7) file(name, a, b string) error {
	want, err := c.describe("SELECT * FROM " + c.e.mem.ref())
	if err != nil {
		return err
	}
	ca, err := c.describe(a)
	if err != nil {
		return fmt.Errorf("before: %w", err)
	}
	cb, err := c.describe(b)
	if err != nil {
		return fmt.Errorf("after: %w", err)
	}
	old := v6Columns()
	if !slices.Equal(ca, want[:len(old)]) {
		c.fail("before: %s has the columns %v", name, ca)
		return nil
	}
	if !slices.Equal(cb, want) {
		c.fail("after: %s has the columns %v", name, cb)
		return nil
	}
	row := "hash(" + strings.Replace(strings.Join(old, ", "), "attributes", "CAST(attributes AS VARCHAR)", 1) + ")"
	na, ha, err := c.sum("SELECT " + row + " AS h FROM (" + a + ")")
	if err != nil {
		return fmt.Errorf("before: %w", err)
	}
	nb, hb, err := c.sum("SELECT " + row + " AS h FROM (" + b + ")")
	if err != nil {
		return fmt.Errorf("after: %w", err)
	}
	if na != nb {
		c.fail("%s: %d rows before, %d after", name, na, nb)
	} else if ha != hb {
		c.fail("%s: an old column changed", name)
	}
	n, wrong, err := c.standard(b)
	if err != nil {
		return fmt.Errorf("after: %w", err)
	}
	if n != nb {
		c.fail("%s: %d of %d rows compared with their attributes", name, n, nb)
	}
	for _, col := range slices.Sorted(maps.Keys(wrong)) {
		c.fail("%s: %s is wrong in %s", name, col, wrong[col])
	}
	fmt.Fprintf(c.w, "%-50s %9d rows compared\n", name, n)
	return nil
}

// describe is the name and type of each column query src gives.
func (c *checkV7) describe(src string) ([]string, error) {
	return c.strings("SELECT column_name || ' ' || column_type FROM (DESCRIBE " + src + ")")
}

func (c *checkV7) strings(q string) ([]string, error) {
	rows, err := c.e.wc.QueryContext(bg, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// sum is how many rows query q, of one hash h a row, gives, and their hashes
// taken together. The sum tells apart rows that bit_xor cancels in pairs.
func (c *checkV7) sum(q string) (n int64, hashes string, err error) {
	var x, s any
	err = c.e.wc.QueryRowContext(bg, "SELECT count(*), bit_xor(h), CAST(sum(CAST(h AS HUGEINT)) AS VARCHAR) FROM ("+q+")").Scan(&n, &x, &s)
	return n, fmt.Sprint(x, " ", s), err
}

// otherTables compares the DuckDB files' tables but the records, which stay
// as they were, but for the schema version in _meta.
func (c *checkV7) otherTables(oldDB, newDB string) error {
	list := func(db string) ([]string, error) {
		return c.strings("SELECT table_name FROM duckdb_tables() WHERE database_name = " + lit(db) + " AND table_name <> " + lit(recordsTable) + " ORDER BY table_name")
	}
	a, err := list(oldDB)
	if err != nil {
		return err
	}
	b, err := list(newDB)
	if err != nil {
		return err
	}
	if !slices.Equal(a, b) {
		c.fail("%s: the tables %v before, %v after", FileName, a, b)
		return nil
	}
	for _, t := range a {
		q := func(db string) string {
			s := "SELECT hash(x) AS h FROM " + db + ".main." + ident(t) + " AS x"
			if t == MetaTable {
				s += " WHERE key <> 'schema_version'"
			}
			return s
		}
		na, ha, err := c.sum(q(oldDB))
		if err != nil {
			return fmt.Errorf("before: %s: %w", t, err)
		}
		nb, hb, err := c.sum(q(newDB))
		if err != nil {
			return fmt.Errorf("after: %s: %w", t, err)
		}
		if na != nb || ha != hb {
			c.fail("%s: table %s changed (%d rows before, %d after)", FileName, t, na, nb)
		}
	}
	return nil
}

// wrongRows counts rows and keeps the first _ids.
type wrongRows struct {
	n   int64
	ids []any
}

func (s *wrongRows) add(id any) {
	s.n++
	if len(s.ids) < 5 {
		s.ids = append(s.ids, id)
	}
}

func (s *wrongRows) String() string { return fmt.Sprintf("%d rows (_id %v)", s.n, s.ids) }

// standard compares the standard columns of src's rows with standardValue of
// their attributes. It returns how many rows it read and, by column, the
// wrong ones.
func (c *checkV7) standard(src string) (n int64, wrong map[string]*wrongRows, err error) {
	names := make([]string, len(record.StandardColumns))
	for i, s := range record.StandardColumns {
		names[i] = ident(s.Name)
	}
	narrow := "SELECT _id, CAST(attributes AS VARCHAR) AS attributes, " + strings.Join(names, ", ") + " FROM (" + src + ")"

	wrong = map[string]*wrongRows{}
	var mu sync.Mutex
	bad := func(col string, id any) {
		mu.Lock()
		defer mu.Unlock()
		if wrong[col] == nil {
			wrong[col] = &wrongRows{}
		}
		wrong[col].add(id)
	}
	// Each row is _id, attributes and the standard columns.
	work := make(chan [][]any, runtime.GOMAXPROCS(0))
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for rows := range work {
				for _, r := range rows {
					checkStandard(r, bad)
				}
			}
		})
	}
	err = c.e.eachRange(narrow, func(src string) error {
		rows, err := c.e.wc.QueryContext(bg, src)
		if err != nil {
			return err
		}
		defer rows.Close()
		var batch [][]any
		for rows.Next() {
			r := make([]any, 2+len(names))
			to := make([]any, len(r))
			for i := range r {
				to[i] = &r[i]
			}
			if err := rows.Scan(to...); err != nil {
				return err
			}
			n++
			if batch = append(batch, r); len(batch) == 500 {
				work <- batch
				batch = nil
			}
		}
		work <- batch
		return rows.Err()
	})
	close(work)
	wg.Wait()
	return n, wrong, err
}

// checkStandard reports to bad each standard column of row r that isn't what
// its attributes give.
func checkStandard(r []any, bad func(col string, id any)) {
	text, _ := r[1].(string)
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var fields map[string]any
	if err := dec.Decode(&fields); err != nil {
		bad("attributes", r[0])
		return
	}
	for i, c := range record.StandardColumns {
		if standardValue(record.Record{Fields: fields}, c) != r[2+i] {
			bad(c.Name, r[0])
		}
	}
}
