package duckstore_test

import (
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/duckstore"
	"github.com/jimbeveridge/loghorn/internal/duckstore/duckstoretest"
	"github.com/jimbeveridge/loghorn/internal/record"
	"github.com/jimbeveridge/loghorn/internal/schema"
)

var v7Now = time.Date(2025, 11, 23, 10, 0, 0, 123456789, time.UTC)

// v6Store is a schema 6 store in a new folder.
func v6Store(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "it's data")
	if err := duckstoretest.WriteV6(dir, v7Now); err != nil {
		t.Fatal(err)
	}
	return dir
}

// contents is every file under dir.
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			out[p] = "folder" // or a link to one
			return nil
		}
		b, err := os.ReadFile(p)
		out[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// converted is a schema 6 store and its converted copy.
func converted(t *testing.T) (from, to string) {
	t.Helper()
	from, to = v6Store(t), filepath.Join(t.TempDir(), "new")
	if err := duckstore.ConvertV7(from, to, io.Discard); err != nil {
		t.Fatal(err)
	}
	return from, to
}

func check(t *testing.T, before, after string) (bool, string) {
	t.Helper()
	var out bytes.Buffer
	ok, err := duckstore.CheckV7(before, after, &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	return ok, out.String()
}

// execOn runs stmts in a DuckDB of its own, with dir's file attached as f.
func execOn(t *testing.T, dir string, stmts ...string) {
	t.Helper()
	db, err := sql.Open("duckdb", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	attach := "ATTACH " + quoted(filepath.Join(dir, duckstore.FileName)) + " AS f"
	for _, q := range append([]string{attach}, stmts...) {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func quoted(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func archives(t *testing.T, dir string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, duckstore.ArchiveDir, "*"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("archives %v, %v", paths, err)
	}
	return paths
}

func commitKeys(t *testing.T, dir string) map[string]string {
	t.Helper()
	db, err := sql.Open("duckdb", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	out := map[string]string{}
	for _, p := range archives(t, dir) {
		var v string
		if err := db.QueryRow("SELECT decode(value) FROM parquet_kv_metadata(" + quoted(p) + ") WHERE decode(key) = 'loghorn.commit'").Scan(&v); err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(p)] = v
	}
	return out
}

func TestConvertV7(t *testing.T) {
	from, to := v6Store(t), filepath.Join(t.TempDir(), "new")
	before := contents(t, from)
	var out bytes.Buffer
	if err := duckstore.ConvertV7(from, to, &out); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(before, contents(t, from)) {
		t.Error("the old folder changed")
	}
	if !strings.Contains(out.String(), `it'\''s data`) {
		t.Errorf("no quoted path in:\n%s", out.String())
	}
	if a, b := commitKeys(t, from), commitKeys(t, to); len(a) != 2 || !maps.Equal(a, b) {
		t.Errorf("archives and their commits: %v before, %v after", a, b)
	}
	var names []string
	for p, c := range contents(t, to) {
		if c == "folder" {
			continue
		}
		names = append(names, filepath.Base(p))
		if fi, err := os.Stat(p); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
			t.Errorf("%s: %v, %v", p, fi.Mode(), err)
		}
	}
	if len(names) != 3 {
		t.Errorf("files %v, want two archives and the database", names)
	}
	if _, err := os.Stat(filepath.Join(to, ".duckdb-tmp")); err == nil {
		t.Error("the spill folder is left")
	}
	if ok, report := check(t, from, to); !ok || !strings.HasSuffix(report, "Every check passed.\n") {
		t.Errorf("check:\n%s", report)
	}
	if err := duckstore.CheckVersions(config.Input{}, nil, to); err != nil {
		t.Error(err)
	}
	e, err := duckstore.OpenFiles(config.Input{}, func(m string) { t.Error(m) }, duckstore.FileOptions{Dir: to, Now: func() time.Time { return v7Now }})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	// Today's span is in the database file, the day before's in an archive.
	q, args := e.Relation(record.SourceOtel, "default", false, []schema.Field{{Path: "http.route", Type: schema.TString}}, "", nil)
	for _, route := range []string{"/items/0", "/items/1"} {
		var n int
		if err := e.DB().QueryRow("SELECT count(*) FROM ("+q+") WHERE v0 = ?", append(args[:len(args):len(args)], route)...).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: %d spans, %v", route, n, err)
		}
	}
	// The columns themselves hold the values, not only the JSON.
	var got string
	if err := e.DB().QueryRow(`SELECT string_agg(concat_ws('|', "server.port", "url.query", "rpc.status_code", "code.line.number", "http.request.body.size", "error.type", "host.name", "vcs.ref.head.revision"), ' ' ORDER BY _id) FROM all_records WHERE _id & 4294967295 > 1`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := `8080|["a<b",1.5]|box 100000.0|ci`; got != want+" "+want {
		t.Errorf("columns %s, want %s twice", got, want)
	}
	// It is written to as any store: the appender goes by position.
	day := duckstore.DayNumber(v7Now)
	e.Add(record.Record{Seq: day<<32 + 9, AppKey: "default", Source: record.SourceLog, Time: v7Now, Raw: []byte("x"), Fields: map[string]any{"message": "x", "http.route": "/new"}})
	if !e.Sync(time.Minute) {
		t.Fatal("sync timed out")
	}
	var n int
	if err := e.DB().QueryRow(`SELECT count(*) FROM all_records WHERE "http.route" = '/new'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("new record: %d, %v", n, err)
	}
}

// TestConvertV7WAL: rows only in the write-ahead log are converted, and the
// log stays as it was.
func TestConvertV7WAL(t *testing.T) {
	from, to := v6Store(t), filepath.Join(t.TempDir(), "new")
	execOn(t, from, "PRAGMA disable_checkpoint_on_shutdown",
		"INSERT INTO f.main.records SELECT * REPLACE (_id + 100 AS _id) FROM f.main.records")
	if _, err := os.Stat(filepath.Join(from, duckstore.FileName+".wal")); err != nil {
		t.Fatal(err)
	}
	before := contents(t, from)
	if err := duckstore.ConvertV7(from, to, io.Discard); err != nil {
		t.Fatal(err)
	}
	if ok, report := check(t, from, to); !ok || !strings.Contains(report, " 6 rows compared") {
		t.Errorf("check:\n%s", report)
	}
	if !maps.Equal(before, contents(t, from)) {
		t.Error("the old folder changed")
	}
}

// TestConvertV7LowMemory: about 500 MB of wide rows, a quarter of the
// least memory limit an engine gets (minMemory), spread over 80 seconds.
func TestConvertV7LowMemory(t *testing.T) {
	from, to := v6Store(t), filepath.Join(t.TempDir(), "new")
	p := archives(t, from)[0]
	// Every row again and again, its attributes grown by 1.5 KB.
	execOn(t, from, "COPY (SELECT * EXCLUDE (i) REPLACE (_id + 1000 + 2 * i AS _id, make_timestamp_ns(epoch_ns(_time) + i * 1000000) AS _time, make_timestamptz(epoch_us(_time) + i * 1000) AS _ts, CAST(json_merge_patch(attributes, json_object('pad', repeat(md5(CAST(i AS VARCHAR)), 47))) AS JSON) AS attributes, "+
		"CAST(repeat(md5(CAST(i AS VARCHAR)), 47) AS BLOB) AS _raw) FROM read_parquet("+quoted(p)+"), range(80000) t(i)) TO "+quoted(p+".x")+
		" (FORMAT parquet, ROW_GROUP_SIZE 1024, KV_METADATA {'loghorn.schema_version': '6', 'loghorn.commit': '{}'})")
	if err := os.Rename(p+".x", p); err != nil {
		t.Fatal(err)
	}
	duckstore.SetMemoryLimit(t, 256<<20)
	if err := duckstore.ConvertV7(from, to, io.Discard); err != nil {
		t.Fatal(err)
	}
	if ok, report := check(t, from, to); !ok {
		t.Errorf("check:\n%s", report)
	}
}

func TestConvertV7Refuses(t *testing.T) {
	touch := func(parts ...string) func(*testing.T, string) {
		return func(t *testing.T, from string) {
			p := filepath.Join(append([]string{from}, parts...)...)
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	apart := func(from string) string { return filepath.Join(filepath.Dir(from), "new") }
	for _, c := range []struct {
		name string
		prep func(t *testing.T, from string)
		to   func(from string) string
		want string
	}{
		{"not empty", touch("..", "new", "x"), apart, "not empty"},
		{"a file", touch("..", "new"), apart, "new"},
		{"the same", nil, func(from string) string { return from + string(filepath.Separator) }, "inside it"},
		{"inside", nil, func(from string) string { return filepath.Join(from, "a", "b") }, "inside it"},
		{"inside through a link", func(t *testing.T, from string) {
			if err := os.Symlink(from, filepath.Join(filepath.Dir(from), "link")); err != nil {
				t.Skip(err)
			}
		}, func(from string) string { return filepath.Join(filepath.Dir(from), "link", "new") }, "inside it"},
		{"around", nil, filepath.Dir, "not empty"},
		{"database at 5", func(t *testing.T, from string) {
			if err := duckstoretest.StampFile(from, 5); err != nil {
				t.Fatal(err)
			}
		}, apart, "schema 5, not 6"},
		{"archive at 7", func(t *testing.T, from string) {
			if err := duckstoretest.StampArchive(archives(t, from)[1], 7); err != nil {
				t.Fatal(err)
			}
		}, apart, "schema 7, not 6"},
		{"journal", touch(duckstore.ArchiveDir, "commit-4.json"), apart, "commit-4.json"},
		{"import", touch(duckstore.ImportDir, "import-3.duckdb"), apart, "import-3.duckdb"},
		{"no database", func(t *testing.T, from string) {
			if err := os.Remove(filepath.Join(from, duckstore.FileName)); err != nil {
				t.Fatal(err)
			}
		}, apart, "no records"},
	} {
		t.Run(c.name, func(t *testing.T) {
			from := v6Store(t)
			if c.prep != nil {
				c.prep(t, from)
			}
			before := contents(t, filepath.Dir(from))
			err := duckstore.ConvertV7(from, c.to(from), io.Discard)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %v, want %q", err, c.want)
			}
			if !maps.Equal(before, contents(t, filepath.Dir(from))) {
				t.Error("something was written")
			}
		})
	}
}

// TestConvertV7Fails: an archive that can't be read whole stops the
// conversion, and the message names the folder left behind.
func TestConvertV7Fails(t *testing.T) {
	from, to := v6Store(t), filepath.Join(t.TempDir(), "new")
	p := archives(t, from)[0]
	execOn(t, from, "COPY (SELECT * EXCLUDE (_env) FROM read_parquet("+quoted(p)+")) TO "+quoted(p+".x")+" (FORMAT parquet, KV_METADATA {'loghorn.schema_version': '6'})")
	if err := os.Rename(p+".x", p); err != nil {
		t.Fatal(err)
	}
	err := duckstore.ConvertV7(from, to, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "delete "+to) {
		t.Errorf("error %v", err)
	}
	if _, err := os.Stat(filepath.Join(to, duckstore.FileName)); err == nil {
		t.Error("the partial copy has a database file")
	}
}

func TestCheckV7Fails(t *testing.T) {
	// rewrite replaces an archive of dir with query q over it, %s.
	rewrite := func(t *testing.T, dir, q string) {
		p := archives(t, dir)[0]
		commit := commitKeys(t, dir)[filepath.Base(p)]
		execOn(t, dir, "COPY ("+fmt.Sprintf(q, "read_parquet("+quoted(p)+")")+") TO "+quoted(p+".x")+
			" (FORMAT parquet, KV_METADATA {'loghorn.schema_version': '7', 'loghorn.commit': "+quoted(commit)+"})")
		if err := os.Rename(p+".x", p); err != nil {
			t.Fatal(err)
		}
	}
	const one = "_id = (SELECT max(_id) FROM f.main.records)"
	for _, c := range []struct {
		name string
		harm func(t *testing.T, after string)
		want string
	}{
		{"standard column", func(t *testing.T, dir string) {
			execOn(t, dir, `UPDATE f.main.records SET "http.route" = 'x' WHERE `+one)
		}, "http.route is wrong in 1 rows"},
		{"standard column not NULL", func(t *testing.T, dir string) {
			execOn(t, dir, `UPDATE f.main.records SET "code.line.number" = 1 WHERE `+one)
		}, "code.line.number is wrong in 1 rows"},
		{"standard column in an archive", func(t *testing.T, dir string) {
			rewrite(t, dir, `SELECT * REPLACE (CASE WHEN _source = 'otel' THEN NULL ELSE "http.response.status_code" END AS "http.response.status_code") FROM %s`)
		}, "http.response.status_code is wrong in 1 rows"},
		{"old column", func(t *testing.T, dir string) {
			execOn(t, dir, `UPDATE f.main.records SET _env = 'x' WHERE `+one)
		}, "an old column changed"},
		{"old column in an archive", func(t *testing.T, dir string) {
			rewrite(t, dir, `SELECT * REPLACE (_raw || 'x'::BLOB AS _raw) FROM %s`)
		}, "an old column changed"},
		{"missing row", func(t *testing.T, dir string) {
			execOn(t, dir, `DELETE FROM f.main.records WHERE `+one)
		}, "3 rows before, 2 after"},
		{"missing row in an archive", func(t *testing.T, dir string) {
			rewrite(t, dir, `SELECT * FROM %[1]s WHERE _id <> (SELECT min(_id) FROM %[1]s)`)
		}, "2 rows before, 1 after"},
		{"column order", func(t *testing.T, dir string) {
			rewrite(t, dir, `SELECT * EXCLUDE ("http.route"), "http.route" FROM %s`)
		}, "has the columns"},
		{"other table", func(t *testing.T, dir string) {
			execOn(t, dir, `UPDATE f.main._fields SET n = n + 1`)
		}, "table _fields changed"},
		{"missing file", func(t *testing.T, dir string) {
			if err := os.Remove(archives(t, dir)[1]); err != nil {
				t.Fatal(err)
			}
		}, "is missing"},
		{"version", func(t *testing.T, dir string) {
			if err := duckstoretest.StampFile(dir, 6); err != nil {
				t.Fatal(err)
			}
		}, "schema 6, not 7"},
		{"commit", func(t *testing.T, dir string) {
			if err := duckstoretest.StampArchive(archives(t, dir)[0], 7); err != nil {
				t.Fatal(err)
			}
		}, "another commit"},
	} {
		t.Run(c.name, func(t *testing.T) {
			from, to := converted(t)
			c.harm(t, to)
			ok, report := check(t, from, to)
			if ok || !strings.Contains(report, c.want) || strings.Contains(report, "Every check passed") {
				t.Errorf("ok %v, want %q in:\n%s", ok, c.want, report)
			}
			if n := strings.Count(report, "FAILED"); n != 1 {
				t.Errorf("%d failures, want the one:\n%s", n, report)
			}
		})
	}
	// Two folders that aren't a store before and after.
	from, to := converted(t)
	for _, dirs := range [][2]string{{to, from}, {from, from}, {to, to}} {
		if ok, report := check(t, dirs[0], dirs[1]); ok {
			t.Errorf("%v passed:\n%s", slices.Compact(dirs[:]), report)
		}
	}
	if _, err := duckstore.CheckV7(from, t.TempDir(), io.Discard); err == nil {
		t.Error("an empty folder is no error")
	}
}
