package query

import (
	"context"
	"database/sql"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/record"
	"github.com/jimbeveridge/loghorn/internal/schema"
)

// recordingBackend notes every statement sent through it.
type recordingBackend struct {
	Backend
	mu   sync.Mutex
	stmt []string
}

func (r *recordingBackend) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	r.mu.Lock()
	r.stmt = append(r.stmt, q)
	r.mu.Unlock()
	return r.Backend.QueryContext(ctx, q, args...)
}

func edgeSpans(dur func(i int) any) []record.Record {
	var recs []record.Record
	for i := 0; i < 6; i++ {
		recs = append(recs, hspan(i+1, t0.Add(-time.Duration(i)*7*time.Minute), dur(i), "name", "n"+string(rune(97+i))))
	}
	return recs
}

func TestEdgesMatchRunSQL(t *testing.T) {
	s := hsch(schema.TFloat)
	varied := edgeSpans(func(i int) any { return float64(1 + i*i*10) })
	zero := edgeSpans(func(int) any { return float64(0) })
	cases := []struct {
		name string
		recs []record.Record
		q    Query
	}{
		{"graph auto all", varied, Query{View: "graph", Bucket: "auto", Range: Range{From: "all"}}},
		{"graph 1h relative", varied, Query{View: "graph", Bucket: "1h", Range: Range{From: "24h"}}},
		{"heatmap all", varied, Query{View: "heatmap", Range: Range{From: "all"}}},
		{"heatmap zero durations", zero, Query{View: "heatmap", Range: Range{From: "all"}}},
		{"graph nothing", varied, Query{View: "graph", Bucket: "auto", Range: Range{From: "all"}, Search: "nomatchatall"}},
		{"heatmap nothing", varied, Query{View: "heatmap", Range: Range{From: "all"}, Search: "nomatchatall"}},
		{"table", varied, Query{View: "table", GroupBy: []string{"name"}, Range: Range{From: "all"}}},
		{"samples columns", varied, Query{Columns: []string{"name", "duration_ms"}, Range: Range{From: "all"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.q.Source = record.SourceOtel
			b := openKeptBackend(t, c.recs)
			defer b.Close()
			run, err := RunSQL(context.Background(), b, s, c.q, t0)
			if err != nil {
				t.Fatal(err)
			}
			edges, err := Edges(context.Background(), b, s, c.q, t0)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(run.Graph != nil, edges.Graph != nil) || !reflect.DeepEqual(run.Heatmap != nil, edges.Heatmap != nil) {
				t.Fatalf("view mismatch: run %+v edges %+v", run, edges)
			}
			if g := run.Graph; g != nil {
				e := edges.Graph
				if g.Bucket != e.Bucket || g.BucketSeconds != e.BucketSeconds || !reflect.DeepEqual(g.Starts, e.Starts) {
					t.Errorf("graph edges %+v, run %+v", e, g)
				}
			}
			if h := run.Heatmap; h != nil {
				e := edges.Heatmap
				if h.Bucket != e.Bucket || !reflect.DeepEqual(h.Starts, e.Starts) || !reflect.DeepEqual(h.Bands, e.Bands) {
					t.Errorf("heatmap edges %+v, run %+v", e, h)
				}
			}
			want, err := ToSQL(c.q, s, &run)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ToSQL(c.q, s, &edges)
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("SQL differs:\n--- edges\n%s\n--- run\n%s", got, want)
			}
		})
	}
}

func TestEdgesStatements(t *testing.T) {
	s := hsch(schema.TFloat)
	b := openKeptBackend(t, edgeSpans(func(i int) any { return float64(1 + i) }))
	defer b.Close()
	for _, c := range []struct {
		view string
		cols []string
		want int
	}{{"table", nil, 0}, {"", []string{"name"}, 0}, {"graph", nil, 1}, {"heatmap", nil, 1}} {
		rb := &recordingBackend{Backend: b}
		q := Query{Source: record.SourceOtel, View: c.view, Columns: c.cols, Range: Range{From: "all"}}
		if _, err := Edges(context.Background(), rb, s, q, t0); err != nil {
			t.Fatal(err)
		}
		if len(rb.stmt) != c.want {
			t.Errorf("%q: %d statements, want %d: %v", c.view, len(rb.stmt), c.want, rb.stmt)
		}
		for _, st := range rb.stmt {
			if strings.Contains(st, "GROUP BY") || strings.Contains(st, "count(*) FROM r") {
				t.Errorf("%q: statement reads the rows: %s", c.view, st)
			}
		}
	}
}
