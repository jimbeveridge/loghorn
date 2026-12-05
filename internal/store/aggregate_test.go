package store

import (
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/record"
	"github.com/jimbeveridge/loghorn/internal/trace"
)

// span is a span record of trace tid (hex digit, repeated) with id sid.
func span(t *testing.T, tid, sid, parent, name, service string, at time.Time) record.Record {
	t.Helper()
	line := fmt.Sprintf(`{"trace_id":"%032s","span_id":"%016s","parent_span_id":%q,"name":%q,"start":%q,"end":%q,"duration_ms":1,"kind":"server","service.name":%q}`,
		tid, sid, parent, name, at.Format(time.RFC3339Nano), at.Add(time.Millisecond).Format(time.RFC3339Nano), service)
	r, ok := record.NormalizeSpan([]byte(line))
	if !ok {
		t.Fatalf("bad span %s", line)
	}
	return r
}

// spanIDs is the sorted span ids of recs, without leading zeros.
func spanIDs(recs []record.Record) []string {
	var out []string
	for _, r := range recs {
		_, sid := record.TraceRef(r.Fields)
		for len(sid) > 1 && sid[0] == '0' {
			sid = sid[1:]
		}
		out = append(out, sid)
	}
	sort.Strings(out)
	return out
}

// TestAggregateRecordsScoped: only candidate roots in the service and range
// pick traces, and a picked trace comes whole (its spans in other services
// and at other times), with a parent span from another trace.
func TestAggregateRecordsScoped(t *testing.T) {
	s := New(ModeHistorical, time.Time{})
	from, to := t0, t0.Add(time.Hour)
	for _, r := range []record.Record{
		span(t, "1", "11", "", "GET /a", "a", t0.Add(10*time.Minute)),          // in scope
		span(t, "1", "12", "0000000000000011", "db", "b", t0.Add(2*time.Hour)), // its child: other service, out of range
		span(t, "2", "21", "", "GET /a", "b", t0.Add(10*time.Minute)),          // other service
		span(t, "3", "31", "", "GET /a", "a", t0.Add(-time.Minute)),            // before from
		span(t, "4", "41", "", "GET /a", "a", to),                              // on to: inclusive
		span(t, "5", "51", "0000000000000061", "GET /a", "a", from),            // on from, parent in trace 6
		span(t, "6", "61", "", "gw", "gw", t0.Add(-time.Hour)),
		span(t, "6", "62", "", "other", "gw", t0.Add(-time.Hour)),     // trace 6's other span: not needed
		span(t, "7", "71", "", "GET /b", "a", t0.Add(10*time.Minute)), // other name
	} {
		s.Add(r, time.Time{})
	}

	got, err := s.AggregateRecords("GET /a", "a", from, to, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"11", "12", "41", "51", "61"}; !reflect.DeepEqual(spanIDs(got), want) {
		t.Fatalf("scoped: spans %v, want %v", spanIDs(got), want)
	}
	op, ok := trace.Aggregate(got, trace.AggOptions{Name: "GET /a", App: "a", From: from, To: to})
	if !ok || op.Matched != 2 { // 1 and 4; 5 is nested under 61
		t.Fatalf("scoped aggregate: ok=%v matched=%d", ok, op.Matched)
	}

	for _, svc := range []string{"", "*"} {
		got, err = s.AggregateRecords("GET /a", svc, time.Time{}, time.Time{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"11", "12", "21", "31", "41", "51", "61"}; !reflect.DeepEqual(spanIDs(got), want) {
			t.Fatalf("unscoped %q: spans %v, want %v", svc, spanIDs(got), want)
		}
	}

	if got, err = s.AggregateRecords("GET /a", "a", time.Time{}, t0.Add(-time.Second), nil); err != nil || !reflect.DeepEqual(spanIDs(got), []string{"31"}) {
		t.Fatalf("to only: spans %v, err %v", spanIDs(got), err)
	}
}
