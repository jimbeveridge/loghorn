package store

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/query"
	"github.com/jimbeveridge/loghorn/internal/record"
	"github.com/jimbeveridge/loghorn/internal/schema"
)

const res = "otel.resource."

// identRec is a log record of app shop at at, with message msg and the
// resource attributes kv (attr, value pairs, without the otel.resource.
// prefix).
func identRec(at time.Time, msg string, kv ...string) record.Record {
	f := map[string]any{"message": msg}
	for i := 0; i < len(kv); i += 2 {
		f[res+kv[i]] = kv[i+1]
	}
	return record.Record{Source: record.SourceLog, AppKey: "shop", Time: at, Fields: f, Raw: []byte(msg)}
}

// ws is the identity of a checkout of branch on host laptop.
func ws(branch string, kv ...string) []string {
	return append([]string{record.AttrHost, "laptop", record.AttrRepo, "git@github.com:me/shop.git", record.AttrBranch, branch}, kv...)
}

// focusBase is a time a few hours back, so as-of now sees every record.
func focusBase() time.Time { return time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second) }

// addAll adds recs and returns their ids in order.
func addAll(s *Store, recs []record.Record) []int {
	start := len(s.Records())
	for _, r := range recs {
		s.Add(r, time.Time{})
	}
	s.Flush()
	ids := make([]int, len(recs))
	for i := range recs {
		ids[i] = start + i + 1
	}
	return ids
}

// focusQuery runs a samples query of app's logs over all time with focus f.
func focusQuery(t *testing.T, s *Store, app string, f *query.Focus) query.Result {
	t.Helper()
	sch, err := s.Schema(app, record.SourceLog)
	if err != nil {
		t.Fatal(err)
	}
	sch = schema.Effective(sch, nil)
	q := query.Query{Source: record.SourceLog, App: app, Range: query.Range{From: "all"}, Limit: query.MaxLimit, Focus: f}
	r, err := s.Query(context.Background(), sch, q, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func rowSeqs(r query.Result) []int {
	var out []int
	for _, row := range r.Rows {
		out = append(out, row.Seq)
	}
	sort.Ints(out)
	return out
}

func sp(s string) *string { return &s }

// workspaceRecs is two worktrees of shop on laptop (main and fix-bids),
// each with two restarts of shop-api: ids 1-2 and 3-4 are main's, 5-6 and
// 7-8 fix-bids'. fix-bids' second instance starts at base+40m.
func workspaceRecs(base time.Time) []record.Record {
	inst := func(branch, id string, at time.Time, msg string) record.Record {
		return identRec(at, msg, ws(branch, "service.name", "shop-api", "service.instance.id", id)...)
	}
	return []record.Record{
		inst("main", "I1", base, "ok"),
		inst("main", "I1", base.Add(5*time.Minute), "err"),
		inst("main", "I2", base.Add(20*time.Minute), "ok"),
		inst("main", "I2", base.Add(25*time.Minute), "err"),
		inst("fix-bids", "I3", base.Add(time.Second), "ok"),
		inst("fix-bids", "I3", base.Add(5*time.Minute+time.Second), "err"),
		inst("fix-bids", "I4", base.Add(40*time.Minute), "ok"),
		inst("fix-bids", "I4", base.Add(45*time.Minute), "err"),
	}
}

func TestQueryFocusWorkspace(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	base := focusBase()
	ids := addAll(s, workspaceRecs(base))
	f := &query.Focus{Constraints: map[query.Facet]*string{query.FacetHost: sp("laptop"), query.FacetBranch: sp("fix-bids")}, Run: query.RunThis}
	r := focusQuery(t, s, "shop", f)
	if got := rowSeqs(r); !reflect.DeepEqual(got, ids[6:8]) {
		t.Errorf("This run = %v; want %v", got, ids[6:8])
	}
	if r.Focus == nil || r.Focus.Since == nil || !r.Focus.Since.Equal(base.Add(40*time.Minute)) || r.Focus.Empty {
		t.Errorf("Focus = %+v; want since %v", r.Focus, base.Add(40*time.Minute))
	}
	if r.Resolved == nil || r.Resolved.Focus.App != "shop" {
		t.Errorf("Resolved = %+v", r.Resolved)
	}
	if f.App != "" {
		t.Errorf("the caller's focus was changed: App %q", f.App)
	}
	f.Run = query.RunAll
	if got := rowSeqs(focusQuery(t, s, "shop", f)); !reflect.DeepEqual(got, ids[4:8]) {
		t.Errorf("run all = %v; want %v", got, ids[4:8])
	}
	// Without a focus: every record.
	if r := focusQuery(t, s, "shop", nil); r.Matched != 8 || r.Focus != nil {
		t.Errorf("no focus: matched %d, focus %+v", r.Matched, r.Focus)
	}
}

func TestQueryFocusGroups(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	base := focusBase()
	test := identRec(base.Add(4*time.Minute), "e")
	test.Fields["test.case.name"] = "TestE"
	ids := addAll(s, []record.Record{
		identRec(base, "a", "deployment.environment.name", "staging"),
		identRec(base.Add(time.Minute), "b", "deployment.environment.name", "dev"),
		identRec(base.Add(2*time.Minute), "c", "deployment.environment.name", "staging"),
		identRec(base.Add(3*time.Minute), "d"),
		test,
	})
	// Groups of each deployment environment, and of none, are dev/app; the
	// record with a test key is dev/test.
	for _, run := range []string{query.RunAll, query.RunThis} {
		for env, want := range map[string][]int{record.EnvDevApp: ids[:4], record.EnvDevTest: ids[4:]} {
			f := &query.Focus{Constraints: map[query.Facet]*string{query.FacetEnv: sp(env)}, Run: run}
			if run == query.RunThis && env == record.EnvDevApp {
				want = ids[:4] // This run with no instances keeps every group
			}
			if got := rowSeqs(focusQuery(t, s, "shop", f)); !reflect.DeepEqual(got, want) {
				t.Errorf("run %s env %s: %v; want %v", run, env, got, want)
			}
		}
	}
	f := &query.Focus{Constraints: map[query.Facet]*string{query.FacetService: nil}, Run: query.RunAll}
	if got := rowSeqs(focusQuery(t, s, "shop", f)); !reflect.DeepEqual(got, ids) {
		t.Errorf("no env: %v; want %v", got, ids)
	}
}

func TestQueryFocusEmpty(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	addAll(s, workspaceRecs(focusBase()))
	f := &query.Focus{Constraints: map[query.Facet]*string{query.FacetBranch: sp("nope")}, Run: query.RunAll}
	r := focusQuery(t, s, "shop", f)
	if r.Matched != 0 || len(r.Rows) != 0 || r.StreamTotal != 0 || r.Focus == nil || !r.Focus.Empty {
		t.Errorf("matched %d, rows %d, total %d, focus %+v", r.Matched, len(r.Rows), r.StreamTotal, r.Focus)
	}
}

func TestQueryFocusAllApps(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	addAll(s, workspaceRecs(focusBase()))
	f := &query.Focus{Constraints: map[query.Facet]*string{query.FacetBranch: sp("nope")}, Run: query.RunAll}
	r := focusQuery(t, s, "*", f)
	if r.Matched != 8 || r.Focus != nil || r.Resolved != nil {
		t.Errorf("All apps: matched %d, focus %+v", r.Matched, r.Focus)
	}
}

func TestQueryFocusManyInstances(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	base := focusBase()
	const n = 5000
	recs := make([]record.Record, 0, n+3)
	for i := range n {
		recs = append(recs, identRec(base.Add(time.Duration(i)*time.Millisecond), "m",
			ws("main", "service.name", "shop-api", "service.instance.id", fmt.Sprintf("I%d", i))...))
	}
	for i := range 3 {
		recs = append(recs, identRec(base.Add(time.Duration(i)*time.Millisecond), "o",
			ws("other", "service.name", "shop-api", "service.instance.id", fmt.Sprintf("O%d", i))...))
	}
	addAll(s, recs)
	f := &query.Focus{Constraints: map[query.Facet]*string{query.FacetBranch: sp("main")}, Run: query.RunAll}
	r := focusQuery(t, s, "shop", f)
	if r.Matched != n || len(r.Rows) != n {
		t.Errorf("matched %d, rows %d; want %d", r.Matched, len(r.Rows), n)
	}
}

// countingBackend counts the statements sent through it.
type countingBackend struct {
	query.Backend
	n *int
}

func (c countingBackend) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	*c.n++
	return c.Backend.QueryContext(ctx, q, args...)
}

func TestCountsFocus(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	addAll(s, workspaceRecs(focusBase()))
	sch, err := s.Schema("shop", record.SourceLog)
	if err != nil {
		t.Fatal(err)
	}
	var stmts int
	queryBackend = func(b query.Backend) query.Backend { return countingBackend{b, &stmts} }
	defer func() { queryBackend = func(b query.Backend) query.Backend { return b } }()
	specs := []query.CountSpec{{App: "shop"}, {App: "shop", Search: "err"}}
	count := func(f *query.Focus) []int {
		t.Helper()
		got, err := s.Counts(context.Background(), sch, record.SourceLog, specs, time.Time{}, time.Time{}, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []int
		for _, c := range got {
			if c.Err != "" {
				t.Fatalf("count error %s", c.Err)
			}
			out = append(out, c.N)
		}
		return out
	}
	stmts = 0
	f := &query.Focus{App: "shop", Constraints: map[query.Facet]*string{query.FacetBranch: sp("fix-bids")}, Run: query.RunAll}
	if got := count(f); !reflect.DeepEqual(got, []int{4, 2}) || stmts != 1 {
		t.Errorf("fix-bids counts = %v in %d statements; want [4 2] in 1", got, stmts)
	}
	f.Run = query.RunThis
	if got := count(f); !reflect.DeepEqual(got, []int{2, 1}) {
		t.Errorf("fix-bids This run counts = %v; want [2 1]", got)
	}
	if got := count(nil); !reflect.DeepEqual(got, []int{8, 4}) {
		t.Errorf("no focus counts = %v; want [8 4]", got)
	}
	// All apps: the focus does not apply.
	f.App = "*"
	if got := count(f); !reflect.DeepEqual(got, []int{8, 4}) {
		t.Errorf("All apps counts = %v; want [8 4]", got)
	}
}

func TestAggregateFocus(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	base := focusBase()
	in := func(r record.Record, branch, inst string) record.Record {
		r.AppKey = "shop"
		kv := ws(branch, "service.instance.id", inst)
		for i := 0; i < len(kv); i += 2 {
			r.Fields[res+kv[i]] = kv[i+1]
		}
		return r
	}
	for _, r := range []record.Record{
		in(span(t, "1", "11", "", "GET /a", "shop-api", base), "main", "I1"),
		// Root 11's child, in the other workspace.
		in(span(t, "1", "12", "0000000000000011", "db", "shop-api", base.Add(time.Millisecond)), "fix-bids", "I2"),
		in(span(t, "2", "21", "", "GET /a", "shop-api", base.Add(time.Second)), "fix-bids", "I2"),
		in(span(t, "3", "31", "", "GET /a", "shop-api", base.Add(2*time.Second)), "main", "I1"),
	} {
		s.Add(r, time.Time{})
	}
	s.Flush()
	f := &query.Focus{Constraints: map[query.Facet]*string{query.FacetBranch: sp("main")}, Run: query.RunAll}
	got, err := s.AggregateRecords("GET /a", "shop", time.Time{}, time.Time{}, f)
	if err != nil {
		t.Fatal(err)
	}
	if ids := spanIDs(got); !reflect.DeepEqual(ids, []string{"11", "12", "31"}) {
		t.Errorf("main = %v; want [11 12 31]", ids)
	}
	if f.App != "" {
		t.Errorf("the caller's focus was changed: App %q", f.App)
	}
	// All apps: the focus does not apply.
	got, err = s.AggregateRecords("GET /a", "*", time.Time{}, time.Time{}, f)
	if ids := spanIDs(got); err != nil || !reflect.DeepEqual(ids, []string{"11", "12", "21", "31"}) {
		t.Errorf("All apps = %v, %v", ids, err)
	}
}
