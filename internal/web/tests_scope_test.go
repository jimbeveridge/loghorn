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

// TestTestsScope: /api/query reads the focus's tests: the App scope hides
// the test run's spans and its Runs row, Tests shows only them (one Runs
// row for the run's two processes), and a bad value is a 400.
func TestTestsScope(t *testing.T) {
	test := func(span, at, inst string) string {
		l := focusSpanLine("5", span, "", "TestCart", "internal", at, "main", inst)
		return strings.Replace(l, `"attributes":{}`, `"attributes":{},"otel.resource.test.run.id":"T1"`, 1)
	}
	lines := []string{
		focusSpanLine("1", "11", "", "GET /a", "server", "01", "main", "I1"),
		test("51", "02", "T-a"),
		test("52", "03", "T-b"),
	}
	p := filepath.Join(t.TempDir(), "tests.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, p)
	main := `,"focus":{"host":"laptop","branch":"main","run":"all"%s}`
	if n := matched(t, f, "shop-api", strings.Replace(main, "%s", "", 1)); n != 1 {
		t.Errorf("App: %d spans; want 1", n)
	}
	if n := matched(t, f, "shop-api", strings.Replace(main, "%s", `,"tests":"only"`, 1)); n != 2 {
		t.Errorf("Tests: %d spans; want 2", n)
	}
	if n := matched(t, f, "shop-api", `,"focus":{"run":"test:T1","tests":"only"}`); n != 2 {
		t.Errorf("run=test:T1: %d spans; want 2", n)
	}
	runs := func(tests string) []string {
		t.Helper()
		q := `{"source":"runs","app":"shop-api","range":{"from":"all"},"columns":["key"],"focus":{"run":"this"` + tests + `}}`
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
		return keys
	}
	if got := runs(""); !slices.Equal(got, []string{"I1"}) {
		t.Errorf("App runs %v; want I1", got)
	}
	if got := runs(`,"tests":"only"`); !slices.Equal(got, []string{"test:T1"}) {
		t.Errorf("Tests runs %v; want test:T1", got)
	}
	// No focus: a single app's runs take the default scope, App.
	code, b := f.do(t, http.MethodPost, "/api/query", `{"source":"runs","app":"shop-api","range":{"from":"all"},"columns":["key"]}`, "")
	if code != 200 || strings.Contains(string(b), "test:T1") || !strings.Contains(string(b), "I1") {
		t.Errorf("runs with no focus = %d %s; want I1 only", code, b)
	}
	// A runs favorite counts in the same scope.
	fav := `{"name":"All runs","scope":"app","query":{"source":"runs"}}`
	if code, b := f.do(t, http.MethodPost, "/api/favorites?app=shop-api", fav, ""); code != 200 {
		t.Fatalf("save runs favorite = %d %s", code, b)
	}
	for focus, want := range map[string]int{"": 1, "&focus=%7B%22tests%22%3A%22only%22%7D": 1, "&focus=%7B%22run%22%3A%22all%22%7D": 1} {
		var got struct{ Favorites []listedResp }
		f.getJSON(t, "/api/favorites?app=shop-api&source=runs&from=all"+focus, &got)
		if len(got.Favorites) != 1 || got.Favorites[0].Count == nil || *got.Favorites[0].Count != want {
			t.Errorf("runs favorite count with focus %q = %+v; want %d", focus, got.Favorites, want)
		}
	}
	code, b = f.do(t, http.MethodPost, "/api/query", `{"source":"otel","app":"shop-api","focus":{"tests":"all"}}`, "")
	wantError(t, code, 400, b)
}
