package query

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/duckstore"
	"github.com/jimbeveridge/loghorn/internal/record"
	"github.com/jimbeveridge/loghorn/internal/schema"
)

// runsT0 is 10:00 on the runs fixture's day.
var runsT0 = time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)

// runsRecs are app shop's runs (instance ids): A on fix-bids, commit
// abc1234, 10:00-12:00 (three records); B and D on main, commit def5678,
// 12:30-12:45 and 12:50-12:55; C with no branch or env, commit fff0000,
// 13:00-13:10; U on main with no commit and no time. Another app's run W
// shares A's lane.
func runsRecs() []record.Record {
	day := int(runsT0.Unix() / 86400)
	var out []record.Record
	add := func(app, inst, branch, commit string, at time.Duration, timed bool) {
		f := map[string]any{"message": "m",
			"otel.resource.host.name": "laptop", "otel.resource.vcs.repository.url.full": "git@github.com:me/shop.git",
			"otel.resource.service.name": "shop-api", "otel.resource.service.instance.id": inst}
		if branch != "" {
			f["otel.resource.vcs.ref.head.name"] = branch
			f["otel.resource.deployment.environment.name"] = "dev"
		}
		if commit != "" {
			f["otel.resource.vcs.ref.head.revision"] = commit
		}
		r := record.Record{AppKey: app, Fields: f, Seq: day<<32 + len(out) + 1}
		if timed {
			r.Time = runsT0.Add(at)
		}
		out = append(out, r)
	}
	add("shop", "A", "fix-bids", "abc1234", 0, true)
	add("shop", "A", "fix-bids", "abc1234", time.Hour, true)
	add("shop", "A", "fix-bids", "abc1234", 2*time.Hour, true)
	add("shop", "B", "main", "def5678", 150*time.Minute, true)
	add("shop", "B", "main", "def5678", 165*time.Minute, true)
	add("shop", "D", "main", "def5678", 170*time.Minute, true)
	add("shop", "D", "main", "def5678", 175*time.Minute, true)
	add("shop", "C", "", "fff0000", 180*time.Minute, true)
	add("shop", "C", "", "fff0000", 190*time.Minute, true)
	add("shop", "U", "main", "", 0, false)
	add("web", "W", "fix-bids", "abc1234", 30*time.Minute, true)
	return out
}

// runsSchema is the runs source's fixed schema.
func runsSchema() schema.Schema {
	return schema.Schema{Source: record.SourceRuns, Fields: duckstore.RunsFields}
}

// rebuiltBackend keeps every record RunSQL rebuilds.
type rebuiltBackend struct {
	backend
	got *[]record.Record
}

func (b rebuiltBackend) Rebuild(id int64, t time.Time, inherited bool, app, source, raw, runID string) record.Record {
	r := b.backend.Rebuild(id, t, inherited, app, source, raw, runID)
	*b.got = append(*b.got, r)
	return r
}

// runKeys runs q over the runs of app shop and returns the rows' keys
// (column key, which q.Columns must hold first) in order.
func runKeys(t *testing.T, b Backend, q Query) []string {
	t.Helper()
	q.Source, q.App = record.SourceRuns, "shop"
	if len(q.Columns) == 0 {
		q.Columns = []string{"key"}
	}
	q.Limit = MaxLimit
	res, err := RunSQL(context.Background(), b, runsSchema(), q, runsT0.Add(24*time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, r := range res.Rows {
		keys = append(keys, fmt.Sprint(r.Cells[0].V))
	}
	return keys
}

func TestRunsSamplesNewestFirst(t *testing.T) {
	var got []record.Record
	b := rebuiltBackend{newBackend(t, runsRecs()), &got}
	q := Query{Range: Range{From: "all"}, Columns: []string{"key", "service", "commit", "records"}}
	if keys := runKeys(t, b, q); !slices.Equal(keys, []string{"C", "D", "B", "A", "U"}) {
		t.Fatalf("keys = %v; want C D B A U (last_time descending, untimed last)", keys)
	}
	if len(got) != 5 {
		t.Fatalf("rebuilt %d records", len(got))
	}
	a := got[3]
	if a.Source != record.SourceRuns || a.AppKey != "shop" || !a.Time.Equal(runsT0.Add(2*time.Hour)) {
		t.Errorf("run A rebuilt as %+v", a)
	}
	if a.Fields["key"] != "A" || a.Fields["service"] != "shop-api" || a.Fields["commit"] != "abc1234" {
		t.Errorf("run A fields = %v", a.Fields)
	}
	if n, ok := a.Fields["records"].(json.Number); !ok || n != "3" {
		t.Errorf("records = %#v; want json.Number 3", a.Fields["records"])
	}
	if ft, ok := a.Fields["first_time"].(string); !ok {
		t.Errorf("first_time = %#v; want its text", a.Fields["first_time"])
	} else if tm, err := time.Parse(time.RFC3339Nano, ft); err != nil || !tm.Equal(runsT0) {
		t.Errorf("first_time = %q (%v); want %s", ft, err, runsT0)
	}
	if _, has := got[0].Fields["branch"]; has {
		t.Errorf("run C has a branch field: %v", got[0].Fields)
	}

	// The cells convert by the fixed schema.
	res, err := RunSQL(context.Background(), b, runsSchema(),
		Query{Source: record.SourceRuns, App: "shop", Range: Range{From: "all"}, Columns: []string{"key", "records", "first_time", "duration_ms"}},
		runsT0.Add(24*time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	row := res.Rows[3]
	if row.Cells[1].V != int64(3) || row.Cells[1].Bad {
		t.Errorf("records cell = %#v", row.Cells[1])
	}
	if row.Cells[2].V != runsT0.Format(time.RFC3339Nano) {
		t.Errorf("first_time cell = %#v", row.Cells[2])
	}
	if row.Cells[3].V != float64(2*time.Hour/time.Millisecond) {
		t.Errorf("duration_ms cell = %#v", row.Cells[3])
	}
}

func TestRunsFilterAndSearch(t *testing.T) {
	b := newBackend(t, runsRecs())
	cases := []struct {
		name string
		q    Query
		want []string
	}{
		{"branch", Query{Filters: []Filter{{Field: "branch", Op: "=", Values: []string{"fix-bids"}}}}, []string{"A"}},
		{"empty branch", Query{Filters: []Filter{{Field: "branch", Op: "empty"}}}, []string{"C"}},
		{"search", Query{Search: "abc12"}, []string{"A"}},
		{"records", Query{Filters: []Filter{{Field: "records", Op: ">=", Values: []string{"2"}}}}, []string{"C", "D", "B", "A"}},
	}
	for _, c := range cases {
		c.q.Range = Range{From: "all"}
		if got := runKeys(t, b, c.q); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v; want %v", c.name, got, c.want)
		}
	}
}

func TestRunsTableGroupByCommit(t *testing.T) {
	b := newBackend(t, runsRecs())
	q := Query{Source: record.SourceRuns, App: "shop", View: "table", GroupBy: []string{"commit"}, Range: Range{From: "all"}}
	res, err := RunSQL(context.Background(), b, runsSchema(), q, runsT0.Add(24*time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	for _, r := range res.Rows {
		got[fmt.Sprint(r.Cells[0].V)] = r.Cells[1].V
	}
	want := map[string]any{"def5678": int64(2), "abc1234": int64(1), "fff0000": int64(1), "<nil>": int64(1)}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("groups = %v; want %v", got, want)
	}
	if fmt.Sprint(res.Rows[0].Cells[0].V) != "def5678" {
		t.Errorf("first group = %v; want def5678 (most runs)", res.Rows[0].Cells)
	}
}

func TestRunsRangeOverlap(t *testing.T) {
	b := newBackend(t, runsRecs())
	at := func(d time.Duration) string { return runsT0.Add(d).Format(time.RFC3339) }
	cases := []struct {
		name string
		rg   Range
		want []string
	}{
		{"inside A", Range{From: at(90 * time.Minute), To: at(105 * time.Minute)}, []string{"A"}},
		{"from only", Range{From: at(time.Hour)}, []string{"C", "D", "B", "A"}},
		{"after A", Range{From: at(150 * time.Minute), To: at(180 * time.Minute)}, []string{"C", "D", "B"}},
		{"to only", Range{To: at(time.Hour)}, []string{"A", "U"}},
		{"relative", Range{From: "1h"}, nil}, // now is a day later
	}
	for _, c := range cases {
		if got := runKeys(t, b, Query{Range: c.rg}); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v; want %v", c.name, got, c.want)
		}
	}
}
