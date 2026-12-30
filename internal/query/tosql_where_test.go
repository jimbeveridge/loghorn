package query

import (
	"strings"
	"testing"

	"github.com/jimbeveridge/loghorn/internal/schema"
)

// whereSchema is a spans-like schema for WhereSQL.
var whereSchema = schema.Schema{Fields: []schema.Field{
	{Path: "code", Type: schema.TInt},
	{Path: "http.method", Type: schema.TString},
	{Path: "http.request.method", Type: schema.TString},
	{Path: "message", Type: schema.TString},
	{Path: "span.kind", Type: schema.TString},
}}

func TestWhereSQL(t *testing.T) {
	eq := func(f, v string) Filter { return Filter{Field: f, Op: "=", Values: []string{v}} }
	for _, c := range []struct {
		name string
		q    Query
		want string
	}{
		{"kind_server", Query{Source: "otel", Filters: []Filter{eq("span.kind", "server")}}, `"span.kind" = 'server'`},
		{"none", Query{}, "TRUE"},
		{"search and filters", Query{Search: "boom", Filters: []Filter{eq("span.kind", "client"), {Field: "code", Op: ">", Values: []string{"3"}}}},
			`raw ILIKE '%boom%' ESCAPE '\' AND "span.kind" = 'client' AND "code" > 3`},
		{"or", Query{Filters: []Filter{{Field: "http.request.method", Op: "not-empty", Or: []Filter{{Field: "http.method", Op: "not-empty"}}}}},
			`(("http.request.method" IS NOT NULL AND "http.request.method" <> '') OR ("http.method" IS NOT NULL AND "http.method" <> ''))`},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := WhereSQL(c.q, whereSchema)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
	t.Run("no app range or focus", func(t *testing.T) {
		branch := "devbox-7"
		q := Query{
			App:     "shop-api",
			Range:   Range{From: "2026-01-02 03:04:05", To: "now"},
			Focus:   &Focus{Constraints: map[Facet]*string{FacetBranch: &branch}},
			Filters: []Filter{eq("span.kind", "server")},
		}
		got, err := WhereSQL(q, whereSchema)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"shop-api", "app_key", "2026", "time", "devbox-7"} {
			if strings.Contains(got, bad) {
				t.Errorf("where_sql %q holds %q", got, bad)
			}
		}
	})
}

func TestWhereSQLInvalid(t *testing.T) {
	for _, f := range []Filter{
		{Field: "message", Op: ">", Values: []string{"a"}},
		{Field: "loghorn.run.id", Op: "=", Values: []string{"x"}},
	} {
		if got, err := WhereSQL(Query{Filters: []Filter{f}}, whereSchema); err == nil {
			t.Errorf("%+v: got %q, want an error", f, got)
		}
	}
}
