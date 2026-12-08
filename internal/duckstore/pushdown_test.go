package duckstore_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/duckstore"
	"github.com/jimbeveridge/loghorn/internal/duckstore/duckstoretest"
	"github.com/jimbeveridge/loghorn/internal/duckstore/plantest"
	"github.com/jimbeveridge/loghorn/internal/record"
	"github.com/jimbeveridge/loghorn/internal/schema"
)

// pushdownModel is the model the tests apply: a log and a span table and one
// favorite whose view selects from spans.
func pushdownModel() (core, views []string) {
	return duckstore.ModelDDL(duckstore.Model{
		Tables: []duckstore.ModelTable{
			{Source: record.SourceLog, Fields: []schema.Field{{Path: "message", Type: schema.TString}}},
			{Source: record.SourceOtel, Fields: []schema.Field{
				{Path: "name", Type: schema.TString},
				{Path: "duration_ms", Type: schema.TFloat},
			}},
		},
		Favorites: []duckstore.ModelFavorite{{
			ID: "slow", Name: "slow", Scope: "global", Table: "spans", RangeFrom: "all", RangeTo: "now",
			View: "SELECT * FROM spans WHERE name = 'GET /x'",
		}},
	})
}

// TestModelTimePushdown: a "time" filter on a model table (or a favorite's
// view over one) reaches every records scan as a filter on _ts, on the file
// engine (table plus archives) and on the memory engine.
func TestModelTimePushdown(t *testing.T) {
	file := duckstoretest.OpenPushdown(t, t.TempDir())
	defer file.Close()
	mem, err := duckstore.OpenMemory(config.Input{}, func(s string) { t.Log(s) })
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	for _, r := range duckstoretest.PushdownRecords() {
		mem.Add(r)
	}
	if !mem.Sync(time.Minute) {
		t.Fatal("sync timed out")
	}
	engines := []struct {
		name string
		e    *duckstore.Engine
		min  plantest.Scans
	}{
		{"file", file, duckstoretest.PushdownScans},
		{"memory", mem, plantest.Scans{Tables: 1}},
	}
	from, to := duckstoretest.PushdownFrom, duckstoretest.PushdownTo
	type pred struct {
		sql  string
		args []any
	}
	preds := []pred{
		{`"time" >= ?`, []any{from}},
		{`"time" < ?`, []any{to}},
		{`"time" BETWEEN ? AND ?`, []any{from, to}},
		// Holds only because every part has a record at PushdownLate.
		{`"time" >= now() - INTERVAL 1 HOUR`, nil},
	}
	core, views := pushdownModel()
	for _, eng := range engines {
		t.Run(eng.name, func(t *testing.T) {
			err := eng.e.WithModel(context.Background(), core, views, func() error {
				return eng.e.ReadOnly(context.Background(), func(conn *sql.Conn) error {
					for _, table := range []string{"logs", "spans", `favorites."slow"`} {
						for _, p := range preds {
							if table != "logs" && table != "spans" && p.sql != preds[0].sql {
								continue
							}
							q := `SELECT seq FROM ` + table + ` WHERE ` + p.sql
							if _, err := plantest.Check(conn, q, p.args, "_ts", eng.min); err != nil {
								t.Errorf("%s: %v", q, err)
							}
						}
					}
					return nil
				})
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestModelTimePushdownDetectsCast: the check fails on a view that casts
// _time, the shape the model had before _ts.
func TestModelTimePushdownDetectsCast(t *testing.T) {
	e := duckstoretest.OpenPushdown(t, t.TempDir())
	defer e.Close()
	if _, err := e.DB().Exec(`CREATE VIEW memory.main.old_logs AS SELECT CAST(timezone('UTC', _time) AS TIMESTAMPTZ) AS "time" FROM memory.main.all_records WHERE _source = 'log'`); err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"_ts", "_time"} {
		_, err := plantest.Check(e.DB(), `SELECT "time" FROM old_logs WHERE "time" >= ?`, []any{duckstoretest.PushdownFrom}, col, plantest.Scans{})
		if err == nil || !strings.Contains(err.Error(), "has no filter on "+col) {
			t.Errorf("column %s: error = %v, want a missing filter", col, err)
		}
	}
}
