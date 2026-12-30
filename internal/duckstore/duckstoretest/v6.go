package duckstoretest

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/duckstore"
	"github.com/jimbeveridge/loghorn/internal/record"
)

// WriteV6 writes dir's stored files as a schema 6 loghorn left them:
// WriteStore's records, and on both days a span and a test log with standard
// attributes, some of them values their column doesn't take as they are.
// Each day has app records; the day before's are in two archives, app and
// test.
func WriteV6(dir string, now time.Time) error {
	if _, err := WriteStore(dir, now); err != nil {
		return err
	}
	e, err := duckstore.OpenFiles(config.Input{}, nil, duckstore.FileOptions{Dir: dir, Now: func() time.Time { return now }})
	if err != nil {
		return err
	}
	today := duckstore.DayNumber(now)
	for i, day := range []int{today - 1, today} {
		at := now.AddDate(0, 0, day-today)
		span, ok := record.NormalizeSpan([]byte(fmt.Sprintf(`{"trace_id":"%032x","span_id":"%016x","name":"GET /items","start":%q,"duration_ms":5,"attributes":{"http.route":"/items/%d","http.response.status_code":200,"server.port":"8080","url.query":["a<b",1.50],"db.query.text":"SELECT 'é' -- \u0000"},"otel.resource":{"host.name":"box"}}`,
			i+1, i+1, at.UTC().Format(time.RFC3339Nano), i)))
		if !ok {
			err = errors.New("duckstoretest: not a span")
			break
		}
		span.Seq, span.AppKey = day<<32+2, "default"
		e.Add(span)
		e.Add(record.Record{Seq: day<<32 + 3, AppKey: "default", Time: at, Source: record.SourceLog, Raw: []byte("tested"), Fields: map[string]any{
			"message": "tested", "test.case.name": "TestItems", "test.case.result.status": "pass", "error.type": "", "rpc.status_code": json.Number("1e5"),
			"code.line.number": json.Number("1.5"), "http.request.body.size": json.Number("99999999999999999999"),
			"otel.resource.host.name": "ci", "host.name": "other", "vcs.ref.head.revision": json.Number("7")}})
	}
	if err == nil && !e.Sync(time.Minute) {
		err = errors.New("duckstoretest: sync timed out")
	}
	if err == nil {
		err = e.Archive(today)
	}
	if err := errors.Join(err, e.Close()); err != nil {
		return err
	}
	return toV6(dir)
}

// toV6 drops the standard columns from dir's files and stamps them 6.
func toV6(dir string) (err error) {
	db, err := sql.Open("duckdb", "")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var cols []string
	stmts := []string{"ATTACH " + lit(filepath.Join(dir, duckstore.FileName)) + " AS f"}
	for _, c := range record.StandardColumns {
		cols = append(cols, strconv.Quote(c.Name))
		stmts = append(stmts, "ALTER TABLE f.main.records DROP COLUMN "+strconv.Quote(c.Name))
	}
	stmts = append(stmts, "UPDATE f.main."+duckstore.MetaTable+" SET value = '6' WHERE key = 'schema_version'", "DETACH f")
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("%s: %w", q, err)
		}
	}
	paths, err := filepath.Glob(filepath.Join(dir, duckstore.ArchiveDir, "records-*.parquet"))
	if err != nil {
		return err
	}
	for _, p := range paths {
		var commit string
		if err := db.QueryRow("SELECT decode(value) FROM parquet_kv_metadata(" + lit(p) + ") WHERE decode(key) = 'loghorn.commit'").Scan(&commit); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		if _, err := db.Exec("COPY (SELECT * EXCLUDE (" + strings.Join(cols, ", ") + ") FROM read_parquet(" + lit(p) + ")) TO " + lit(p+".x") +
			" (FORMAT parquet, KV_METADATA {'loghorn.schema_version': '6', 'loghorn.commit': " + lit(commit) + "})"); err != nil {
			return err
		}
		if err := os.Rename(p+".x", p); err != nil {
			return err
		}
	}
	return nil
}
