package duckstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/record"
	"github.com/jimbeveridge/loghorn/internal/schema"
)

const archDay = 20415 // 2025-11-23

// archivePath is the shared single-day archive of day in dir: the one
// published, else the legacy name.
func archivePath(dir string, day int) string {
	if m, _ := filepath.Glob(filepath.Join(dir, ArchiveDir, archivePrefix+dayName(day)+".g*.parquet")); len(m) == 1 {
		return m[0]
	}
	return filepath.Join(dir, ArchiveDir, archiveName(day, day, "", 0))
}

func hotCount(t *testing.T, e *Engine) int {
	t.Helper()
	var n int
	q := "SELECT count(*) FROM loghorn_db.main.records"
	if err := e.DB().QueryRow(q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func twoDays(t *testing.T, e *Engine) []record.Record {
	recs := []record.Record{
		withSeq(logRec(t, "s", "api", `,"n":1`), (archDay-1)<<32+1),
		withSeq(spanRec(t, `{"trace_id":"0af7651916cd43dd8448eb211c80319c","span_id":"a000000000000001","name":"chat","kind":"client","start":"2026-11-17T17:01:01.000Z","end":"2026-11-17T17:01:02.500Z","duration_ms":1500,"service.name":"svc"}`), (archDay-1)<<32+2),
		withSeq(logRec(t, "s", "api", `,"n":3`), archDay<<32+1),
	}
	addSync(t, e, recs...)
	return recs
}

func TestArchiveMovesClosedDays(t *testing.T) {
	dir := t.TempDir()
	e := openFiles(t, dir, nil)
	defer e.Close()
	in := twoDays(t, e)
	if err := e.Archive(archDay); err != nil {
		t.Fatal(err)
	}
	// One archive per day holds both signals.
	if files, _ := filepath.Glob(filepath.Join(dir, ArchiveDir, "*")); len(files) != 1 || files[0] != archivePath(dir, archDay-1) {
		t.Errorf("archives %v, want only %s", files, archivePath(dir, archDay-1))
	}
	if n := hotCount(t, e); n != 1 {
		t.Errorf("hot rows = %d, want today's 1", n)
	}
	got, err := e.Records(context.Background(), "true")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("records = %d, want 3", len(got))
	}
	for i := range in {
		if got[i].Seq != in[i].Seq || !reflect.DeepEqual(got[i].Raw, in[i].Raw) || !reflect.DeepEqual(got[i].Fields, in[i].Fields) {
			t.Errorf("record %d: got %+v, want %+v", i, got[i], in[i])
		}
	}
	if maxSeq(t, e, archDay-1) != 2 {
		t.Errorf("MaxSeq of the archived day = %d", maxSeq(t, e, archDay-1))
	}
	// Reopening reads the archives again.
	e.Close()
	e = openFiles(t, dir, nil)
	if n := count(t, e); n != 3 {
		t.Errorf("after reopen: %d records", n)
	}
}

func TestFailedArchiveKeepsHotRows(t *testing.T) {
	dir := t.TempDir()
	var warns []string
	e := openFiles(t, dir, func(m string) { warns = append(warns, m) })
	defer e.Close()
	twoDays(t, e)
	e.wmu.Lock()
	e.failArchive = true
	e.wmu.Unlock()
	e.Archive(archDay)
	matches, _ := filepath.Glob(filepath.Join(dir, ArchiveDir, "*"))
	if len(matches) != 0 {
		t.Errorf("files left after a failed archive: %v", matches)
	}
	if n := hotCount(t, e); n != 3 {
		t.Errorf("hot rows = %d, want 3", n)
	}
	if len(warns) == 0 || !strings.Contains(warns[0], "archive") {
		t.Errorf("warnings %q", warns)
	}
	e.wmu.Lock()
	e.failArchive = false
	e.wmu.Unlock()
	if err := e.Archive(archDay); err != nil {
		t.Fatal(err)
	}
	if n := hotCount(t, e); n != 1 || count(t, e) != 3 {
		t.Errorf("retry: hot %d, total %d", n, count(t, e))
	}
}

func TestArchiveExpiresOldDays(t *testing.T) {
	dir := t.TempDir()
	e := openFiles(t, dir, nil)
	defer e.Close()
	twoDays(t, e)
	e.Archive(archDay)
	if err := e.Archive(archDay + 3); err != nil { // keeps archDay..archDay+3: archDay−1 goes
		t.Fatal(err)
	}
	if _, err := os.Stat(archivePath(dir, archDay-1)); !os.IsNotExist(err) {
		t.Errorf("old archive still there: %v", err)
	}
	if _, err := os.Stat(archivePath(dir, archDay)); err != nil {
		t.Errorf("kept day's archive: %v", err)
	}
	if n := count(t, e); n != 1 {
		t.Errorf("records = %d, want 1", n)
	}
	var n int
	e.DB().QueryRow("SELECT count(*) FROM all_fields WHERE day < ?", archDay).Scan(&n)
	if n != 0 {
		t.Errorf("%d tallies of expired days", n)
	}
}

func TestRelationReadsArchives(t *testing.T) {
	e := openFiles(t, t.TempDir(), nil)
	defer e.Close()
	twoDays(t, e)
	e.Archive(archDay)
	q, args := e.Relation(record.SourceLog, "s", []schema.Field{{Path: "n", Type: schema.TInt}}, "", nil)
	var sum int64
	if err := e.DB().QueryRow("SELECT sum(v0) FROM ("+q+")", args...).Scan(&sum); err != nil {
		t.Fatal(err)
	}
	if sum != 4 {
		t.Errorf("sum over both days = %d, want 4", sum)
	}
	tl, _ := e.Tallies(record.SourceLog, "s")
	if tl["n"].Count != 2 {
		t.Errorf("tally of n = %d, want 2", tl["n"].Count)
	}
}

func TestUntimedRecordArchived(t *testing.T) {
	e := openFiles(t, t.TempDir(), nil)
	defer e.Close()
	r := logRec(t, "s", "api", ``)
	r.Time, r.Seq = time.Time{}, (archDay-1)<<32+1
	addSync(t, e, r)
	e.Archive(archDay)
	recs, err := e.Records(context.Background(), "true")
	if err != nil || len(recs) != 1 || !recs[0].Time.IsZero() || hotCount(t, e) != 0 {
		t.Errorf("records %+v, %v; hot %d", recs, err, hotCount(t, e))
	}
}

// TestArchiveAtMidnight: the first batch of a new day archives the day
// before.
func TestArchiveAtMidnight(t *testing.T) {
	dir := t.TempDir()
	e := openFiles(t, dir, nil)
	defer e.Close()
	e.Archive(archDay)
	addSync(t, e, withSeq(logRec(t, "s", "api", ``), archDay<<32+1))
	addSync(t, e, withSeq(logRec(t, "s", "api", ``), (archDay+1)<<32+1))
	if _, err := os.Stat(archivePath(dir, archDay)); err != nil {
		t.Errorf("no archive after midnight: %v", err)
	}
	if n := hotCount(t, e); n != 1 || count(t, e) != 2 {
		t.Errorf("hot %d, total %d", n, count(t, e))
	}
}

// TestArchiveMergesRowsLeftHot: rows still hot for an archived day (a crash
// between publishing and deleting, or a late row) are merged into the
// archive, each once.
func TestArchiveMergesRowsLeftHot(t *testing.T) {
	e := openFiles(t, t.TempDir(), nil)
	defer e.Close()
	twoDays(t, e)
	e.Archive(archDay)
	addSync(t, e, withSeq(logRec(t, "s", "api", ``), (archDay-1)<<32+3)) // late
	// Before archiving again, the view must not double count anything.
	if n := count(t, e); n != 4 {
		t.Errorf("before: %d records, want 4", n)
	}
	if err := e.Archive(archDay); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e); n != 4 || hotCount(t, e) != 1 {
		t.Errorf("after: %d records (want 4), hot %d", n, hotCount(t, e))
	}
}

// TestArchiveBumpsVersion: archiving deletes rows and expires tallies, so
// it counts as a change: a schema cached between a write and the midnight
// archive is not kept past it (review §4).
func TestArchiveBumpsVersion(t *testing.T) {
	e := openFiles(t, t.TempDir(), nil)
	defer e.Close()
	twoDays(t, e)
	v := e.Version()
	if err := e.Archive(archDay + 3); err != nil {
		t.Fatal(err)
	}
	if e.Version() == v {
		t.Error("archiving left the version unchanged")
	}
}

// TestUnknownHotDaysCountNothingTwice: if the hot days can't be read,
// every archive is read as possibly overlapping the hot rows, so a row
// left hot after a crash is not counted twice (review §4).
func TestUnknownHotDaysCountNothingTwice(t *testing.T) {
	e := openFiles(t, t.TempDir(), nil)
	defer e.Close()
	twoDays(t, e)
	e.Archive(archDay)
	addSync(t, e, withSeq(logRec(t, "s", "api", ``), (archDay-1)<<32+1)) // a row the archive also has
	e.wmu.Lock()
	e.failHotDays = true
	e.schemaMu.Lock()
	err := e.rebuildViews()
	e.schemaMu.Unlock()
	e.wmu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if n := count(t, e); n != 3 {
		t.Errorf("%d records, want 3", n)
	}
}

// openHeavy opens a store whose producers get their own file at 10 rows.
func openHeavy(t *testing.T, dir string) *Engine {
	t.Helper()
	e, err := OpenFiles(config.Input{}, nil, FileOptions{Dir: dir, KeepDays: 3, HeavyRows: 10})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// producerRows are n records of day for app and service ("" for none), with
// ids from first.
func producerRows(t *testing.T, day, first, n int, app, service string) []record.Record {
	t.Helper()
	var out []record.Record
	for i := 0; i < n; i++ {
		r := withSeq(logRec(t, service, "api", `,"n":`+strconv.Itoa(first+i)), day<<32+first+i)
		r.AppKey = app
		out = append(out, r)
	}
	return out
}

// splitDay adds 25 rows of a/x, 5 of a/y and 3 of b (no service) to the day
// before archDay, then archives it.
func splitDay(t *testing.T, e *Engine) {
	t.Helper()
	day := archDay - 1
	addSync(t, e, producerRows(t, day, 1, 25, "a", "x")...)
	addSync(t, e, producerRows(t, day, 26, 5, "a", "y")...)
	addSync(t, e, producerRows(t, day, 31, 3, "b", "")...)
	addSync(t, e, withSeq(logRec(t, "x", "api", `,"n":99`), archDay<<32+1))
	if err := e.Archive(archDay); err != nil {
		t.Fatal(err)
	}
}

func TestExportSplitsHeavyProducer(t *testing.T) {
	dir := t.TempDir()
	e := openHeavy(t, dir)
	defer e.Close()
	splitDay(t, e)
	var names []string
	for _, f := range e.arch.files {
		names = append(names, filepath.Base(f.path))
		var n int
		if err := e.DB().QueryRow("SELECT count(*) FROM read_parquet(" + lit(f.path) + ")").Scan(&n); err != nil {
			t.Fatal(err)
		}
		e.wmu.Lock()
		kv, err := e.archiveKV(f.path, kvProducerKey)
		e.wmu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		switch f.producer {
		case producerKey("a", "x"):
			if n != 25 || !reflect.DeepEqual(kv, []string{kvProducerKey, `{"app":"a","service":"x"}`}) {
				t.Errorf("a/x file: %d rows, kv %v", n, kv)
			}
		case "":
			if n != 8 || len(kv) != 0 {
				t.Errorf("shared file: %d rows, kv %v", n, kv)
			}
		default:
			t.Errorf("unexpected producer file %s", f.path)
		}
	}
	if len(names) != 2 {
		t.Errorf("archive files %v, want a producer file and a shared file", names)
	}
	if n := count(t, e); n != 34 { // 33 archived + today's
		t.Errorf("records = %d, want 34", n)
	}
	if n := hotCount(t, e); n != 1 {
		t.Errorf("hot rows = %d, want 1", n)
	}
}

func TestReExportReplacesSplit(t *testing.T) {
	dir := t.TempDir()
	e := openHeavy(t, dir)
	defer e.Close()
	splitDay(t, e)
	addSync(t, e, producerRows(t, archDay-1, 34, 4, "a", "y")...)
	if err := e.Archive(archDay); err != nil {
		t.Fatal(err)
	}
	gens := map[int]bool{}
	for _, f := range e.arch.files {
		gens[f.gen] = true
	}
	if len(gens) != 1 || len(e.arch.files) != 2 {
		t.Errorf("files %v, want one generation of two", dayFiles(t, dir, archDay-1))
	}
	if n := count(t, e); n != 38 { // 37 archived + today's
		t.Errorf("records = %d, want 38", n)
	}
	var n, distinct int
	if err := e.DB().QueryRow("SELECT count(*), count(DISTINCT _id) FROM all_records").Scan(&n, &distinct); err != nil || n != distinct {
		t.Errorf("rows %d, distinct ids %d (%v)", n, distinct, err)
	}
}

// TestExportCrashKeepsOneCopy: an export of two files stopped after the
// first rename is undone at the next open; the earlier files are whole.
func TestExportCrashKeepsOneCopy(t *testing.T) {
	dir := t.TempDir()
	e := openHeavy(t, dir)
	splitDay(t, e)
	addSync(t, e, producerRows(t, archDay-1, 34, 4, "a", "y")...)
	want := rowSums(t, e)
	e.wmu.Lock()
	e.stopCommitAfter = 1
	err := e.archiveDay(e.dest, archDay-1)
	e.stopCommitAfter = 0
	e.wmu.Unlock()
	if !errors.Is(err, errStopped) {
		t.Fatalf("export: %v, want errStopped", err)
	}
	e.Close()
	e = openHeavy(t, dir)
	defer e.Close()
	if got := rowSums(t, e); got != want {
		t.Errorf("after reopen: %s, want %s", got, want)
	}
	if n := count(t, e); n != 38 {
		t.Errorf("records = %d, want 38", n)
	}
	gens := map[int]bool{}
	for _, f := range e.arch.files {
		gens[f.gen] = true
	}
	if len(gens) != 1 {
		t.Errorf("files %v, want one generation", dayFiles(t, dir, archDay-1))
	}
	if err := e.Archive(archDay); err != nil {
		t.Fatal(err)
	}
	if got := rowSums(t, e); got != want {
		t.Errorf("after re-export: %s, want %s", got, want)
	}
}
