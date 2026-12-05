package duckstore

import (
	"context"
	"testing"

	"github.com/jimbeveridge/loghorn/internal/record"
)

func seqs(rs []record.Record) []int {
	out := make([]int, len(rs))
	for i, r := range rs {
		out[i] = r.Seq
	}
	return out
}

// contextRig holds 30 records of run r1 interleaved with 30 of run r2 (same
// service) and 5 spans; r1 are the odd seqs 1, 3, ... of the first 60 and
// the spans come last.
func contextRig(t *testing.T, extra string) (*rig, []record.Record) {
	g := newRig(t)
	var r1 []record.Record
	for i := 0; i < 30; i++ {
		a := g.add(logRec(t, "api", "app", `,"loghorn.run.id":"r1"`+extra))
		g.add(logRec(t, "api", "app", `,"loghorn.run.id":"r2"`))
		r1 = append(r1, a...)
	}
	for i := 0; i < 5; i++ {
		g.add(record.Record{Source: record.SourceOtel, AppKey: "api", Fields: map[string]any{"span.kind": "http.server"}})
	}
	return g, r1
}

func TestContextRun(t *testing.T) {
	g, r1 := contextRig(t, "")
	ctx := context.Background()

	b, a, mb, ma, err := g.e.Context(ctx, r1[14].Seq, "r1", "api", 10, 10)
	if err != nil || !mb || !ma || len(b) != 10 || len(a) != 10 {
		t.Fatalf("middle: %v %v %v %d %d", err, mb, ma, len(b), len(a))
	}
	for i, r := range b {
		if r.Seq != r1[4+i].Seq {
			t.Fatalf("before[%d] = %d, want %d", i, r.Seq, r1[4+i].Seq)
		}
	}
	for i, r := range a {
		if r.Seq != r1[15+i].Seq {
			t.Fatalf("after[%d] = %d, want %d", i, r.Seq, r1[15+i].Seq)
		}
	}

	b, _, mb, _, err = g.e.Context(ctx, r1[1].Seq, "r1", "api", 10, 10)
	if err != nil || len(b) != 1 || mb || b[0].Seq != r1[0].Seq {
		t.Fatalf("second: %v %v %v", err, seqs(b), mb)
	}
	_, a, _, ma, err = g.e.Context(ctx, r1[29].Seq, "r1", "api", 10, 10)
	if err != nil || len(a) != 0 || ma {
		t.Fatalf("last: %v %v %v", err, seqs(a), ma)
	}
	// Exactly n neighbours left is not "more".
	_, a, _, ma, _ = g.e.Context(ctx, r1[19].Seq, "r1", "api", 0, 10)
	if len(a) != 10 || ma {
		t.Fatalf("exact end: %v %v", seqs(a), ma)
	}
	b, a, mb, ma, _ = g.e.Context(ctx, r1[5].Seq, "r1", "api", 0, 0)
	if len(b)+len(a) != 0 || !mb || !ma {
		t.Fatalf("zero counts: %v %v %v %v", seqs(b), seqs(a), mb, ma)
	}
}

func TestContextServiceNoRun(t *testing.T) {
	g := newRig(t)
	var api []record.Record
	for i := 0; i < 6; i++ {
		api = append(api, g.add(logRec(t, "api", "app", ""))...)
		g.add(logRec(t, "web", "app", ""))
		g.add(record.Record{Source: record.SourceOtel, AppKey: "api", Fields: map[string]any{"span.kind": "http.server"}})
	}
	b, a, mb, ma, err := g.e.Context(context.Background(), api[2].Seq, "", "api", 10, 1)
	if err != nil || mb || !ma {
		t.Fatalf("%v %v %v", err, mb, ma)
	}
	if got := seqs(b); len(got) != 2 || got[0] != api[0].Seq || got[1] != api[1].Seq {
		t.Fatalf("before = %v", got)
	}
	if got := seqs(a); len(got) != 1 || got[0] != api[3].Seq {
		t.Fatalf("after = %v", got)
	}
}

func TestContextBindsValues(t *testing.T) {
	g, r1 := contextRig(t, "")
	_, a, _, _, err := g.e.Context(context.Background(), r1[0].Seq, `r1' OR '1'='1`, `x' OR '1'='1`, 5, 5)
	if err != nil || len(a) != 0 {
		t.Fatalf("injected run id matched: %v %v", err, seqs(a))
	}
}
