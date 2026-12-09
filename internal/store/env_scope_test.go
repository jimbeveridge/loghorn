package store

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/query"
	"github.com/jimbeveridge/loghorn/internal/record"
)

// envFocus is f with env constrained to env.
func envFocus(f query.Focus, env string) query.Focus {
	if f.Constraints == nil {
		f.Constraints = map[query.Facet]*string{}
	}
	f.Constraints[query.FacetEnv] = &env
	return f
}

// envRecs is shop's instance I1 on fix-bids writing B (no test key, dev/app)
// then A (test.case.name, dev/test): one process split between two
// environments; then two test processes (T-a, T-b) of test run T1 by
// test.run.id: ids 1-4.
func envRecs(base time.Time) []record.Record {
	test := func(r record.Record) record.Record {
		r.Fields["test.case.name"] = "Test" + r.Fields["message"].(string)
		return r
	}
	inst := func(id string, at time.Duration, kv ...string) record.Record {
		return identRec(base.Add(at), id, ws("fix-bids", append([]string{"service.name", "shop-api", "service.instance.id", id}, kv...)...)...)
	}
	return []record.Record{
		identRec(base, "B", ws("fix-bids", "service.name", "shop-api", "service.instance.id", "I1")...),
		test(identRec(base.Add(time.Minute), "A", ws("fix-bids", "service.name", "shop-api", "service.instance.id", "I1")...)),
		test(inst("T-a", 2*time.Minute, "test.run.id", "T1")),
		test(inst("T-b", 3*time.Minute, "test.run.id", "T1")),
	}
}

// TestQueryFocusEnvSplitProcess: a process whose records split shows only
// its test records under dev/test, only the others under dev/app, and both
// with no env; a test run selects its processes; runs and facet values
// follow the env.
func TestQueryFocusEnvSplitProcess(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	ids := addAll(s, envRecs(focusBase()))
	ctx := context.Background()
	f := query.WorkspaceFocus("", sp("laptop"), sp("git@github.com:me/shop.git"), sp("fix-bids"))
	if got := rowSeqs(focusQuery(t, s, "shop", &f)); !reflect.DeepEqual(got, ids) {
		t.Errorf("no env = %v; want %v", got, ids)
	}
	for _, c := range []struct {
		env, run string
		want     []int
	}{
		{record.EnvDevApp, "", ids[:1]},
		{record.EnvDevTest, "", ids[1:]},
		{record.EnvDevTest, "I1", ids[1:2]},
		{record.EnvDevApp, "I1", ids[:1]},
		{record.EnvDevTest, "test:T1", ids[2:]},
	} {
		ef := envFocus(f, c.env)
		if c.run != "" {
			ef.Run = c.run
		}
		if got := rowSeqs(focusQuery(t, s, "shop", &ef)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("env %s run %q = %v; want %v", c.env, c.run, got, c.want)
		}
	}
	lanes, err := s.Runs(ctx, query.Focus{App: "shop", Run: query.RunAll})
	runs := map[string]query.Run{}
	for _, l := range lanes {
		for _, r := range l.Runs {
			runs[r.Key] = r
		}
	}
	if err != nil || len(runs) != 2 || runs["I1"].Instances != 1 || runs["I1"].N != 2 || runs["test:T1"].Instances != 2 {
		t.Errorf("all envs runs %+v, %v; want I1 (one instance, 2 records) and test:T1 (2 instances)", runs, err)
	}
	vals, err := s.FacetValues(ctx, envFocus(query.Focus{App: "shop", Run: query.RunAll}, record.EnvDevApp), []query.Facet{query.FacetService})
	if err != nil || len(vals[query.FacetService]) != 1 || vals[query.FacetService][0].N != 1 {
		t.Errorf("dev/app service values %+v, %v", vals, err)
	}
}

// TestRunsEnvScope: a runs query keeps its focus's env (a split process is
// a run in each), and ToSQL and Counts agree; with no env every run is
// listed.
func TestRunsEnvScope(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	addAll(s, envRecs(focusBase()))
	sch, _ := s.Schema("shop", record.SourceRuns)
	devTest := envFocus(query.Focus{Run: query.RunThis, Constraints: map[query.Facet]*string{query.FacetBranch: sp("other")}}, record.EnvDevTest)
	devApp := envFocus(query.Focus{}, record.EnvDevApp)
	for _, c := range []struct {
		focus *query.Focus
		want  []string
	}{
		{&devTest, []string{"test:T1", "I1"}},
		{&devApp, []string{"I1"}},
		{&query.Focus{Run: query.RunThis}, []string{"test:T1", "I1", "I1"}},
		{nil, []string{"test:T1", "I1", "I1"}},
	} {
		q := query.Query{Range: query.Range{From: "all"}, Columns: []string{"key", "env_key"}, Focus: c.focus}
		res, keys := runsQuery(t, s, q)
		if !slices.Equal(keys, c.want) {
			t.Errorf("focus %+v: %v; want %v", c.focus, keys, c.want)
		}
		q.Source, q.App = record.SourceRuns, "shop"
		text, err := query.ToSQL(q, sch, &res)
		if err != nil {
			t.Fatal(err)
		}
		out, err := s.SQL(context.Background(), text, 1000, nil)
		if err != nil {
			t.Fatalf("%v\n%s", err, text)
		}
		var got []string
		for _, r := range out.Rows {
			got = append(got, fmt.Sprint(r[0]))
		}
		if !slices.Equal(got, keys) {
			t.Errorf("focus %+v: ToSQL %v, RunSQL %v\n%s", c.focus, got, keys, text)
		}
		n, err := s.Counts(context.Background(), sch, record.SourceRuns, []query.CountSpec{{App: "shop"}}, time.Time{}, time.Time{}, c.focus)
		if err != nil || len(n) != 1 || n[0].N != len(c.want) {
			t.Errorf("focus %+v: counts %+v, %v; want %d", c.focus, n, err, len(c.want))
		}
	}
	got := favSQL(t, s, `SELECT key, env_key, test_run, test_run_key FROM loghorn.runs ORDER BY key, env_key`, nil)
	if fmt.Sprint(got.Rows) != "[[I1 dev/app <nil> I1] [I1 dev/test <nil> I1] [test:T1 dev/test T1 test:T1]]" {
		t.Errorf("loghorn.runs %v", got.Rows)
	}
}
