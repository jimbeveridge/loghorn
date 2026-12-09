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

// workspace is the fixtures' workspace.
func workspace() Focus {
	return WorkspaceFocus("shop", sp(wsHost), sp(wsRepo), sp(wsBranch))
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

// TestResolveWorkspace: a focus reads every row of its workspace; the
// window is their bounds.
func TestResolveWorkspace(t *testing.T) {
	r := Resolve(workspace(), lanesFixture(), hm(10, 25))
	wantKeys(t, "workspace", r.Rows, "b1", "b2", "t1", "w1")
	if !r.From.Equal(hm(7, 0)) || !r.To.Equal(hm(10, 20)) || r.Empty {
		t.Errorf("from %v to %v empty %v", r.From, r.To, r.Empty)
	}
	if info := r.Info(); info == nil || info.Empty {
		t.Errorf("Info = %+v", info)
	}
	if (*Resolved)(nil).Info() != nil {
		t.Error("nil Info")
	}
	none := Resolve(Focus{App: "shop", Constraints: map[Facet]*string{FacetBranch: sp("nope")}}, lanesFixture(), hm(10, 25))
	if !none.Empty || !none.Info().Empty {
		t.Errorf("no match: %+v", none)
	}
}

// TestResolveLaunchAndGroups: launch and group rows are kept like instances.
func TestResolveLaunchAndGroups(t *testing.T) {
	b2 := inst("b2", "shop-api", hm(10, 0), hm(10, 20))
	launch := kinded(inst("x", "shop-api", hm(9, 58), hm(10, 24)), record.IndexLaunch, "launch:x")
	old := kinded(inst("g-old", "shop-api", hm(9, 0), hm(9, 50)), record.IndexGroup, "group:old")
	recent := kinded(inst("g-new", "shop-api", hm(10, 5), hm(10, 15)), record.IndexGroup, "group:new")
	wantKeys(t, "all", Resolve(workspace(), []InstanceRow{b2, launch, old, recent}, hm(10, 30)).Rows, "b2", "launch:x", "group:old", "group:new")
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
	f := Focus{App: "shop", Constraints: map[Facet]*string{FacetBranch: nil}}
	wantKeys(t, "branch NULL", Resolve(f, rows, hm(12, 0)).Rows, "nb")

	c1 := inst("c1", "shop-api", hm(9, 0), hm(9, 10))
	c2 := inst("c2", "shop-worker", hm(9, 0), hm(9, 10))
	c3 := inst("c3", "shop-api", hm(9, 0), hm(9, 10))
	c2.Host = sp("ci")
	c1.Commit, c2.Commit, c3.Commit = sp("abc"), sp("abc"), sp("def")
	g := Focus{App: "shop", Constraints: map[Facet]*string{FacetCommit: sp("abc")}}
	wantKeys(t, "commit abc", Resolve(g, []InstanceRow{c1, c2, c3}, hm(12, 0)).Rows, "c1", "c2")
	// With no as-of time, a row that starts after now is in.
	late := inst("late", "shop-api", hm(13, 0), hm(13, 10))
	late.Commit = sp("abc")
	wantKeys(t, "late", Resolve(g, []InstanceRow{late}, hm(12, 0)).Rows, "late")
}
