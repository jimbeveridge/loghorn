// Package duckstoretest writes stored files as older (or newer) loghorns
// left them, for tests outside duckstore that start serve or open the store
// over them.
package duckstoretest

import (
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "github.com/duckdb/duckdb-go/v2" // the duckdb driver

	"github.com/jimbeveridge/loghorn/internal/duckstore"
)

// v1Columns is the version 1 records table, as loghorn wrote it.
const v1Columns = `_id BIGINT, _time TIMESTAMP_NS, _time_inherited BOOLEAN, _source VARCHAR, _service VARCHAR, _stream VARCHAR, trace_id VARCHAR, span_id VARCHAR, parent_span_id VARCHAR, severity VARCHAR, message VARCHAR, duration_ms DOUBLE, attributes JSON, _raw BLOB`

// v1Fields is the version 1 field tallies table.
const v1Fields = `day INTEGER, service VARCHAR, source VARCHAR, kind VARCHAR, path VARCHAR, n BIGINT, kinds INTEGER, PRIMARY KEY (day, service, source, kind, path)`

// V1Row is one version 1 stored row: its time, source ("log" or "otel"),
// service, stream and raw line.
type V1Row struct {
	Time                    time.Time
	Source, Service, Stream string
	Raw                     string
}

// WriteV1 writes dir's stored files as version 1 left them: loghorn.duckdb
// (records and _fields, no _meta) holding hot, and an unstamped archive for
// each day of archived (keyed by any time in that UTC day). Row ids are the
// day number << 32 plus the row's position, as the store gives them.
func WriteV1(dir string, hot []V1Row, archived map[time.Time][]V1Row) error {
	db, err := sql.Open("duckdb", "")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := os.MkdirAll(filepath.Join(dir, duckstore.ArchiveDir), 0o700); err != nil {
		return err
	}
	stmts := []string{
		"ATTACH " + lit(filepath.Join(dir, duckstore.FileName)) + " AS v1",
		"CREATE TABLE v1.main.records (" + v1Columns + ")",
		"CREATE TABLE v1.main._fields (" + v1Fields + ")",
	}
	stmts = append(stmts, inserts("v1.main.records", hot)...)
	stmts = append(stmts, "DETACH v1")
	for day, rows := range archived {
		stmts = append(stmts, "CREATE OR REPLACE TABLE memory.main.a ("+v1Columns+")")
		stmts = append(stmts, inserts("memory.main.a", rows)...)
		stmts = append(stmts, "COPY (SELECT * FROM memory.main.a ORDER BY _id) TO "+lit(ArchivePath(dir, day))+" (FORMAT parquet, COMPRESSION zstd)")
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("%s: %w", q, err)
		}
	}
	return nil
}

// StampArchive rewrites the archive at path with schema version v.
func StampArchive(path string, v int) error {
	db, err := sql.Open("duckdb", "")
	if err != nil {
		return err
	}
	defer db.Close()
	q := "COPY (SELECT * FROM read_parquet(" + lit(path) + ")) TO " + lit(path+".x") +
		" (FORMAT parquet, KV_METADATA {'loghorn.schema_version': " + lit(strconv.Itoa(v)) + "})"
	if _, err := db.Exec(q); err != nil {
		return err
	}
	return os.Rename(path+".x", path)
}

// ArchivePath is the path of dir's archive of t's UTC day.
func ArchivePath(dir string, t time.Time) string {
	return filepath.Join(dir, duckstore.ArchiveDir, "records-"+t.UTC().Format("2006-01-02")+".parquet")
}

func inserts(table string, rows []V1Row) []string {
	var out []string
	for i, r := range rows {
		day := r.Time.Unix() / 86400
		id := day<<32 + int64(i+1)
		out = append(out, fmt.Sprintf("INSERT INTO %s (_id, _time, _time_inherited, _source, _service, _stream, message, attributes, _raw) VALUES (%d, make_timestamp_ns(%d), false, %s, %s, %s, 'v1', '{}', from_hex(%s))",
			table, id, r.Time.UnixNano(), lit(r.Source), lit(r.Service), lit(r.Stream), lit(hex.EncodeToString([]byte(r.Raw)))))
	}
	return out
}

func lit(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
