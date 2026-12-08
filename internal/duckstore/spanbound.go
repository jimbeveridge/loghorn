package duckstore

import (
	"context"
	"database/sql"
	"math"
	"strings"
	"time"
)

// MaxSpanDuration is the longest duration_ms of any stored span, as a
// duration rounded up to the nanosecond; ok is false when it can't be told
// (a footer unread, a row group with values but no statistics). The caller
// holds ReadLock.
//
// Archives are read from their footers' statistics alone, every archive
// (superseded and expired included: a superset only widens the bound), and
// for every record (logs have no duration_ms, so they add nothing).
func (e *Engine) MaxSpanDuration(ctx context.Context) (d time.Duration, ok bool) {
	longest := 0.0
	if len(e.parts) > 0 {
		q := make([]string, len(e.parts))
		for i, p := range e.parts {
			q[i] = "SELECT max(duration_ms) AS d FROM " + p.ref() + " WHERE _source = 'otel'"
		}
		var v sql.NullFloat64
		if err := e.db.QueryRowContext(ctx, "SELECT max(d) FROM ("+strings.Join(q, " UNION ALL ")+")").Scan(&v); err != nil {
			return 0, false
		}
		if v.Valid {
			longest = v.Float64
		}
	}
	if len(e.arch.files) > 0 {
		paths := make([]string, len(e.arch.files))
		for i, f := range e.arch.files {
			paths[i] = lit(f.path)
		}
		// A row group with no statistics but only NULLs holds no durations;
		// any other group without them can't be told.
		var v sql.NullFloat64
		var unknown int
		err := e.db.QueryRowContext(ctx, "SELECT max(TRY_CAST(stats_max_value AS DOUBLE)),"+
			" count(*) FILTER (WHERE TRY_CAST(stats_max_value AS DOUBLE) IS NULL AND stats_null_count IS DISTINCT FROM num_values)"+
			" FROM parquet_metadata(["+strings.Join(paths, ", ")+"]) WHERE path_in_schema = 'duration_ms'").Scan(&v, &unknown)
		if err != nil || unknown > 0 {
			return 0, false
		}
		if v.Valid {
			longest = max(longest, v.Float64)
		}
	}
	ns := math.Ceil(longest * float64(time.Millisecond))
	if math.IsNaN(ns) || ns >= math.MaxInt64 {
		return 0, false
	}
	return time.Duration(max(ns, 0)), true
}
