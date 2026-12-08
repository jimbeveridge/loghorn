package query

import (
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/record"
)

var rd = time.Date(2026, 11, 17, 0, 0, 0, 0, time.UTC)

// hm is 2026-11-17 at h:m UTC.
func hm(h, m int) time.Time { return rd.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }

const (
	wsHost   = "laptop"
	wsRepo   = "git@github.com:me/shop.git"
	wsBranch = "fix-bids"
)

var nextID int64

// inst is an instance row of app shop in the fix-bids workspace, env dev.
func inst(key, service string, first, last time.Time) InstanceRow {
	nextID += 100
	return InstanceRow{Kind: record.IndexInstance, Key: key, App: "shop",
		Host: sp(wsHost), Repo: sp(wsRepo), Branch: sp(wsBranch), Env: sp("dev"), Service: sp(service), Commit: sp("c-" + key),
		First: first, Last: last, FirstID: nextID, LastID: nextID + 50, N: 10}
}

func kinded(r InstanceRow, kind, key string) InstanceRow {
	r.Kind, r.Key = kind, key
	return r
}

func keys(rows []InstanceRow) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r.Key)
	}
	sort.Strings(out)
	return out
}

func wantKeys(t *testing.T, what string, rows []InstanceRow, want ...string) {
	t.Helper()
	sort.Strings(want)
	if want == nil {
		want = []string{}
	}
	if got := keys(rows); !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %v; want %v", what, got, want)
	}
}

// workspace is the fixtures' workspace, This run (WorkspaceFocus reads all
// runs). A new test of This run must set Run: RunThis too: Run "" reads
// all runs.
func workspace() Focus {
	f := WorkspaceFocus("shop", sp(wsHost), sp(wsRepo), sp(wsBranch))
	f.Run = RunThis
	return f
}

// lanesFixture: backend runs at 09:00 and 10:00, a worker at 09:30, and a
// test tier last run 07:00-08:00.
func lanesFixture() []InstanceRow {
	return []InstanceRow{
		inst("b1", "shop-api", hm(9, 0), hm(9, 55)),
		inst("b2", "shop-api", hm(10, 0), hm(10, 20)),
		inst("w1", "shop-worker", hm(9, 30), hm(10, 10)),
		inst("t1", "shop-test", hm(7, 0), hm(8, 0)),
	}
}

// TestResolveNoRunIsAll: a focus that names no run (the workspace preset,
// the page's default) reads every run of the workspace.
func TestResolveNoRunIsAll(t *testing.T) {
	r := Resolve(WorkspaceFocus("shop", sp(wsHost), sp(wsRepo), sp(wsBranch)), lanesFixture(), hm(10, 25))
	wantKeys(t, "no run", r.Rows, "b1", "b2", "t1", "w1")
	if !r.Since.IsZero() {
		t.Errorf("since = %v; want none outside This run", r.Since)
	}
}

func TestResolveThisRunLanes(t *testing.T) {
	rows := lanesFixture()
	now := hm(10, 25)
	r := Resolve(workspace(), rows, now)
	wantKeys(t, "This run", r.Rows, "b2", "w1")
	if !r.Since.Equal(hm(9, 30)) || !r.From.Equal(hm(9, 30)) || !r.To.Equal(hm(10, 20)) || r.Empty {
		t.Errorf("since %v from %v to %v empty %v", r.Since, r.From, r.To, r.Empty)
	}
	if info := r.Info(); info.Since == nil || !info.Since.Equal(hm(9, 30)) || info.Empty {
		t.Errorf("Info = %+v", info)
	}

	lanes := Lanes(workspace(), rows, now)
	if len(lanes) != 3 {
		t.Fatalf("lanes = %+v", lanes)
	}
	// By latest activity: backend (10:20), worker (10:10), test (08:00).
	order := []string{"shop-api", "shop-worker", "shop-test"}
	for i, l := range lanes {
		if *l.Facets[FacetService] != order[i] {
			t.Errorf("lane %d = %s; want %s", i, *l.Facets[FacetService], order[i])
		}
		if _, ok := l.Facets[FacetCommit]; ok {
			t.Error("a lane has a commit facet")
		}
	}
	be := lanes[0].Runs
	if len(be) != 2 || be[0].Key != "b2" || !be[0].This || be[1].Key != "b1" || be[1].This {
		t.Errorf("backend runs = %+v", be)
	}
	if *be[0].Commit != "c-b2" || be[0].N != 10 || be[0].Instances != 1 || !be[0].First.Equal(hm(10, 0)) {
		t.Errorf("backend run = %+v", be[0])
	}
	if tr := lanes[2].Runs; len(tr) != 1 || tr[0].This {
		t.Errorf("test tier runs = %+v; want one, not This", tr)
	}
}

func TestResolveThisRunAt(t *testing.T) {
	f := workspace()
	f.At = hm(9, 45)
	r := Resolve(f, lanesFixture(), hm(10, 25))
	wantKeys(t, "This run at 09:45", r.Rows, "b1", "w1")
}

func TestResolveRunAttribute(t *testing.T) {
	a := inst("i1", "shop-api", hm(9, 0), hm(9, 10))
	b := inst("i2", "shop-api", hm(9, 5), hm(9, 20))
	a.RunValue, b.RunValue = sp("S1"), sp("S1")
	c := inst("i3", "shop-api", hm(8, 0), hm(8, 10))
	rows := []InstanceRow{a, b, c}
	lanes := Lanes(workspace(), rows, hm(10, 0))
	if len(lanes) != 1 || len(lanes[0].Runs) != 2 {
		t.Fatalf("lanes = %+v", lanes)
	}
	run := lanes[0].Runs[0]
	if run.Key != "run:S1" || run.Instances != 2 || run.N != 20 || !run.This || !run.First.Equal(hm(9, 0)) || !run.Last.Equal(hm(9, 20)) {
		t.Errorf("run = %+v", run)
	}
	wantKeys(t, "This run", Resolve(workspace(), rows, hm(10, 0)).Rows, "i1", "i2")
	f := workspace()
	f.Run = "run:S1"
	wantKeys(t, "run:S1", Resolve(f, rows, hm(10, 0)).Rows, "i1", "i2")
}

func TestResolveLaunchAndGroups(t *testing.T) {
	b2 := inst("b2", "shop-api", hm(10, 0), hm(10, 20))
	launch := kinded(inst("x", "shop-api", hm(9, 58), hm(10, 24)), record.IndexLaunch, "launch:x")
	old := kinded(inst("g-old", "shop-api", hm(9, 0), hm(9, 50)), record.IndexGroup, "group:old")
	recent := kinded(inst("g-new", "shop-api", hm(10, 5), hm(10, 15)), record.IndexGroup, "group:new")
	r := Resolve(workspace(), []InstanceRow{b2, launch, old, recent}, hm(10, 30))
	wantKeys(t, "This run", r.Rows, "b2", "launch:x", "group:new")
	if !r.Since.Equal(hm(9, 58)) { // the launch overlaps b2, so it is a run of This run
		t.Errorf("since = %v", r.Since)
	}
	// A launch with no OTLP instance is its lane's run.
	alone := Resolve(workspace(), []InstanceRow{launch, recent}, hm(10, 30))
	wantKeys(t, "launch alone", alone.Rows, "launch:x", "group:new")
	f := workspace()
	f.Run = RunAll
	wantKeys(t, "all", Resolve(f, []InstanceRow{b2, launch, old, recent}, hm(10, 30)).Rows, "b2", "launch:x", "group:old", "group:new")
}

func TestResolveThisRunOnlyGroups(t *testing.T) {
	g1 := kinded(inst("a", "shop-api", hm(1, 0), hm(2, 0)), record.IndexGroup, "group:a")
	g2 := kinded(inst("b", "shop-api", hm(8, 0), hm(9, 0)), record.IndexGroup, "group:b")
	r := Resolve(workspace(), []InstanceRow{g1, g2}, hm(12, 0))
	wantKeys(t, "only groups", r.Rows, "group:a", "group:b")
	if r.Empty || !r.Since.IsZero() || r.Info().Since != nil {
		t.Errorf("Empty %v Since %v", r.Empty, r.Since)
	}
}

func TestResolveConstraints(t *testing.T) {
	a := inst("a", "shop-api", hm(9, 0), hm(9, 10))
	nb := inst("nb", "shop-api", hm(9, 0), hm(9, 10))
	nb.Branch = nil
	empty := inst("e", "shop-api", hm(9, 0), hm(9, 10))
	empty.Branch = sp("")
	other := inst("o", "shop-api", hm(9, 0), hm(9, 10))
	other.App = "other"
	other.Branch = nil
	rows := []InstanceRow{a, nb, empty, other}
	f := Focus{App: "shop", Constraints: map[Facet]*string{FacetBranch: nil}, Run: RunAll}
	wantKeys(t, "branch NULL", Resolve(f, rows, hm(12, 0)).Rows, "nb")

	c1 := inst("c1", "shop-api", hm(9, 0), hm(9, 10))
	c2 := inst("c2", "shop-worker", hm(9, 0), hm(9, 10))
	c3 := inst("c3", "shop-api", hm(9, 0), hm(9, 10))
	c2.Host = sp("ci")
	c1.Commit, c2.Commit, c3.Commit = sp("abc"), sp("abc"), sp("def")
	g := Focus{App: "shop", Constraints: map[Facet]*string{FacetCommit: sp("abc")}, Run: RunAll}
	wantKeys(t, "commit abc", Resolve(g, []InstanceRow{c1, c2, c3}, hm(12, 0)).Rows, "c1", "c2")
	// A row that starts after at is out.
	late := inst("late", "shop-api", hm(13, 0), hm(13, 10))
	wantKeys(t, "late", Resolve(g, []InstanceRow{late}, hm(12, 0)).Rows)
}

func TestResolveRunKey(t *testing.T) {
	rows := lanesFixture()
	f := workspace()
	f.Run = "b1"
	r := Resolve(f, rows, hm(10, 25))
	wantKeys(t, "run b1", r.Rows, "b1")
	if !r.Since.IsZero() {
		t.Errorf("since = %v; want zero for a run key", r.Since)
	}
	f.Run = "nope"
	if r := Resolve(f, rows, hm(10, 25)); !r.Empty || !r.Info().Empty {
		t.Errorf("unknown run: %+v", r)
	}
	if (*Resolved)(nil).Info() != nil {
		t.Error("nil Info")
	}
}

func TestResolveConcurrentRuns(t *testing.T) {
	// Pre-fork workers of one server: one lane, interleaved pids, each its
	// own run. This run keeps all of them, not only the last one started.
	w1 := kinded(inst("p1", "shop-api", hm(9, 0), hm(11, 0)), record.IndexPid, "pid:p1")
	w2 := kinded(inst("p2", "shop-api", hm(9, 1), hm(10, 59)), record.IndexPid, "pid:p2")
	w3 := kinded(inst("p3", "shop-api", hm(9, 2), hm(11, 0)), record.IndexPid, "pid:p3")
	old := inst("old", "shop-api", hm(7, 0), hm(8, 0)) // replaced: ended before they started
	r := Resolve(workspace(), []InstanceRow{w1, w2, w3, old}, hm(11, 5))
	wantKeys(t, "workers", r.Rows, "pid:p1", "pid:p2", "pid:p3")
	if !r.Since.Equal(hm(9, 0)) {
		t.Errorf("since = %v", r.Since)
	}

	// A long-running server beside a short one-off of the same service: the
	// one-off started last and is long over, but the lane is live.
	server := inst("srv", "shop-api", hm(8, 0), hm(12, 0))
	oneOff := inst("one", "shop-api", hm(9, 0), hm(9, 5))
	r = Resolve(workspace(), []InstanceRow{server, oneOff}, hm(12, 0))
	wantKeys(t, "server and one-off", r.Rows, "srv", "one")
	lanes := Lanes(workspace(), []InstanceRow{server, oneOff}, hm(12, 0))
	if len(lanes) != 1 || !lanes[0].Runs[0].This || !lanes[0].Runs[1].This {
		t.Errorf("lanes = %+v", lanes)
	}
}
