package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/query"
	"github.com/jimbeveridge/loghorn/internal/record"
)

// runsStore holds app shop's runs (instance ids) on laptop: A on fix-bids
// (base to base+2h, three records), B and D on main (base+150m-165m and
// base+170m-175m), C with no branch or env (base+176m-178m), and app web's
// run W.
func runsStore(t *testing.T) (*Store, time.Time) {
	t.Helper()
	s := New(ModeHistorical)
	t.Cleanup(func() { s.Close() })
	base := focusBase()
	inst := func(app, branch, id string, at time.Duration) record.Record {
		kv := []string{record.AttrHost, "laptop", record.AttrRepo, "git@github.com:me/shop.git",
			"service.name", "shop-api", "service.instance.id", id}
		if branch != "" {
			kv = append(kv, record.AttrBranch, branch, "deployment.environment.name", "dev")
		}
		r := identRec(base.Add(at), "m", kv...)
		r.AppKey = app
		return r
	}
	addAll(s, []record.Record{
		inst("shop", "fix-bids", "A", 0),
		inst("shop", "fix-bids", "A", time.Hour),
		inst("shop", "fix-bids", "A", 2*time.Hour),
		inst("shop", "main", "B", 150*time.Minute),
		inst("shop", "main", "B", 165*time.Minute),
		inst("shop", "main", "D", 170*time.Minute),
		inst("shop", "main", "D", 175*time.Minute),
		inst("shop", "", "C", 176*time.Minute),
		inst("shop", "", "C", 178*time.Minute),
		inst("web", "main", "W", 30*time.Minute),
	})
	return s, base
}

// runsQuery runs q over the runs of app shop and returns the result and
// the rows' keys (q.Columns must hold key first).
func runsQuery(t *testing.T, s *Store, q query.Query) (query.Result, []string) {
	t.Helper()
	q.Source, q.App = record.SourceRuns, "shop"
	sch, err := s.Schema("shop", record.SourceRuns)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Query(context.Background(), sch, q, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, r := range res.Rows {
		keys = append(keys, fmt.Sprint(r.Cells[0].V))
	}
	return res, keys
}

func TestRunsIgnoreFocus(t *testing.T) {
	s, _ := runsStore(t)
	var f query.Focus
	if err := json.Unmarshal([]byte(`{"host":"other","run":"this"}`), &f); err != nil {
		t.Fatal(err)
	}
	f.App = "shop"
	res, keys := runsQuery(t, s, query.Query{Range: query.Range{From: "all"}, Columns: []string{"key"}, Focus: &f})
	if !slices.Equal(keys, []string{"C", "D", "B", "A"}) {
		t.Errorf("keys = %v; want every run of shop", keys)
	}
	if res.Focus != nil || res.Resolved != nil {
		t.Errorf("result focus = %+v, resolved %+v; want none", res.Focus, res.Resolved)
	}
	// Counts ignore it too.
	sch, _ := s.Schema("shop", record.SourceRuns)
	n, err := s.Counts(context.Background(), sch, record.SourceRuns, []query.CountSpec{{App: "shop"}}, time.Time{}, time.Time{}, &f)
	if err != nil || len(n) != 1 || n[0].N != 4 {
		t.Errorf("counts = %+v, %v; want 4", n, err)
	}
}

func TestRunsSchemaFixed(t *testing.T) {
	s, _ := runsStore(t)
	sch, err := s.Schema("shop", record.SourceRuns)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range sch.Fields {
		paths = append(paths, f.Path+":"+string(f.Type))
	}
	want := "key:string app_key:string env_key:string service:string env:string host:string repo:string branch:string commit:string pid:int first_time:timestamp last_time:timestamp duration_ms:float records:int instances:int is_test:bool test_run:string test_run_key:string"
	if sch.Source != record.SourceRuns || strings.Join(paths, " ") != want {
		t.Errorf("schema %s %v", sch.Source, paths)
	}
}

func TestRunsToSQLMatchesRunSQL(t *testing.T) {
	s, base := runsStore(t)
	at := func(d time.Duration) string { return base.Add(d).Format(time.RFC3339) }
	cases := []query.Query{
		{Search: "LAPTOP", Filters: []query.Filter{{Field: "env", Op: "=", Values: []string{"dev"}}},
			Range: query.Range{From: at(time.Hour), To: at(170 * time.Minute)}},
		{Filters: []query.Filter{{Field: "branch", Op: "empty"}}, Range: query.Range{To: at(177 * time.Minute)}},
		{Search: "fix-bids", Range: query.Range{From: "all"}, Sort: query.Sort{Field: "records", Desc: true}},
		{Range: query.Range{From: "all"}, Sort: query.Sort{Field: "branch"}},
		{Range: query.Range{From: "all"}, Sort: query.Sort{Field: "timestamp"}},
	}
	for i, q := range cases {
		q.Columns = []string{"key", "branch"}
		res, keys := runsQuery(t, s, q)
		if len(keys) == 0 {
			t.Fatalf("case %d: RunSQL found no runs", i)
		}
		q.Source, q.App = record.SourceRuns, "shop"
		sch, _ := s.Schema("shop", record.SourceRuns)
		text, err := query.ToSQL(q, sch, &res)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if strings.Contains(text, "-- focus") {
			t.Errorf("case %d: a focus note in\n%s", i, text)
		}
		out, err := s.SQL(context.Background(), text, 1000, nil)
		if err != nil {
			t.Fatalf("case %d: %v\n%s", i, err, text)
		}
		var got []string
		for _, r := range out.Rows {
			got = append(got, fmt.Sprint(r[0]))
		}
		if !slices.Equal(got, keys) {
			t.Errorf("case %d: ToSQL %v, RunSQL %v\n%s", i, got, keys, text)
		}
	}
	want := map[int][]string{0: {"D", "B", "A"}, 1: {"C"}, 2: {"A"}}
	for i, w := range want {
		q := cases[i]
		q.Columns = []string{"key"}
		if _, keys := runsQuery(t, s, q); !slices.Equal(keys, w) {
			t.Errorf("case %d: %v; want %v", i, keys, w)
		}
	}
}

func TestRunsFavoriteRow(t *testing.T) {
	s, _ := runsStore(t)
	favs := []SQLFavorite{{ID: "dev_runs", Name: "Dev runs", Scope: "global",
		Query: query.Query{Source: record.SourceRuns, Columns: []string{"key"}, Search: "shop",
			Filters: []query.Filter{eqFilter("env", "dev")}}}}
	res := favSQL(t, s, `SELECT source, where_sql FROM loghorn.favorites`, favs)
	if len(res.Rows) != 1 || res.Rows[0][0] != "runs" {
		t.Fatalf("favorites rows %v", res.Rows)
	}
	where := res.Rows[0][1].(string)
	got := favSQL(t, s, `SELECT key FROM loghorn.runs WHERE app_key = 'shop' AND `+where+` ORDER BY key`, favs)
	if fmt.Sprint(got.Rows) != "[[A] [B] [D]]" {
		t.Errorf("where_sql %s selects %v", where, got.Rows)
	}
	if err := sqlErr(t, s, `SELECT * FROM favorites.dev_runs`, favs); err == nil || !strings.Contains(err.Error(), "dev_runs") {
		t.Errorf("favorites.dev_runs: %v; want no such view", err)
	}
}

// TestRunsIsTest: a run with a record in the test.* namespace has is_test
// true, in loghorn.runs and in the runs source, where is_test = false drops it.
func TestRunsIsTest(t *testing.T) {
	s, base := runsStore(t)
	r := identRec(base.Add(177*time.Minute), "m", record.AttrHost, "laptop", "service.name", "shop-api",
		"service.instance.id", "C", "test.case.name", "TestCart")
	r.AppKey = "shop"
	addAll(s, []record.Record{r})
	got := favSQL(t, s, `SELECT key, is_test FROM loghorn.runs WHERE app_key = 'shop' ORDER BY key, is_test`, nil)
	// C has one row per environment: its earlier records are not tests.
	if fmt.Sprint(got.Rows) != "[[A false] [B false] [C false] [C true] [D false]]" {
		t.Errorf("loghorn.runs is_test %v", got.Rows)
	}
	_, keys := runsQuery(t, s, query.Query{Range: query.Range{From: "all"}, Columns: []string{"key"},
		Filters: []query.Filter{{Field: "is_test", Op: "=", Values: []string{"false"}}}})
	if !slices.Equal(keys, []string{"C", "D", "B", "A"}) {
		t.Errorf("is_test = false: %v; want C D B A", keys)
	}
}
