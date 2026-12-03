package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/adapter"
	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/record"
)

func ctxLog(t *testing.T, svc, extra string) record.Record {
	t.Helper()
	line := fmt.Sprintf(`{"timestamp":"2026-11-23T10:00:00Z","severity":"INFO","message":"m","labels":{"schema":"app"},"service":{"name":%q}%s}`, svc, extra)
	r, ok := record.Normalize(adapter.New(config.Input{}).ParseLine([]byte(line)), config.Input{})
	if !ok {
		t.Fatalf("not a record: %s", line)
	}
	return r
}

func TestContext(t *testing.T) {
	s := New(ModeHistorical, time.Time{})
	defer s.Close()
	for i := 0; i < 30; i++ {
		s.Add(ctxLog(t, "api", `,"loghorn.run.id":"r1","n":`+fmt.Sprint(i)), time.Time{})
		s.Add(ctxLog(t, "api", `,"loghorn.run.id":"r2"`), time.Time{})
	}
	for i := 0; i < 5; i++ {
		s.Add(svcRec("api", "http.server", t0), time.Time{})
	}
	for i := 0; i < 4; i++ {
		s.Add(ctxLog(t, "solo", ""), time.Time{})
	}
	s.Flush()

	// Seqs run 1..: the 15th r1 record is seq 29 (r1 are the odd ones).
	c, found, isSpan, err := s.Context(29, 10, 10)
	if err != nil || !found || isSpan || c.Scope != "run" || len(c.Before) != 10 || len(c.After) != 10 || !c.MoreBefore || !c.MoreAfter {
		t.Fatalf("middle: %+v %v %v %v", c, found, isSpan, err)
	}
	if c.Before[0].Seq != 9 || c.Before[9].Seq != 27 || c.After[0].Seq != 31 || c.After[9].Seq != 49 {
		t.Fatalf("neighbours: before %d..%d after %d..%d", c.Before[0].Seq, c.Before[9].Seq, c.After[0].Seq, c.After[9].Seq)
	}
	c, _, _, _ = s.Context(3, 10, 10)
	if len(c.Before) != 1 || c.MoreBefore {
		t.Fatalf("second: %+v", c)
	}
	c, _, _, _ = s.Context(59, 10, 10)
	if len(c.After) != 0 || c.MoreAfter {
		t.Fatalf("last: %+v", c)
	}

	// No run id: the service's own log records, never spans.
	c, found, _, err = s.Context(67, 10, 10)
	if err != nil || !found || c.Scope != "service" || len(c.Before) != 1 || len(c.After) != 2 || c.MoreBefore || c.MoreAfter {
		t.Fatalf("service: %+v %v %v", c, found, err)
	}

	if _, found, _, _ := s.Context(9999, 1, 1); found {
		t.Fatal("unknown seq found")
	}
	if _, found, isSpan, _ := s.Context(62, 1, 1); !found || !isSpan {
		t.Fatalf("span: found=%v isSpan=%v", found, isSpan)
	}
}
