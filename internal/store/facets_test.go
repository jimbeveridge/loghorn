package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/query"
	"github.com/jimbeveridge/loghorn/internal/record"
)

const shopRepo = "git@github.com:me/shop.git"

// wsRec is a record of app on host in a checkout of repo and branch ("" is
// absent), from instance inst, at at.
func wsRec(app, host, repo, branch, inst string, at time.Time, kv ...string) record.Record {
	attrs := []string{record.AttrHost, host, "service.name", "shop-api", "service.instance.id", inst}
	if repo != "" {
		attrs = append(attrs, record.AttrRepo, repo)
	}
	if branch != "" {
		attrs = append(attrs, record.AttrBranch, branch)
	}
	r := identRec(at, "m", append(attrs, kv...)...)
	r.AppKey = app
	return r
}

func strOf(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

// threeWorkspaces is main@laptop (active), fix-bids@laptop (last record 10
// minutes ago) and main@ci (no repo), all of app shop.
func threeWorkspaces(now time.Time) []record.Record {
	return []record.Record{
		wsRec("shop", "ci", "", "main", "C1", now.Add(-2*time.Hour)),
		wsRec("shop", "ci", "", "main", "C1", now.Add(-time.Hour)),
		wsRec("shop", "laptop", shopRepo, "fix-bids", "F1", now.Add(-30*time.Minute)),
		wsRec("shop", "laptop", shopRepo, "fix-bids", "F1", now.Add(-10*time.Minute)),
		wsRec("shop", "laptop", shopRepo, "main", "M1", now.Add(-20*time.Minute)),
		wsRec("shop", "laptop", shopRepo, "main", "M1", now.Add(-time.Minute)),
		wsRec("other", "laptop", shopRepo, "main", "O1", now.Add(-time.Second)),
	}
}

func TestFacetPairs(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	now := time.Now().UTC().Truncate(time.Second)
	addAll(s, threeWorkspaces(now))
	pairs, err := s.FacetPairs(context.Background(), query.Focus{App: "shop"}, query.WorkspaceFacets)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		host, repo, branch string
		n                  int64
		active             bool
	}
	var got []row
	for _, p := range pairs {
		got = append(got, row{strOf(p.Values[query.FacetHost]), strOf(p.Values[query.FacetRepo]), strOf(p.Values[query.FacetBranch]), p.N, p.Active})
		if _, ok := p.Values[query.FacetRepo]; !ok {
			t.Errorf("pair %+v has no repo key", p.Values)
		}
	}
	want := []row{
		{"laptop", shopRepo, "main", 2, true},
		{"laptop", shopRepo, "fix-bids", 2, false},
		{"ci", "<nil>", "main", 2, false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("pairs = %+v; want %+v", got, want)
	}
	if !pairs[0].Last.Equal(now.Add(-time.Minute)) || !pairs[2].First.Equal(now.Add(-2*time.Hour)) {
		t.Errorf("bounds: %v %v", pairs[0].Last, pairs[2].First)
	}
	// A constraint narrows the pairs.
	f := query.Focus{App: "shop", Constraints: map[query.Facet]*string{query.FacetRepo: nil}}
	pairs, err = s.FacetPairs(context.Background(), f, query.WorkspaceFacets)
	if err != nil || len(pairs) != 1 || strOf(pairs[0].Values[query.FacetHost]) != "ci" {
		t.Errorf("repo NULL: %+v %v", pairs, err)
	}
}

func TestFacetValuesUnconstrained(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	now := time.Now().UTC().Truncate(time.Second)
	addAll(s, threeWorkspaces(now))
	f := query.Focus{App: "shop", Constraints: map[query.Facet]*string{query.FacetHost: sp("laptop")}}
	vals, err := s.FacetValues(context.Background(), f, []query.Facet{query.FacetBranch, query.FacetRepo, query.FacetEnv})
	if err != nil {
		t.Fatal(err)
	}
	var branches []string
	for _, v := range vals[query.FacetBranch] {
		branches = append(branches, strOf(v.Value))
	}
	if !reflect.DeepEqual(branches, []string{"main", "fix-bids"}) || !vals[query.FacetBranch][0].Active || vals[query.FacetBranch][1].Active {
		t.Errorf("branch = %+v", vals[query.FacetBranch])
	}
	if r := vals[query.FacetRepo]; len(r) != 1 || strOf(r[0].Value) != shopRepo || r[0].N != 4 {
		t.Errorf("repo = %+v", r)
	}
	if e := vals[query.FacetEnv]; len(e) != 1 || strOf(e[0].Value) != record.EnvDevApp || e[0].N != 4 {
		t.Errorf("env = %+v", e)
	}
	if len(vals) != 3 {
		t.Errorf("facets = %v", vals)
	}
}

func TestStoreRuns(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	now := time.Now().UTC().Truncate(time.Second)
	addAll(s, threeWorkspaces(now))
	lanes, err := s.Runs(context.Background(), query.Focus{App: "shop", Constraints: map[query.Facet]*string{query.FacetHost: sp("laptop")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(lanes) != 2 {
		t.Fatalf("lanes = %+v", lanes)
	}
}

func TestDefaultFocusStore(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	if f, err := s.DefaultFocus(context.Background(), "shop"); f != nil || err != nil {
		t.Errorf("empty store: %+v %v", f, err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	addAll(s, threeWorkspaces(now))
	f, err := s.DefaultFocus(context.Background(), "shop")
	if err != nil || f == nil {
		t.Fatalf("%+v %v", f, err)
	}
	if got := f.Key(); got != devApp(query.WorkspaceFocus("shop", sp("laptop"), sp(shopRepo), sp("main"))).Key() || f.Run != query.RunAll {
		t.Errorf("default = %s; want main's workspace, all runs", got)
	}
	f, err = s.DefaultFocus(context.Background(), "nope")
	if f != nil || err != nil {
		t.Errorf("unknown app: %+v %v", f, err)
	}
}

func locate(t *testing.T, s *Store, r LocateRequest) LocateResult {
	t.Helper()
	res, err := s.Locate(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestLocateRepoBranch(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	now := time.Now().UTC().Truncate(time.Second)
	addAll(s, threeWorkspaces(now))
	res := locate(t, s, LocateRequest{Repo: shopRepo, Branch: "fix-bids", Host: "laptop", App: "x"})
	want := devApp(query.WorkspaceFocus("shop", sp("laptop"), sp(shopRepo), sp("fix-bids")))
	if res.Step != "repo+branch" || res.App != "shop" || res.Focus.Key() != want.Key() {
		t.Errorf("located %+v (%s)", res, res.Focus.Key())
	}
	// The other workspaces of shop, latest first; not other's.
	var cands []string
	for _, c := range res.Candidates {
		cands = append(cands, c.App+":"+strOf(c.Branch)+"@"+strOf(c.Host))
	}
	if !reflect.DeepEqual(cands, []string{"shop:main@laptop", "shop:main@ci"}) || !res.Candidates[0].Active || res.Candidates[1].Active {
		t.Errorf("candidates = %v %+v", cands, res.Candidates)
	}
}

func TestLocateBranchOnly(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	now := time.Now().UTC().Truncate(time.Second)
	addAll(s, []record.Record{wsRec("shop", "laptop", "", "fix-bids", "A", now.Add(-time.Minute))})
	res := locate(t, s, LocateRequest{Repo: shopRepo, Branch: "fix-bids", Host: "laptop"})
	want := devApp(query.WorkspaceFocus("shop", sp("laptop"), nil, sp("fix-bids")))
	if res.Step != "branch" || res.Focus.Key() != want.Key() {
		t.Errorf("located %+v (%s)", res, res.Focus.Key())
	}
	if v, ok := res.Focus.Constraints[query.FacetRepo]; !ok || v != nil {
		t.Errorf("repo constraint = %v, %v; want null", v, ok)
	}
	// A repo-less row of another repo's branch is not taken when the data
	// has the repo: only NULL-repo rows match the branch step.
	s2 := New(ModeHistorical)
	defer s2.Close()
	addAll(s2, []record.Record{wsRec("shop", "laptop", "git@github.com:me/other.git", "fix-bids", "A", now)})
	if res := locate(t, s2, LocateRequest{Repo: shopRepo, Branch: "fix-bids", Host: "laptop"}); res.Step != "none" {
		t.Errorf("other repo matched: %+v", res)
	}
	// With no origin, the branch matches any repo.
	if res := locate(t, s2, LocateRequest{Branch: "fix-bids", Host: "laptop"}); res.Step != "branch" ||
		strOf(res.Focus.Constraints[query.FacetRepo]) != "git@github.com:me/other.git" {
		t.Errorf("no origin: %+v", res)
	}
}

func TestLocateNoBranch(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	now := time.Now().UTC().Truncate(time.Second)
	addAll(s, []record.Record{
		wsRec("shop", "ci", "", "", "B", now),
		wsRec("shop", "laptop", "", "", "A", now.Add(-time.Minute)),
	})
	res := locate(t, s, LocateRequest{Repo: shopRepo, Branch: "fix-bids", Host: "laptop", App: "shop"})
	want := devApp(query.WorkspaceFocus("shop", sp("laptop"), nil, nil))
	if res.Step != "no-branch" || res.Focus.Key() != want.Key() {
		t.Errorf("located %+v (%s)", res, res.Focus.Key())
	}
	// run's "<dir>-<cmd>" app of the checkout is the checkout's too.
	if res := locate(t, s, LocateRequest{Repo: shopRepo, Branch: "fix-bids", Host: "laptop", App: "sho"}); res.Step != "none" {
		t.Errorf("unrelated prefix: %+v", res)
	}
	// Only on the preferred host.
	if res := locate(t, s, LocateRequest{Repo: shopRepo, Branch: "fix-bids", Host: "elsewhere", App: "shop"}); res.Step != "none" {
		t.Errorf("other host: %+v", res)
	}
}

// An identity-less app of another checkout, or an app that sends branches
// (here on main), is not a new branch's no-branch workspace: step none.
func TestLocateNoBranchUnrelated(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	now := time.Now().UTC().Truncate(time.Second)
	addAll(s, []record.Record{
		wsRec("redis", "laptop", "", "", "R", now),
		wsRec("shop-npm", "laptop", shopRepo, "main", "M", now.Add(-time.Hour)),
		wsRec("shop-npm", "laptop", "", "", "N", now.Add(-time.Minute)),
	})
	res := locate(t, s, LocateRequest{Repo: shopRepo, Branch: "new", Host: "laptop", App: "shop"})
	want := devApp(query.WorkspaceFocus("shop-npm", sp("laptop"), sp(shopRepo), sp("new")))
	if res.Step != "none" || res.App != "shop-npm" || res.Focus.Key() != want.Key() {
		t.Errorf("located %+v (%s)", res, res.Focus.Key())
	}
	// The run prefix finds a no-branch app of the checkout.
	addAll(s, []record.Record{wsRec("shop-web", "laptop", "", "", "W", now.Add(-2*time.Minute))})
	if res := locate(t, s, LocateRequest{Repo: shopRepo, Branch: "new", Host: "laptop", App: "shop"}); res.Step != "no-branch" || res.App != "shop-web" {
		t.Errorf("prefix: %+v", res)
	}
}

func TestLocateDetached(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	now := time.Now().UTC().Truncate(time.Second)
	const sha = "9c01e2f0000000000000000000000000000000aa"
	addAll(s, []record.Record{
		wsRec("shop", "laptop", shopRepo, "", "A", now, record.AttrCommit, sha),
		wsRec("shop", "laptop", shopRepo, "main", "B", now.Add(-time.Minute), record.AttrCommit, "1111111"),
	})
	res := locate(t, s, LocateRequest{Repo: shopRepo, Commit: sha, Host: "laptop"})
	if res.Step != "repo+commit" || res.App != "shop" || res.Focus.Run != query.RunAll ||
		strOf(res.Focus.Constraints[query.FacetCommit]) != sha || strOf(res.Focus.Constraints[query.FacetHost]) != "laptop" ||
		strOf(res.Focus.Constraints[query.FacetRepo]) != shopRepo {
		t.Errorf("located %+v (%s)", res, res.Focus.Key())
	}
	if _, ok := res.Focus.Constraints[query.FacetBranch]; ok {
		t.Errorf("branch constrained: %s", res.Focus.Key())
	}
	// Another commit has nothing yet: shop sends branches, so its detached
	// (NULL-branch) records are not a no-branch workspace.
	if res := locate(t, s, LocateRequest{Repo: shopRepo, Commit: "abc", Host: "laptop", App: "shop"}); res.Step != "none" || res.App != "shop" {
		t.Errorf("another commit: %+v", res)
	}
	// Nothing on that branch: none, the branch's workspace, all runs.
	if res := locate(t, s, LocateRequest{Repo: shopRepo, Branch: "brand-new", Host: "elsewhere", App: "shop"}); res.Step != "none" || res.Focus.Run != query.RunAll {
		t.Errorf("none with a branch: %+v (%s)", res, res.Focus.Key())
	}
	// Nothing at that commit, nor on the host: none, with the commit and run all.
	res = locate(t, s, LocateRequest{Repo: shopRepo, Commit: "abc", Host: "elsewhere", App: "shop"})
	if res.Step != "none" || res.Focus.Run != query.RunAll || strOf(res.Focus.Constraints[query.FacetCommit]) != "abc" {
		t.Errorf("none: %+v (%s)", res, res.Focus.Key())
	}
}

func TestLocatePrefersHost(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	now := time.Now().UTC().Truncate(time.Second)
	addAll(s, []record.Record{
		wsRec("shop", "laptop", shopRepo, "main", "A", now.Add(-time.Hour)),
		wsRec("shop", "ci", shopRepo, "main", "B", now),
	})
	if res := locate(t, s, LocateRequest{Repo: shopRepo, Branch: "main", Host: "laptop"}); strOf(res.Focus.Constraints[query.FacetHost]) != "laptop" {
		t.Errorf("laptop: %s", res.Focus.Key())
	}
	if res := locate(t, s, LocateRequest{Repo: shopRepo, Branch: "main", Host: "other"}); strOf(res.Focus.Constraints[query.FacetHost]) != "ci" {
		t.Errorf("latest: %s", res.Focus.Key())
	}
}

func TestLocateNothingStore(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	addAll(s, threeWorkspaces(time.Now().UTC()))
	// The app named like the checkout, when the index has it.
	res := locate(t, s, LocateRequest{Repo: shopRepo, Branch: "new", Host: "laptop", App: "shop"})
	want := devApp(query.WorkspaceFocus("shop", sp("laptop"), sp(shopRepo), sp("new")))
	if res.Step != "none" || res.App != "shop" || res.Focus.Key() != want.Key() {
		t.Errorf("located %+v (%s)", res, res.Focus.Key())
	}
	if len(res.Candidates) != 4 { // every app's workspaces
		t.Errorf("candidates = %+v", res.Candidates)
	}
	// Else the app that last sent the repo (other, a second ago).
	if res := locate(t, s, LocateRequest{Repo: shopRepo, Branch: "new", Host: "laptop", App: "x"}); res.Step != "none" || res.App != "other" {
		t.Errorf("by repo: %+v", res)
	}
	// Else the app named, or the default app with none.
	for app, want := range map[string]string{"x": "x", "": record.DefaultApp} {
		if res := locate(t, s, LocateRequest{Repo: "git@github.com:me/else.git", Branch: "new", Host: "laptop", App: app}); res.Step != "none" || res.App != want {
			t.Errorf("app %q: %+v; want %s", app, res, want)
		}
	}
}

// envWorkspaces: shop's main@laptop has dev/app (M1, an hour ago) and a
// newer dev/test (M2); its fix-bids@laptop only dev/test (F1); cart has
// only dev/test.
func envWorkspaces(now time.Time) []record.Record {
	test := []string{"test.case.name", "TestX"}
	return []record.Record{
		wsRec("shop", "laptop", shopRepo, "main", "M1", now.Add(-time.Hour)),
		wsRec("shop", "laptop", shopRepo, "main", "M2", now.Add(-2*time.Minute), test...),
		wsRec("shop", "laptop", shopRepo, "fix-bids", "F1", now.Add(-time.Minute), test...),
		wsRec("cart", "laptop", "git@github.com:me/cart.git", "main", "C1", now.Add(-time.Minute), test...),
	}
}

// TestDefaultFocusPrefersDevApp: the default focus takes the newest dev/app
// row's workspace and env over a newer dev/test row; an app with only
// dev/test rows gets dev/test.
func TestDefaultFocusPrefersDevApp(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	addAll(s, envWorkspaces(time.Now().UTC().Truncate(time.Second)))
	f, err := s.DefaultFocus(context.Background(), "shop")
	if err != nil || f == nil || f.Env() != record.EnvDevApp || strOf(f.Constraints[query.FacetBranch]) != "main" {
		t.Errorf("shop default %+v, %v; want main, dev/app", f, err)
	}
	f, err = s.DefaultFocus(context.Background(), "cart")
	if err != nil || f == nil || f.Env() != record.EnvDevTest {
		t.Errorf("cart default %+v, %v; want dev/test", f, err)
	}
}

// TestLocateEnv: Locate's focus takes the matched workspace's dev/app when
// it has one, else its newest env; step none takes the app's, and none when
// the app has no rows.
func TestLocateEnv(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	addAll(s, envWorkspaces(time.Now().UTC().Truncate(time.Second)))
	for _, c := range []struct {
		r         LocateRequest
		step, env string
	}{
		{LocateRequest{Repo: shopRepo, Branch: "main", Host: "laptop", App: "shop"}, StepRepoBranch, record.EnvDevApp},
		{LocateRequest{Repo: shopRepo, Branch: "fix-bids", Host: "laptop", App: "shop"}, StepRepoBranch, record.EnvDevTest},
		{LocateRequest{Repo: "git@github.com:me/else.git", Branch: "new", Host: "laptop", App: "shop"}, StepNone, record.EnvDevApp},
		{LocateRequest{Repo: "git@github.com:me/else.git", Branch: "new", Host: "laptop", App: "zzz"}, StepNone, ""},
	} {
		res := locate(t, s, c.r)
		if res.Step != c.step || res.Focus.Env() != c.env {
			t.Errorf("%+v: step %s env %q; want %s %q", c.r, res.Step, res.Focus.Env(), c.step, c.env)
		}
		if _, has := res.Focus.Constraints[query.FacetEnv]; has != (c.env != "") {
			t.Errorf("%+v: constraints %v", c.r, res.Focus.Constraints)
		}
	}
}

// TestFacetValuesEnv: the app's environments list newest first, and an env
// narrows the workspaces to those seen in it.
func TestFacetValuesEnv(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	addAll(s, envWorkspaces(time.Now().UTC().Truncate(time.Second)))
	ctx := context.Background()
	vals, err := s.FacetValues(ctx, query.Focus{App: "shop"}, []query.Facet{query.FacetEnv})
	var envs []string
	for _, v := range vals[query.FacetEnv] {
		envs = append(envs, strOf(v.Value))
	}
	if err != nil || !reflect.DeepEqual(envs, []string{record.EnvDevTest, record.EnvDevApp}) {
		t.Errorf("envs %v, %v", envs, err)
	}
	f := query.Focus{App: "shop", Constraints: map[query.Facet]*string{query.FacetEnv: sp(record.EnvDevApp)}}
	pairs, err := s.FacetPairs(ctx, f, query.WorkspaceFacets)
	if err != nil || len(pairs) != 1 || strOf(pairs[0].Values[query.FacetBranch]) != "main" {
		t.Errorf("dev/app workspaces %+v, %v", pairs, err)
	}
}

// devApp is f with env dev/app, as Locate and DefaultFocus set it for an
// app whose records carry no test key.
func devApp(f query.Focus) query.Focus { return envFocus(f, record.EnvDevApp) }
