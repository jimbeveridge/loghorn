package duckstore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/record"
)

// durSpan is a span record of duration ms (a JSON number, as written).
func durSpan(t *testing.T, n int, ms string) record.Record {
	t.Helper()
	return spanRec(t, fmt.Sprintf(`{"trace_id":"0af7651916cd43dd8448eb211c80319c","span_id":"a00000000000000%d","name":"chat","kind":"client","start":"2026-11-17T17:01:01.000Z","end":"2026-11-17T17:01:02.000Z","duration_ms":%s,"service.name":"svc"}`, n, ms))
}

func maxSpan(t *testing.T, e *Engine) (time.Duration, bool) {
	t.Helper()
	defer e.ReadLock()()
	return e.MaxSpanDuration(context.Background())
}

// TestMaxSpanDuration: the longest stored span, over the hot tables and the
// archives' footers; no spans is zero.
func TestMaxSpanDuration(t *testing.T) {
	g := newRig(t)
	if d, ok := maxSpan(t, g.e); d != 0 || !ok {
		t.Fatalf("no spans: %v %v, want 0 true", d, ok)
	}
	g.add(durSpan(t, 1, "5"), durSpan(t, 2, "1500.5"))
	if d, ok := maxSpan(t, g.e); d != 1500500*time.Microsecond || !ok {
		t.Fatalf("memory: %v %v, want 1.5005s true", d, ok)
	}

	dir := t.TempDir()
	e := openFiles(t, dir, nil)
	defer e.Close()
	addSync(t, e, withSeq(durSpan(t, 1, "2000"), (archDay-1)<<32+1), withSeq(durSpan(t, 2, "10"), archDay<<32+1))
	if err := e.Archive(archDay); err != nil {
		t.Fatal(err)
	}
	if n := hotCount(t, e); n != 1 {
		t.Fatalf("hot rows = %d, want 1", n)
	}
	if d, ok := maxSpan(t, e); d != 2*time.Second || !ok {
		t.Fatalf("files: %v %v, want 2s true", d, ok)
	}
}
