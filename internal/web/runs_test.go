package web

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jimbeveridge/loghorn/internal/duckstore"
	"github.com/jimbeveridge/loghorn/internal/schema"
)

// TestRunsEndpoints: /api/query and GET /api/schema serve the runs source
// (the focus ignored, the schema fixed and read-only), favorites can save
// and count a runs query, and every endpoint that cannot serve runs
// answers 400.
func TestRunsEndpoints(t *testing.T) {
	f := newRunsFixture(t)
	q := `{"source":"runs","app":"shop-api","range":{"from":"all"},"columns":["key","branch"],"focus":{"host":"other","run":"this"}}`
	code, b := f.do(t, http.MethodPost, "/api/query", q, "")
	var res struct {
		Matched int
		Rows    []struct{ Cells []struct{ V any } }
	}
	if code != 200 || json.Unmarshal(b, &res) != nil {
		t.Fatalf("runs query = %d %s", code, b)
	}
	var keys []string
	for _, r := range res.Rows {
		keys = append(keys, r.Cells[0].V.(string))
	}
	if res.Matched != 3 || !slices.Equal(keys, []string{"I1", "I2", "I0"}) {
		t.Errorf("runs = %d %v; want I1 I2 I0 (the focus ignored)", res.Matched, keys)
	}
	code, b = f.do(t, http.MethodPost, "/api/query", strings.Replace(q, `"source"`, `"format":"sql","source"`, 1), "")
	if code != 200 || !strings.Contains(string(b), "FROM loghorn.runs") || strings.Contains(string(b), "-- focus") {
		t.Errorf("runs as SQL = %d %s", code, b)
	}

	var sch struct {
		Schema struct {
			Source string
			Fields []struct {
				Path, Type, Visualizer string
				Width                  int
			}
		}
		ReadOnly bool
	}
	f.getJSON(t, "/api/schema?source=runs&app=shop-api", &sch)
	if !sch.ReadOnly || sch.Schema.Source != "runs" || len(sch.Schema.Fields) != len(duckstore.RunsFields) {
		t.Fatalf("runs schema = %+v", sch)
	}
	for i, fl := range duckstore.RunsFields {
		if g := sch.Schema.Fields[i]; g.Path != fl.Path || g.Type != string(fl.Type) || g.Visualizer != schema.DefaultVisualizer(fl.Path, fl.Type) || g.Width != fl.Width {
			t.Errorf("field %d = %+v; want %+v with its default visualizer", i, g, fl)
		}
	}
	for _, fl := range duckstore.RunsFields {
		want := 0
		if fl.Path == "commit" || fl.Path == "key" {
			want = duckstore.ShortColumnWidth
		}
		if fl.Width != want {
			t.Errorf("%s width = %d; want %d", fl.Path, fl.Width, want)
		}
	}
	f.getJSON(t, "/api/schema?source=otel&app=shop-api", &sch)
	if sch.ReadOnly {
		t.Error("spans schema is read-only")
	}

	for _, c := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/schema?source=runs&app=shop-api", `{"fields":[{"path":"key","label":"Key"}]}`},
		{http.MethodGet, "/api/record?source=runs&seq=1", ""},
		{http.MethodGet, "/api/context?source=runs&seq=1", ""},
		{http.MethodGet, "/api/aggregate?source=runs&name=GET%20%2Fa&app=shop-api", ""},
		{http.MethodGet, "/api/apps?source=runs", ""},
		{http.MethodPost, "/api/query", `{"source":"runs","app":"shop-api","view":"heatmap"}`},
	} {
		code, b := f.do(t, c.method, c.path, c.body, "")
		if code != 400 {
			t.Errorf("%s %s = %d %s; want 400", c.method, c.path, code, b)
			continue
		}
		wantError(t, code, 400, b)
	}
	f.noServices(t)

	// A runs favorite saves, lists under runs only, and counts every run.
	fav := `{"name":"Main runs","scope":"app","query":{"source":"runs","filters":[{"field":"branch","op":"=","values":["main"]}]}}`
	if code, b := f.do(t, http.MethodPost, "/api/favorites?app=shop-api", fav, ""); code != 200 {
		t.Fatalf("save runs favorite = %d %s", code, b)
	}
	var got struct{ Favorites []listedResp }
	f.getJSON(t, "/api/favorites?app=shop-api&source=runs&from=all&focus=%7B%22run%22%3A%22this%22%7D", &got)
	if len(got.Favorites) != 1 || got.Favorites[0].Count == nil || *got.Favorites[0].Count != 2 || got.Favorites[0].Query.Source != "runs" {
		t.Errorf("runs favorites = %+v", got.Favorites)
	}
	f.getJSON(t, "/api/favorites?app=shop-api&source=otel&from=all", &got)
	for _, l := range got.Favorites {
		if l.Query.Source == "runs" {
			t.Errorf("spans list holds runs favorite %+v", l)
		}
	}
}
