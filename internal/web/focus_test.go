package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jimbeveridge/loghorn/internal/store"
)

// newRunsFixture serves shop-api spans on host laptop with no repo: branch
// main's older instance I0 (one span), its latest I1 (two spans, the last
// record of all) and fix-bids' I2 (two spans).
func newRunsFixture(t *testing.T) *fixture {
	t.Helper()
	lines := []string{
		focusSpanLine("9", "91", "", "GET /a", "server", "00", "main", "I0"),
		focusSpanLine("1", "11", "", "GET /a", "server", "01", "main", "I1"),
		focusSpanLine("2", "21", "", "GET /a", "server", "02", "fix-bids", "I2"),
		focusSpanLine("2", "22", "0000000000000021", "db", "client", "03", "fix-bids", "I2"),
		focusSpanLine("3", "31", "", "GET /a", "server", "04", "main", "I1"),
	}
	p := filepath.Join(t.TempDir(), "runs.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return newFixture(t, p)
}

// matched runs a focus-less spans query of app over all time.
func matched(t *testing.T, f *fixture, app, focus string) int {
	t.Helper()
	body := `{"source":"otel","app":"` + app + `","range":{"from":"all"}` + focus + `}`
	code, b := f.do(t, http.MethodPost, "/api/query", body, "")
	var res struct{ Matched int }
	if code != 200 || json.Unmarshal(b, &res) != nil {
		t.Fatalf("query %s = %d %s", body, code, b)
	}
	return res.Matched
}

func TestDefaultFocus(t *testing.T) {
	f := newRunsFixture(t)
	// No focus: main@laptop (the latest record's workspace), all runs: I0
	// and I1.
	if n := matched(t, f, "shop-api", ""); n != 3 {
		t.Errorf("no focus: %d; want 3", n)
	}
	// This run, asked for: I1.
	if n := matched(t, f, "shop-api", `,"focus":{"host":"laptop","branch":"main","run":"this"}`); n != 2 {
		t.Errorf("main this run: %d; want 2", n)
	}
	// An explicit focus wins.
	if n := matched(t, f, "shop-api", `,"focus":{"run":"all"}`); n != 5 {
		t.Errorf("run all: %d; want 5", n)
	}
	// An app with no records: no default, nothing to narrow.
	if n := matched(t, f, "nope", ""); n != 0 {
		t.Errorf("nope: %d", n)
	}
	var agg struct{ Traces int }
	f.getJSON(t, "/api/aggregate?name=GET%20%2Fa&app=shop-api&from=all", &agg)
	if agg.Traces != 3 {
		t.Errorf("aggregate: %d traces; want 3", agg.Traces)
	}
}

func TestDefaultFocusNotUnderAll(t *testing.T) {
	f := newRunsFixture(t)
	if n := matched(t, f, "*", ""); n != 5 {
		t.Errorf("all apps: %d; want 5", n)
	}
	if n := matched(t, f, "*", `,"focus":{"branch":"main"}`); n != 5 {
		t.Errorf("all apps with a focus: %d; want 5", n)
	}
	for _, app := range []string{"", "*"} {
		var agg struct{ Traces int }
		f.getJSON(t, "/api/aggregate?name=GET%20%2Fa&from=all&app="+app+"&focus="+url.QueryEscape(`{"branch":"main"}`), &agg)
		if agg.Traces != 4 {
			t.Errorf("aggregate app %q: %d traces; want 4", app, agg.Traces)
		}
	}
	var got struct{ Favorites []listedResp }
	f.getJSON(t, "/api/favorites?app=*&source=otel&from=all", &got)
	if l, ok := find(got.Favorites, "global", "", "kind_server"); !ok || l.Count == nil || *l.Count != 4 {
		t.Errorf("kind_server under All = %+v", l)
	}
}

func TestRunsEndpoint(t *testing.T) {
	f := newRunsFixture(t)
	type run struct {
		Key       string
		Commit    *string
		N         int
		Instances int
		This      bool
	}
	var got struct {
		Lanes []struct {
			Facets map[string]*string
			Runs   []run
		}
	}
	f.getJSON(t, "/api/focus/runs?app=shop-api&focus="+url.QueryEscape(`{"host":"laptop","run":"all"}`), &got)
	if len(got.Lanes) != 2 {
		t.Fatalf("lanes = %+v", got.Lanes)
	}
	for _, l := range got.Lanes {
		this := 0
		for _, r := range l.Runs {
			if r.This {
				this++
			}
		}
		if this != 1 {
			t.Errorf("lane %v: %d runs in This run; want 1", l.Facets, this)
		}
		if _, ok := l.Facets["repo"]; !ok || l.Facets["repo"] != nil {
			t.Errorf("lane facets %v: want repo null", l.Facets)
		}
	}
	main := got.Lanes[0]
	if *main.Facets["branch"] != "main" || len(main.Runs) != 2 || main.Runs[0].Key != "I1" || !main.Runs[0].This || main.Runs[0].N != 2 {
		t.Errorf("main lane = %+v", main)
	}
	// No focus: the default (main), one lane.
	f.getJSON(t, "/api/focus/runs?app=shop-api", &got)
	if len(got.Lanes) != 1 {
		t.Errorf("default lanes = %+v", got.Lanes)
	}
	for _, bad := range []string{"app=*", "app=shop-api&focus=%7Bbad"} {
		code, b := f.do(t, http.MethodGet, "/api/focus/runs?"+bad, "", "")
		wantError(t, code, 400, b)
	}
}

func TestFacetsEndpoint(t *testing.T) {
	f := newRunsFixture(t)
	var pairs struct {
		Pairs []struct {
			Values map[string]*string
			N      int
			Active bool
		}
	}
	f.getJSON(t, "/api/focus/facets?app=shop-api&pairs=host,repo,branch", &pairs)
	if len(pairs.Pairs) != 2 || *pairs.Pairs[0].Values["branch"] != "main" || pairs.Pairs[0].N != 3 {
		t.Fatalf("pairs = %+v", pairs)
	}
	if v, ok := pairs.Pairs[0].Values["repo"]; !ok || v != nil {
		t.Errorf("repo = %v, %v; want null", v, ok)
	}
	var facets struct {
		Facets map[string][]struct {
			Value *string
			N     int
		}
	}
	f.getJSON(t, "/api/focus/facets?app=shop-api&focus="+url.QueryEscape(`{"host":"laptop"}`), &facets)
	if _, ok := facets.Facets["host"]; ok || len(facets.Facets) != 5 {
		t.Errorf("unconstrained facets = %v", facets.Facets)
	}
	if b := facets.Facets["branch"]; len(b) != 2 || *b[0].Value != "main" {
		t.Errorf("branch = %+v", b)
	}
	facets.Facets = nil // Unmarshal merges into a map it already holds
	f.getJSON(t, "/api/focus/facets?app=shop-api&facets=branch", &facets)
	if len(facets.Facets) != 1 || len(facets.Facets["branch"]) != 2 {
		t.Errorf("facets=branch: %v", facets.Facets)
	}
	for _, bad := range []string{"app=*", "app=shop-api&facets=bogus", "app=shop-api&pairs=host,nope", "app=shop-api&pairs=", "app=shop-api&focus=%7Bbad"} {
		code, b := f.do(t, http.MethodGet, "/api/focus/facets?"+bad, "", "")
		wantError(t, code, 400, b)
	}
}

func TestLocateNothing(t *testing.T) {
	f := newRunsFixture(t)
	var got struct {
		Step       string
		App        string
		Focus      map[string]*string
		Candidates []struct{ App string }
		URL        string
	}
	f.getJSON(t, "/api/focus/locate?repo="+url.QueryEscape("git@github.com:me/shop.git")+"&branch=new&host=laptop&app=shop", &got)
	// No app shop: run's shop-api ("<dir>-<cmd>") is where the records will go.
	if got.Step != "none" || got.App != "shop-api" {
		t.Errorf("located %+v", got)
	}
	if len(got.Focus) != 5 || *got.Focus["env"] != "dev/app" || *got.Focus["host"] != "laptop" || *got.Focus["repo"] != "git@github.com:me/shop.git" ||
		*got.Focus["branch"] != "new" || *got.Focus["run"] != "all" {
		t.Errorf("focus = %v", got.Focus)
	}
	const want = "/?app=shop-api&host=laptop&repo=git%40github.com%3Ame%2Fshop.git&branch=new&env=dev%2Fapp&run=all"
	if got.URL != want {
		t.Errorf("url = %s; want %s", got.URL, want)
	}
	if len(got.Candidates) != 2 {
		t.Errorf("candidates = %+v", got.Candidates)
	}
	// A match: the branch with a NULL repo, which the URL keeps empty.
	f.getJSON(t, "/api/focus/locate?repo="+url.QueryEscape("git@github.com:me/shop.git")+"&branch=fix-bids&host=laptop", &got)
	if got.Step != "branch" || got.App != "shop-api" || got.URL != "/?app=shop-api&host=laptop&repo=&branch=fix-bids&env=dev%2Fapp&run=all" {
		t.Errorf("branch: %+v", got)
	}
	code, b := f.do(t, http.MethodGet, "/api/focus/locate?branch=x&app=*", "", "")
	wantError(t, code, 400, b)
}

func TestSessionHost(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := store.New(store.ModeHistorical)
	srv := httptest.NewServer(New(Options{Store: st, ConfigBase: t.TempDir(), Host: "laptop"}))
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL + "/api/session")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got struct{ Host string }
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || got.Host != "laptop" {
		t.Errorf("host = %q, %v", got.Host, err)
	}
}
