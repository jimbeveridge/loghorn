package duckstore

import (
	"fmt"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/record"
)

// TestTsMicrosMatchesDuckDB: tsMicros rounds as DuckDB's cast of _time to
// TIMESTAMPTZ does, half away from zero, before 1970 too and at _time's
// extremes.
func TestTsMicrosMatchesDuckDB(t *testing.T) {
	e := rawEngine(t)
	want := map[int64]int64{
		0: 0, 1: 0, -1: 0, 499: 0, 500: 1, 1499: 1, 1500: 2, 1999: 2,
		-499: 0, -500: -1, -1500: -2, -86400000000500: -86400000001,
	}
	ns := []int64{minTime.UnixNano(), maxTime.UnixNano()}
	for n := range want {
		ns = append(ns, n)
	}
	for _, n := range ns {
		var us int64
		if err := e.wc.QueryRowContext(bg, "SELECT epoch_us(CAST(timezone('UTC', make_timestamp_ns(CAST(? AS BIGINT))) AS TIMESTAMPTZ))", n).Scan(&us); err != nil {
			t.Fatalf("%d: %v", n, err)
		}
		if got := tsMicros(n); got != us {
			t.Errorf("tsMicros(%d) = %d, DuckDB %d", n, got, us)
		}
		if w, ok := want[n]; ok && us != w {
			t.Errorf("DuckDB casts %d ns to %d µs, want %d", n, us, w)
		}
	}
}

// tsMismatches counts the rows of all_records whose _ts is not tsExpr.
func tsMismatches(t *testing.T, e *Engine) (bad, ts, tm int) {
	t.Helper()
	if err := e.DB().QueryRow("SELECT count(*) FILTER (WHERE _ts IS DISTINCT FROM "+tsExpr+"), count(_ts), count(_time) FROM all_records").Scan(&bad, &ts, &tm); err != nil {
		t.Fatal(err)
	}
	return bad, ts, tm
}

// tsRecs are logs and spans of day with times that round (sub-µs halves,
// before 1970 too) and two untimed logs, the last two records.
func tsRecs(t *testing.T, day int) []record.Record {
	t.Helper()
	at := time.Date(2025, 11, 21, 10, 0, 0, 123456500, time.UTC)
	pre := time.Date(1969, 12, 31, 23, 59, 59, 999999500, time.UTC)
	seq := day << 32
	var out []record.Record
	for i, tm := range []time.Time{at, pre, at.Add(1001)} {
		out = append(out, wideRec(t, seq+i+1, tm, 10))
		s := spanRec(t, fmt.Sprintf(`{"trace_id":"0af7651916cd43dd8448eb211c80319c","span_id":"b00000000000000%d","name":"GET /x","kind":"server","start":%q,"duration_ms":5,"service.name":"shop-api"}`, i+1, tm.Format(time.RFC3339Nano)))
		s.Seq, s.AppKey = seq+i+10, "shop"
		out = append(out, s)
	}
	return append(out, wideRec(t, seq+20, time.Time{}, 10), wideRec(t, seq+21, time.Time{}, 10))
}

// TestTsMatchesTime: every way _time is written (a new row, a fill, an
// archive, a merge) writes _ts as the model's cast of _time.
func TestTsMatchesTime(t *testing.T) {
	fillAt := time.Date(2025, 11, 22, 1, 2, 3, 456789500, time.UTC)
	t.Run("files", func(t *testing.T) {
		e := openMerge(t, t.TempDir())
		defer e.Close()
		days := []int{mergeWeek, mergeWeek + 1, mergeWeek + 2, archDay}
		var fill []record.Record
		for _, d := range days {
			recs := tsRecs(t, d)
			addSync(t, e, recs...)
			if d != mergeWeek+1 { // that day's untimed rows stay untimed
				fill = append(fill, recs[len(recs)-2:]...)
			}
		}
		e.SetTime(fill, fillAt)
		if !e.Sync(time.Minute) {
			t.Fatal("sync timed out")
		}
		exportDays(t, e, mergeWeek, mergeWeek+1, mergeWeek+2)
		mergeNow(t, e)
		if len(e.arch.files) != 1 {
			t.Fatalf("archives %v, want one merged file", fileNames(e))
		}
		var hot, archived, filled, untimed int
		if err := e.DB().QueryRow("SELECT count(*) FILTER (WHERE _id >> 32 = ?), count(*) FILTER (WHERE _id >> 32 < ?), count(*) FILTER (WHERE _time = make_timestamp_ns(CAST(? AS BIGINT)) AND _ts IS NOT NULL), count(*) FILTER (WHERE _ts IS NULL) FROM all_records", archDay, archDay, fillAt.UnixNano()).Scan(&hot, &archived, &filled, &untimed); err != nil {
			t.Fatal(err)
		}
		if hot != 8 || archived != 24 || filled != 6 || untimed != 2 {
			t.Errorf("hot %d archived %d filled %d untimed %d, want 8 24 6 2", hot, archived, filled, untimed)
		}
		if bad, ts, tm := tsMismatches(t, e); bad != 0 || ts != tm || ts != 30 {
			t.Errorf("%d rows with _ts not the cast of _time; count(_ts) %d, count(_time) %d (want 30)", bad, ts, tm)
		}
	})
	t.Run("memory", func(t *testing.T) {
		e, err := OpenMemory(config.Input{}, func(string) {})
		if err != nil {
			t.Fatal(err)
		}
		defer e.Close()
		recs := tsRecs(t, archDay)
		addSync(t, e, recs...)
		e.SetTime(recs[len(recs)-1:], fillAt)
		if !e.Sync(time.Minute) {
			t.Fatal("sync timed out")
		}
		if bad, ts, tm := tsMismatches(t, e); bad != 0 || ts != tm || ts != 7 {
			t.Errorf("%d rows with _ts not the cast of _time; count(_ts) %d, count(_time) %d (want 7)", bad, ts, tm)
		}
	})
}
