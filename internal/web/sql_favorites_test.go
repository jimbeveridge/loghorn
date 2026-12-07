package web

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jimbeveridge/loghorn/internal/favorites"
	"github.com/jimbeveridge/loghorn/internal/query"
)

func TestSQLListsFavorites(t *testing.T) {
	base := t.TempDir()
	book := &favorites.Book{Base: base}
	q := query.Query{Filters: []query.Filter{{Field: "severity", Op: "=", Values: []string{"ERROR"}}}}
	if _, err := book.Create("*", favorites.ScopeGlobal, favorites.Favorite{Name: "Everywhere", Query: q}); err != nil {
		t.Fatal(err)
	}
	if _, err := book.Create("shop-api", favorites.ScopeApp, favorites.Favorite{Name: "Shop errors", Query: q}); err != nil {
		t.Fatal(err)
	}
	c, _ := sqlServerBase(t, 1, base)
	resp, body := postSQL(t, c, "http://loghorn/api/sql", `{"sql":"SELECT id, name, scope, app_key FROM loghorn.favorites","format":"jsonl","limit":1000}`)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	got := map[string]string{} // id -> scope/app_key
	var app, global bool
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		var r struct{ ID, Scope, App_key, Name string }
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		got[r.ID] = r.Scope
		app = app || (r.Name == "Shop errors" && r.Scope == "app" && r.App_key == "shop-api")
		global = global || (r.Name == "Everywhere" && r.Scope == "global" && r.App_key == "")
	}
	if !app || !global {
		t.Fatalf("app=%v global=%v in %s", app, global, body)
	}
	for _, b := range favorites.Builtins() {
		if got[b.ID] != "global" {
			t.Errorf("built-in %s missing or not global: %q", b.ID, got[b.ID])
		}
	}
}

func TestFavoriteURL(t *testing.T) {
	l := favorites.Listed{
		Favorite: favorites.Favorite{ID: "slow", Query: query.Query{
			Range: query.Range{From: "this-run"},
			Focus: &query.Focus{App: "shop-api", Run: "r1"},
			Cell:  &query.HeatCell{},
		}},
		Scope: favorites.ScopeApp, App: "shop-api",
	}
	u := favoriteURL(4380, l)
	if !strings.HasPrefix(u, "http://127.0.0.1:4380/?") {
		t.Fatal(u)
	}
	parsed, err := url.Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	v := parsed.Query()
	if v.Get("fav") != "app:shop-api:slow" {
		t.Fatalf("fav = %q", v.Get("fav"))
	}
	for _, p := range []string{"host", "repo", "branch", "run", "commit", "at"} {
		if _, ok := v[p]; ok {
			t.Fatalf("parameter %s in %s", p, u)
		}
	}
	var q map[string]any
	if err := json.Unmarshal([]byte(v.Get("q")), &q); err != nil {
		t.Fatal(err)
	}
	if q["app"] != "shop-api" || q["range"].(map[string]any)["from"] != "all" {
		t.Fatalf("q = %v", q)
	}
	for _, k := range []string{"focus", "cell", "offset"} {
		if _, ok := q[k]; ok {
			t.Fatalf("q has %s: %v", k, q)
		}
	}
	if !strings.HasPrefix(favoriteURL(0, l), "/?") {
		t.Fatal(favoriteURL(0, l))
	}
	l.Scope, l.App = favorites.ScopeGlobal, ""
	gv, _ := url.Parse(favoriteURL(4380, l))
	var gq map[string]any
	if err := json.Unmarshal([]byte(gv.Query().Get("q")), &gq); err != nil {
		t.Fatal(err)
	}
	if gv.Query().Get("fav") != "global:slow" {
		t.Fatalf("fav = %q", gv.Query().Get("fav"))
	}
	if _, ok := gq["app"]; ok {
		t.Fatalf("global q has app: %v", gq)
	}
}

func TestSQLFavoritesFileBroken(t *testing.T) {
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "queries.toml"), []byte("this is [not toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ := sqlServerBase(t, 1, base)
	resp, body := postSQL(t, c, "http://loghorn/api/sql", `{"sql":"SELECT count(*) AS n FROM loghorn.favorites WHERE id = 'kind_server'"}`)
	if resp.StatusCode != 200 || body != "n\n1\n" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	if n := resp.Header.Get("X-Loghorn-Note"); !strings.HasPrefix(n, "favorites unavailable") {
		t.Fatalf("note = %q", n)
	}
}
