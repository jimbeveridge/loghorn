package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestEnvScope: /api/query reads the focus's env: dev/app hides the test
// run's spans and its Runs row, dev/test shows only them (one Runs row for
// the run's two processes), the old "tests":"only" reads as dev/test, "*"
// is every environment, and a NULL env is a 400.
func TestEnvScope(t *testing.T) {
	test := func(span, at, inst string) string {
		l := focusSpanLine("5", span, "", "TestCart", "internal", at, "main", inst)
		return strings.Replace(l, `"attributes":{}`, `"attributes":{},"otel.resource.test.run.id":"T1"`, 1)
	}
	lines := []string{
		focusSpanLine("1", "11", "", "GET /a", "server", "01", "main", "I1"),
		test("51", "02", "T-a"),
		test("52", "03", "T-b"),
	}
	p := filepath.Join(t.TempDir(), "envs.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, p)
	main := `,"focus":{"host":"laptop","branch":"main","run":"all"%s}`
	for env, want := range map[string]int{
		`,"env":"dev/app"`: 1, `,"env":"dev/test"`: 2, `,"tests":"only"`: 2, `,"env":"*"`: 3, ``: 3,
	} {
		if n := matched(t, f, "shop-api", strings.Replace(main, "%s", env, 1)); n != want {
			t.Errorf("focus %s: %d spans; want %d", env, n, want)
		}
	}
	if n := matched(t, f, "shop-api", `,"focus":{"run":"test:T1","env":"dev/test"}`); n != 2 {
		t.Errorf("run=test:T1: %d spans; want 2", n)
	}
	runs := func(env string) []string {
		t.Helper()
		q := `{"source":"runs","app":"shop-api","range":{"from":"all"},"columns":["key"],"focus":{"run":"this"` + env + `}}`
		code, b := f.do(t, http.MethodPost, "/api/query", q, "")
		var res struct {
			Rows []struct{ Cells []struct{ V any } }
		}
		if code != 200 || json.Unmarshal(b, &res) != nil {
			t.Fatalf("runs query = %d %s", code, b)
		}
		var keys []string
		for _, r := range res.Rows {
			keys = append(keys, r.Cells[0].V.(string))
		}
		slices.Sort(keys)
		return keys
	}
	if got := runs(`,"env":"dev/app"`); !slices.Equal(got, []string{"I1"}) {
		t.Errorf("dev/app runs %v; want I1", got)
	}
	if got := runs(`,"env":"dev/test"`); !slices.Equal(got, []string{"test:T1"}) {
		t.Errorf("dev/test runs %v; want test:T1", got)
	}
	if got := runs(""); !slices.Equal(got, []string{"I1", "test:T1"}) {
		t.Errorf("all envs runs %v; want both", got)
	}
	// No focus: a single app's runs are every run.
	code, b := f.do(t, http.MethodPost, "/api/query", `{"source":"runs","app":"shop-api","range":{"from":"all"},"columns":["key"]}`, "")
	if code != 200 || !strings.Contains(string(b), "test:T1") || !strings.Contains(string(b), "I1") {
		t.Errorf("runs with no focus = %d %s; want both runs", code, b)
	}
	// A runs favorite counts in the focus's env.
	fav := `{"name":"All runs","scope":"app","query":{"source":"runs"}}`
	if code, b := f.do(t, http.MethodPost, "/api/favorites?app=shop-api", fav, ""); code != 200 {
		t.Fatalf("save runs favorite = %d %s", code, b)
	}
	for focus, want := range map[string]int{
		"": 2, "&focus=%7B%22env%22%3A%22dev%2Ftest%22%7D": 1, "&focus=%7B%22tests%22%3A%22only%22%7D": 1, "&focus=%7B%22run%22%3A%22all%22%7D": 2,
	} {
		var got struct{ Favorites []listedResp }
		f.getJSON(t, "/api/favorites?app=shop-api&source=runs&from=all"+focus, &got)
		if len(got.Favorites) != 1 || got.Favorites[0].Count == nil || *got.Favorites[0].Count != want {
			t.Errorf("runs favorite count with focus %q = %+v; want %d", focus, got.Favorites, want)
		}
	}
	code, b = f.do(t, http.MethodPost, "/api/query", `{"source":"otel","app":"shop-api","focus":{"env":null}}`, "")
	wantError(t, code, 400, b)
	// The app's environments, newest first.
	var envs struct {
		Facets map[string][]struct{ Value *string }
	}
	f.getJSON(t, "/api/focus/facets?app=shop-api&facets=env", &envs)
	if e := envs.Facets["env"]; len(e) != 2 || e[0].Value == nil || *e[0].Value != "dev/test" {
		t.Errorf("env facet values %+v", envs)
	}
}
