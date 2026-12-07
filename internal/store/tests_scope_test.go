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

// testsRecs is shop's app instance I1 on fix-bids, two test processes (T-a,
// T-b) of test run T1 by test.run.id, and a group record (no identity) with
// a test.* key: ids 1, 2-3, 4.
func testsRecs(base time.Time) []record.Record {
	test := func(id string, at time.Duration) record.Record {
		r := identRec(base.Add(at), "t", ws("fix-bids", "service.name", "shop-api", "service.instance.id", id, "test.run.id", "T1")...)
		r.Fields["test.case.name"] = "Test" + id
		return r
	}
	grp := identRec(base.Add(4*time.Minute), "g", ws("fix-bids")...)
	grp.Fields["test.suite.name"] = "loose"
	return []record.Record{
		identRec(base, "app", ws("fix-bids", "service.name", "shop-api", "service.instance.id", "I1")...),
		test("T-a", time.Minute),
		test("T-b", 2*time.Minute),
		grp,
	}
}

// TestQueryFocusTests: the App scope hides test instances' records (a group
// counts as the app's); Tests shows only them; run=test:T1 selects both
// processes; facet values follow the scope.
func TestQueryFocusTests(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	base := focusBase()
	ids := addAll(s, testsRecs(base))
	f := query.WorkspaceFocus("", sp("laptop"), sp("git@github.com:me/shop.git"), sp("fix-bids"))
	if got, want := rowSeqs(focusQuery(t, s, "shop", &f)), []int{ids[0], ids[3]}; !reflect.DeepEqual(got, want) {
		t.Errorf("App = %v; want %v", got, want)
	}
	f.Tests = query.TestsOnly
	if got, want := rowSeqs(focusQuery(t, s, "shop", &f)), ids[1:3]; !reflect.DeepEqual(got, want) {
		t.Errorf("Tests = %v; want %v", got, want)
	}
	f.Run = "test:T1"
	if got, want := rowSeqs(focusQuery(t, s, "shop", &f)), ids[1:3]; !reflect.DeepEqual(got, want) {
		t.Errorf("run=test:T1 = %v; want %v", got, want)
	}
	lanes, err := s.Runs(context.Background(), query.Focus{App: "shop", Run: query.RunAll, Tests: query.TestsOnly})
	if err != nil || len(lanes) != 1 || len(lanes[0].Runs) != 1 || lanes[0].Runs[0].Key != "test:T1" || lanes[0].Runs[0].Instances != 2 {
		t.Errorf("Tests lanes %+v, %v; want one run test:T1 of 2 instances", lanes, err)
	}
	vals, err := s.FacetValues(context.Background(), query.Focus{App: "shop", Run: query.RunAll}, []query.Facet{query.FacetService})
	if err != nil || len(vals[query.FacetService]) != 2 { // shop-api (I1) and NULL (the group)
		t.Errorf("App service values %+v, %v", vals, err)
	}
	// The default focus prefers the app's own rows.
	df, err := s.DefaultFocus(context.Background(), "shop")
	if err != nil || df == nil || df.Tests != "" {
		t.Errorf("DefaultFocus %+v, %v", df, err)
	}
}

// TestRunsTestsScope: a runs query honours its focus's Tests scope (App
// hides the test run, Tests lists it as one row), and ToSQL agrees; with no
// focus every run is listed.
func TestRunsTestsScope(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	addAll(s, testsRecs(focusBase()))
	sch, _ := s.Schema("shop", record.SourceRuns)
	for _, c := range []struct {
		focus *query.Focus
		want  []string
	}{
		{&query.Focus{Run: query.RunThis}, []string{"I1"}},
		{&query.Focus{Tests: query.TestsOnly, Constraints: map[query.Facet]*string{query.FacetBranch: sp("other")}}, []string{"test:T1"}},
		{nil, []string{"test:T1", "I1"}},
	} {
		q := query.Query{Range: query.Range{From: "all"}, Columns: []string{"key", "test_run_key"}, Focus: c.focus}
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
	got := favSQL(t, s, `SELECT key, test_run, test_run_key FROM loghorn.runs ORDER BY key`, nil)
	if fmt.Sprint(got.Rows) != "[[I1 <nil> I1] [test:T1 T1 test:T1]]" {
		t.Errorf("loghorn.runs test_run %v", got.Rows)
	}
}
