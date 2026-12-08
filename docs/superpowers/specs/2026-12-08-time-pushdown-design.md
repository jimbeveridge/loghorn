# Time filters that prune — design

Date: 2026-12-08. Status: draft for review.

## Problem

Records live in the hot `records` tables (`_time TIMESTAMP_NS`,
`internal/duckstore/tables.go`) and in Parquet archives written by
`exportParquet` in `(_time, _id)` order, read by `archiveSelects` and unioned
into `all_records`. The SQL model views (`modelSelect`,
`internal/duckstore/model.go`) show the record time as
`CAST(timezone('UTC', _time) AS TIMESTAMPTZ) AS "time"`. DuckDB cannot use
row-group statistics for a predicate on that expression, so every
`query -sql` (and `/api/sql`) filter on `"time"` reads every row group of
every archive. The fix must keep `_time`'s nanoseconds and the page's queries
as fast as they are.

## Measurements

DuckDB CLI 2.0.0 (loghorn links 2.0.1), copies of the archives in the
scratchpad; the largest is 286 MB, 1.89 M rows, 329 row groups.

| query | time |
|---|---|
| bare `_time` range, Parquet | 0.014 s |
| `CAST(timezone('UTC',_time) AS TIMESTAMPTZ)` range, Parquet | 0.106 s (1.3 s CPU) |
| `CAST(_time AS TIMESTAMPTZ)` / `CAST(_time AS TIMESTAMP)` | unpruned, as above |
| live serve: `count(DISTINCT name) FROM spans` | 1884 ms |
| same, 1-hour `"time"` range | 1849 ms |
| same, `seq` (= `_id`) range | 292 ms |
| copy with an added `_ts TIMESTAMPTZ`, view `_ts AS "time"`, 20 s range | 0.010 s vs 0.028 s (0.29 s CPU) |
| same, `"time" >= now() - INTERVAL 1 HOUR` | 0.009 s vs 0.023 s |
| the page's shape (`_time >= make_timestamp_ns(CAST(? AS BIGINT))`), prepared and executed | 0.010 s, same as the literal |

Plans (`EXPLAIN (FORMAT json)`):

- Through a UNION ALL of a DuckDB table and `read_parquet` (the archive side
  under `_id NOT IN (…)`) and the model's nested SELECTs, `"time" >= X` over
  `_ts AS "time"` lands in **both** scans as `_ts >= '…'::TIMESTAMP WITH TIME
  ZONE`. Over the cast it stays in a FILTER node above the union, or (on a
  single scan) appears under the scan's `Filters:` as the whole cast
  expression, which prunes nothing. A test must check the column is bare.
- The page's own predicates (`_time >= make_timestamp_ns(…)`, `BETWEEN`,
  `_time IS NULL OR _time <= …`) already land in both scans as bare `_time`
  comparisons; `now() - INTERVAL …` folds to a constant.
- A µs `TIMESTAMP` column read as `CAST(_time AS TIMESTAMPTZ)` gets only an
  "optional" filter widened by the session time zone; not usable.
- Adding `_ts` costs 1.36 MB of 218 MB (0.6%) in the rewritten archive
  (sorted, so it compresses like `_time`: 1.61 MB). Rewriting that archive
  with one `COPY` at zstd 9 took 8 s.
- `TIMESTAMP_NS` and `TIMESTAMPTZ` don't compare without a cast (binder
  error), so the views can't show raw `_time`.
- DuckDB converts ns to µs by **rounding half away from zero** (1999 ns →
  2 µs, −1500 → −2, −500 → −1); Go's `Truncate` and `Round` differ from it.
- `EXPLAIN` is not a preparable statement, so a plan test must inline its
  arguments as literals.

## Goals

1. A filter on the model's `"time"` (logs, spans, every favorite view over
   them) prunes the hot tables and the archives.
2. EXPLAIN-based tests fail when a time filter, through the model views or in
   any query the page issues, is not a bare-column comparison in each records
   scan (DuckDB table and `read_parquet`).
3. Every page query that filters by time is listed and covered.

## Non-goals

- Changing `_time` or its nanoseconds; changing the page's queries (they
  already push down).
- Pruning on fields read from `attributes` (logs' `timestamp`, a filter on a
  timestamp-typed field): they are per-row JSON.
- Pruning `loghorn.instances` / `loghorn.runs` (small tables).
- Top-N (`ORDER BY _time LIMIT n`) pruning; DuckDB's own dynamic filters
  decide that.

## Options considered

**A. Retype `_time` as `TIMESTAMPTZ`; the views show it bare.** One column,
no extra bytes. But: ns→µs loss in `Rebuild`'s `r.Time` (OTLP spans carry
ns, so rebuilt records stop round-tripping and same-µs spans order by `_id`
instead of time); every `make_timestamp_ns`/`epoch_ns`/`TIMESTAMP_NS` site in
`sqlrun.go`, `focus_sql.go`, `export.go`, `writer.go` (`applyFill`,
`TimeFits`), `instances_rebuild.go`, `runs.go` changes, and
`CAST(_time AS DATE)` (the per-day groups) would follow the session time
zone, which is the machine's. A full rewrite of every file through
`renormalize`-style steps. Large, risky, gains nothing for the page.

**B. Add a stored `_ts TIMESTAMPTZ` beside `_time`, always equal to
`CAST(timezone('UTC', _time) AS TIMESTAMPTZ)`; the views show `_ts AS
"time"`.** `_time` and every internal query are untouched. 0.6% more bytes.
Needs SchemaVersion 3 and a migration of every file, but a column-only one
(no re-normalizing). Risk: a writer that sets `_time` and forgets `_ts`.

**C. B for new data only.** Old archives read with a synthesized `_ts`
(unpruned) until retention or a merge replaces them. Avoids rewriting
archives, but needs per-file layouts in `archiveSelects` (one
`read_parquet` per layout instead of one per group), and the DuckDB file
needs the column anyway (the Appender writes every column, so an older
binary can't write a file with it): the version bump stays. Pruning would
be partial for up to the retention period, and the plan tests would have to
know which files are old.

**D. Rewrite filters instead of storing.** The page needs nothing; for
`query -sql` it would mean rewriting arbitrary user SQL (and favorite
views) to move predicates from `"time"` onto `_time`. Not feasible in
general.

**E. Store `_time` as µs `TIMESTAMP`, show `CAST(_time AS TIMESTAMPTZ)`.**
Only an "optional", zone-widened filter; loses ns like A. Rejected.

## Recommended design: B

- `columns` (`tables.go`) gains `{"_ts", "TIMESTAMPTZ"}` **last**, so the
  DuckDB file migrates with `ALTER TABLE … ADD COLUMN` and `columnList`,
  `archiveSelect` and `tableDDL` carry it with no other change.
- Writers: `row()` (`writer.go`) writes `tsMicros(r.Time)` (NULL when `_time`
  is); `applyFill` sets `_ts` with `_time` in the same `UPDATE`, as
  `timezone('UTC', make_timestamp_ns(…))`. `tsMicros` is a Go function that
  rounds Unix ns to µs half away from zero, as DuckDB does (measured above);
  a test checks it against DuckDB on edge values, before 1970 included.
  Merges, archiving and expiry copy rows whole, so they need nothing.
- `relation` passes `_ts` through (as it passes the identity columns) and
  `modelSelect` shows `_ts AS "time"`. The column's type is unchanged
  (`TIMESTAMPTZ`), so `loghorn.tables`, favorites and help text stay valid.
- The page keeps filtering on `_time` (ns, already pruned). `ToSQL`/
  `ModelCond` keep writing `"time"` predicates; they now prune.
- Spans' `start` stays JSON-derived (see Open questions).

## Migration

SchemaVersion 2 → 3, through `duckstore.Migrate` (so `loghorn.migrating`,
progress, resume after a failure, and `store.SchemaFailure` all apply).

- `step` gains a column-only form: `rows func(oldRows string) string`, the
  new layout as a SELECT over the old (`SELECT <v2 columns>,
  CAST(timezone('UTC', _time) AS TIMESTAMPTZ) AS _ts FROM (oldRows)`).
  A chain may mix both forms.
- Archives: `migrateArchive` with a column-only step skips the `mig_out`
  table and calls `exportParquet(rows(old), tmp, kvMetadata(3, commit,
  producer))` directly, so memory stays bounded by `exportParquet`'s ranges
  and row groups (sizes from `memoryLimit`); then `validateRows`, sync,
  rename in place, as today. Names and commit/producer metadata are kept, so
  the commit journal, superseded marking and merges see the same files.
  Nothing is written outside `Migrate`.
- `validateRows` also checks `_ts` equals the expression for every row.
- DuckDB file: in one transaction, `ALTER TABLE records ADD COLUMN _ts
  TIMESTAMPTZ`, `UPDATE records SET _ts = CAST(timezone('UTC', _time) AS
  TIMESTAMPTZ)`, stamp version 3. The hot table holds about a day, so this is
  quick.
- Cost on the current data (~445 MB of archives): roughly 15–30 s with serve
  unreachable (the 286 MB file alone was 8 s as one COPY). Old binaries
  refuse v3 files (`NewerSchemaError`), as for v2.

## Web UI query audit

All of these filter the bare stored `_time` with
`make_timestamp_ns(CAST(? AS BIGINT))` (or a literal) inside `m` or the
relation's innermost WHERE, so they push down today; the change is "none"
but each gets a plan test.

| query site | time predicate | pushes down? | change |
|---|---|---|---|
| `RunSQL` range, from+to (`sqlRun.rangeConds`) | `_time >= ? AND _time <= ?` in `m` | yes (both scans) | none; test |
| `rangeConds`, to only | `_time IS NULL OR _time <= ?` | yes (seen as `_time <= …`) | none; test with an untimed row |
| `rangeConds`, runs mode | `_time`/`_first` over `runsRelation` | n/a (computed from instances) | none |
| heatmap cell (`Query.Cell`, `sqlRun.where`) | `_time >= ? AND _time < ?` | yes | none; test |
| graph `inRange`, heatmap `ok`, ASOF joins (`graph`, `heatmap`) | `_time` bounds inside `m` | yes (through `m`) | none; test |
| `timeBounds` (min/max) | none of its own; `m`'s range | yes via `m` | none |
| `RunSQL`'s `SELECT count(*) FROM r` (StreamTotal) | none, by design | no | none; exempt in test, note cost |
| focus (`Resolved.Cond`, in `relation`'s WHERE) | `_time BETWEEN ? AND ?` AND (per-kind ORs, day bounds) | yes | none; test |
| `AggregateRecords` candidates (`store.go`) | `_time >= ?`, `_time IS NULL OR _time <= ?` | yes | none; test |
| `AggregateRecords` outer `trace_id IN (…)` | none | no: scans every archive | out of scope; open question |
| trace, span, record, context (`Records` by `trace_id`/`span_id`/`_id`) | none | n/a | none |
| `/api/sql`, `query -sql`, favorite views (model `"time"`) | `CAST(timezone('UTC',_time) …)` | **no** | `_ts AS "time"` |
| `ToSQL` / `ModelCond` (copy as SQL, hints) | `"time" >= …`, `now() - INTERVAL`, cell bounds | **no** | prunes via `_ts` |
| filter on a timestamp field (`filterOne`, `TTimestamp`) | JSON value `vi` | no | none (non-goal) |

## Tests

A shared helper, `duckstoretest.PlanTimeFilters(t, db, query, args, col)`
(`internal/duckstore/duckstoretest`): inlines `args` as literals (EXPLAIN
can't be prepared), runs `EXPLAIN (FORMAT json)`, walks the plan, and for
every `SEQ_SCAN` of a `records` table and every `READ_PARQUET` requires a
`Filters` entry with `col` as a bare operand: matching
`(^|\()\s*col\s*(>=|>|<=|<|=)\s` and not inside `CAST(`/`timezone(`. It fails
if a scan is missing, has no such filter, or the predicate sits only in a
FILTER node. The data must have a hot DuckDB file part, a memory part, at
least two archives (one overlapping a hot day, so the `_id NOT IN` branch
is planned), and an untimed row.

1. `internal/duckstore/pushdown_test.go`
   - `TestModelTimePushdown`: through `WithModel` + `ReadOnly`, on `spans`
     and `logs`: `"time" >= X`, `"time" < Y`, `BETWEEN`, `"time" >= now() -
     INTERVAL 1 HOUR`, and through a favorite view; column `_ts`.
   - `TestModelTimePushdownDetectsCast`: the helper must fail on the old
     `CAST(timezone('UTC', _time) …)` view (a hand-made view in the test),
     so the check can't pass vacuously.
   - `TestTsMatchesTime`: after writes, `applyFill`, archive and merge,
     `_ts IS NOT DISTINCT FROM CAST(timezone('UTC', _time) AS TIMESTAMPTZ)`
     on every row of `all_records`; `tsMicros` vs DuckDB on ±499/500/1500 ns
     and pre-1970 values.
2. `internal/duckstore/migrate_v3_test.go`: v2 files (DuckDB and archives,
   built with the v2 `columns`) migrate to v3 with equal rows, `_ts` filled,
   names and commit metadata kept; a failure mid-way resumes
   (`failAfterFiles`); memory: one wide archive migrates under a small
   `memoryLimit`.
3. `internal/store/pushdown_test.go`, `TestPageQueriesPushTimeDown`: a
   recording `query.Backend` wraps the real engine, captures every statement
   and its args `RunSQL` issues, and checks each with the helper (column
   `_time`), except the StreamTotal count. Cases: samples with from+to, to
   only, focus (`rf`) with and without a range, search; table; graph;
   heatmap; heatmap with `Cell`; plus `AggregateRecords`' candidate
   subqueries. A new page query that selects records by time must add a
   case here (CLAUDE.md note).
4. `internal/query/tosql_duckdb_test.go`: one `ToSQL` output with a range
   and one with a focus, EXPLAINed against the model, column `_ts`.

## Risks

- A future writer of `_time` that forgets `_ts`: covered by
  `TestTsMatchesTime`; add a CLAUDE.md line next to the `exportParquet`
  notes.
- DuckDB changing its plan text or JSON keys: the helper is the one place
  to fix; the detect-the-cast test keeps it honest.
- Plan tests inline literals, but the page runs prepared statements. The CLI
  showed prepared execution pruning as well as literals; a DuckDB upgrade
  could change that unseen. A benchmark in `bench_test.go` (prepared vs
  literal on an archive) would catch it.
- `ModelCond` rounds bounds up to whole µs assuming truncation; `"time"` is
  rounded half away from zero. Off by under 1 µs at bound edges, as today.
- Migration time on large data folders; serve is unreachable meanwhile
  (`loghorn.migrating` tells clients).

## Decisions (2026-12-08)

1. Spans' `start` stays JSON-derived; `loghorn help sql` points users at
   `"time"` for range filters.
2. Bound `AggregateRecords`' outer `trace_id IN (…)` scan in this work
   (the range padded by the longest trace), with a plan test for it.
3. A one-time migration of every archive is fine (option B, not C).
4. Verify that duckdb-go runs `EXPLAIN` with no arguments unprepared before
   building the test helper on it; if not, the helper takes a raw
   connection path.
5. Parquet encoding for `_ts` stays the default. Measured on the 286 MB
   archive at zstd 9: `_ts` is 1.37 MB with dictionary encoding (V1),
   1.24 MB with `PARQUET_VERSION V2` (still dictionary; DuckDB picked delta
   only for `_id`, saving 0.3 MB); the whole file 212.0 vs 211.7 MB. DuckDB
   has no per-column encoding option, and a BIGINT column that would delta
   encode needs a cast in the view, which defeats pruning.
