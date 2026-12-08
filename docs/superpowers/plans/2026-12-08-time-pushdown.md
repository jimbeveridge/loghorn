# Time filters that prune — Implementation Plan

> **For agentic workers:** execute with the `orchestrating-plans` skill: one
> fresh runner per task, in a git worktree cut from local `main`, each
> dispatching its own fresh reviewer. Steps use checkbox (`- [ ]`) syntax.

**Goal:** a filter on the model's `"time"` (logs, spans, favorite views) prunes
the hot tables and the Parquet archives, and plan tests prove that for the
model, `ToSQL` output and every page query that filters by time.

**Architecture:** a stored `_ts TIMESTAMPTZ` column beside `_time`, always
`CAST(timezone('UTC', _time) AS TIMESTAMPTZ)`; the model views show
`_ts AS "time"`. Schema version 3, reached through `duckstore.Migrate` with a
new column-only step form (archives rewritten through `exportParquet`, the
DuckDB file altered in place). A leaf test package checks `EXPLAIN (FORMAT
json)` plans for bare-column filters in every records scan.

**Tech Stack:** Go, DuckDB through `github.com/duckdb/duckdb-go/v2` (cgo),
Parquet archives.

**Spec:** `docs/superpowers/specs/2026-12-08-time-pushdown-design.md` (its
"Decisions (2026-12-08)" section overrides its Open questions). Read it before
your task.

## Verified before planning (decision 4)

A throwaway test in package `duckstore` (an `OpenFiles` engine with three
archives and a hot row of an archived day) showed, on duckdb-go as pinned in
`go.mod` (DuckDB 2.0.1):

- `QueryContext(ctx, "EXPLAIN (FORMAT json) SELECT …")` with **no** arguments
  works on `*sql.DB` and on `*sql.Conn` (inside `Engine.ReadOnly`). It returns
  one row with columns `explain_key` (`physical_plan`) and `explain_value`: a
  JSON array of nodes `{"name", "extra_info": {…}, "children": […]}`.
- It **also works with `?` arguments**: the plan shows the bound value as a
  literal (`Filters: (_time >= '2025-11-21 14:00:00'::TIMESTAMP_NS)`). So the
  helper passes arguments through as the page does; it does not inline
  literals (this replaces the spec's "inlines `args` as literals").
- Shapes seen: a pushed filter is `extra_info.Filters` on `SEQ_SCAN`
  (`Table: loghorn_db.main.records`) and `READ_PARQUET`. The old cast view
  leaves `FILTER` (`Expression: (CAST(timezone('UTC', _time) AS TIMESTAMP
  WITH TIME ZONE) >= …)`) above the `UNION`, scans without `Filters`. The
  archive overlap group is `HASH_JOIN` (`Join Type: MARK`, `Conditions: _id =
  #0`) whose first child is the archive `READ_PARQUET` and whose second child
  is a `UNION` of `SEQ_SCAN`s projecting only `_id` (the hot-ids lookup of
  `_id NOT IN (…)`): those never carry a time filter.
- **Statistics trap:** a bound that every row of a scan satisfies is dropped
  from that scan (no `Filters`), and a scan no row can satisfy becomes
  `EMPTY_RESULT`. An empty table (the file engine's memory part) is always
  `EMPTY_RESULT`. Plan-test bounds must fall strictly inside every scanned
  part's `_time` range.
- DuckDB's ns→µs cast rounds half away from zero: 499→0, 500→1, 1500→2,
  1999→2, −499→0, −500→−1, −1500→−2, −1→0, −86400000000500→−86400000001 (µs).
- `ALTER TABLE x.main.records ADD COLUMN _ts TIMESTAMPTZ` then `UPDATE … SET
  _ts = CAST(timezone('UTC', _time) AS TIMESTAMPTZ)` in one transaction on an
  attached file works (NULL `_time` gives NULL `_ts`).
- `parquet_metadata(path)` returns per row group `path_in_schema`,
  `stats_max_value` (VARCHAR), `stats_null_count`, `num_values`; a row group
  with only NULL `duration_ms` has NULL `stats_max_value`.

## Global Constraints

- loghorn needs cgo (DuckDB). Never `CGO_ENABLED=0`. Run tests with plain `go test`.
- Tests never reach a real serve or the real data folder: data folders are
  `t.TempDir()`; never start `serve`; a test that touches config sets `HOME`
  to a temp dir. Never pipe anything into `loghorn`.
- Any `duckdb` CLI process a test runs gets an environment without `AI_AGENT`.
- The engine's config is locked at the end of `harden()`: tests can't `SET`
  anything on `e.DB()`.
- Archives are written only through `exportParquet` and published only through
  `commit` — except inside `Migrate`, which rewrites a file in place under its
  own name. Nothing writes stored files outside these paths.
- Schema changes go through `duckstore.Migrate` (so `loghorn.migrating`,
  progress, resume after failure and `store.SchemaFailure` apply). A failed
  migration leaves each file at the old version or the new, never between.
- `_ts` is exactly `CAST(timezone('UTC', _time) AS TIMESTAMPTZ)` on every
  stored row, NULL when `_time` is NULL. `_time` and every internal query
  that uses it are unchanged; the page's queries are not changed.
- loghorn is public: no private app names in code, tests or commits (use
  `shop`, `shop-api`, `mail-worker` as the existing tests do).
- macOS: BSD `sed -i` needs a suffix; prefer the Edit tool or `perl -pi`.
- The user's serve rebuilds from `main` under air: every task must leave
  `main` able to open the user's data (so the column, the version bump and
  the migration land in one task).

## Review Focus

1. A version 1 folder migrating straight to version 3 (record step, then a
   trailing column step): every file ends with `_ts` filled. Test: Task 2
   extends `TestMigrateV2`.
2. Merged and superseded archives keep their names and metadata through the
   migration, and the store reads the same files after it. Test: Task 2
   `TestMigrateV3KeepsArchiveNames`.
3. Times at `TIMESTAMP_NS`'s extremes (`minTime`, `maxTime` in `writer.go`)
   and sub-µs halves before 1970: `_ts` equals DuckDB's cast, no overflow.
   Test: Task 2 `TestTsMicrosMatchesDuckDB`.
4. A memory-only engine (the memory fallback): `_ts` is written and a
   `"time"` filter prunes its table scan. Test: Task 3
   `TestModelTimePushdown`, memory case.
5. A trace whose spans start before the range (root earlier than `from`):
   the aggregate view still gets all of them after the outer scan is bounded.
   Test: Task 4 `TestAggregateRecordsKeepsSpansBeforeRange`.

---

### Task 1: Plan-check helper and pushdown fixture

**Review:** standard · **Model:** default

**Files:**
- Create: `internal/duckstore/plantest/plantest.go`, `internal/duckstore/plantest/plantest_test.go`
- Create: `internal/duckstore/duckstoretest/pushdown.go`, `internal/duckstore/duckstoretest/pushdown_test.go`

The helper lives in its own leaf package (imports only the standard library),
not in `duckstoretest` as the spec says: `duckstoretest` imports `duckstore`,
so `duckstore`'s own tests could not import it.

**Interfaces:**
- Produces (`package plantest`, import `github.com/jimbeveridge/loghorn/internal/duckstore/plantest`):
  ```go
  type Querier interface {
      QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
  }
  // Scans counts the records scans a plan check found and checked.
  type Scans struct{ Tables, Parquet int }
  // Check runs EXPLAIN (FORMAT json) query with args (passed through, not
  // inlined) and returns an error unless every records scan has a filter on
  // col as a bare operand and at least min scans of each kind were checked.
  func Check(db Querier, query string, args []any, col string, min Scans) (Scans, error)
  // TimeFilters is Check that fails t (Fatalf, with the plan) on error.
  func TimeFilters(t testing.TB, db Querier, query string, args []any, col string, min Scans) Scans
  ```
- Produces (`package duckstoretest`):
  ```go
  const PushdownToday = 20415 // 2025-11-23: arrival day of the fixture's hot rows
  var (
      PushdownEarly = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC) // in every part
      PushdownLate  = time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC) // in every part
      PushdownFrom  = time.Date(2025, 11, 20, 6, 0, 0, 0, time.UTC) // a range strictly inside
      PushdownTo    = time.Date(2025, 11, 23, 18, 0, 0, 0, time.UTC) // every part's times
  )
  // PushdownScans is what one read of all_records over OpenPushdown checks:
  // the DuckDB file's table and two archive groups (the memory part is empty,
  // so EMPTY_RESULT).
  var PushdownScans = plantest.Scans{Tables: 1, Parquet: 2}
  // PushdownRecords are the fixture's records, Seq set (day<<32 + n).
  func PushdownRecords() []record.Record
  // OpenPushdown writes the fixture into dir and returns an engine open on it.
  func OpenPushdown(t testing.TB, dir string) *duckstore.Engine
  ```

- [ ] **Step 1: Write failing unit tests for the plan walk** (`plantest_test.go`)

  Test an unexported `checkPlan(planJSON, col string) (Scans, []string)` on
  canned JSON shaped like the probe output above (keep each case minimal):
  - `TestCheckPlanPasses`: `UNION` of `SEQ_SCAN` (`Table: loghorn_db.main.records`,
    `Filters: "(_time >= '2025-11-21 14:00:00'::TIMESTAMP_NS)"`) and
    `READ_PARQUET` with the same filter, plus a MARK `HASH_JOIN` (`Conditions:
    "_id = #0"`) whose first child is a filtered `READ_PARQUET` and second a
    `UNION` of unfiltered `SEQ_SCAN`s projecting `_id` → `Scans{1, 2}`, no problems.
  - `TestCheckPlanCastFilterFails`: `FILTER` with the cast expression above an
    unfiltered `SEQ_SCAN` and `READ_PARQUET` → 2 problems naming each scan.
  - `TestCheckPlanCastInScanFails`: a scan whose `Filters` is
    `(CAST(timezone('UTC', _time) AS TIMESTAMP WITH TIME ZONE) >= …)` → a problem.
  - `TestCheckPlanFiltersAsList`: `Filters` as a JSON array of strings, and
    as one string with `\n`-separated lines, one of them `optional: (_time <= …)` → passes.
  - `TestCheckPlanOtherTables`: a `SEQ_SCAN` of `loghorn_db.main._instances`
    without filters is ignored.

- [ ] **Step 2: Run them, expect FAIL** — `go test ./internal/duckstore/plantest/ -count=1` (undefined: checkPlan).

- [ ] **Step 3: Implement `plantest.go`**

  Rules for `checkPlan`: decode `explain_value` (array of nodes). Walk every
  node. Skip the second child of any join whose `Join Type` is `MARK` and whose
  `Conditions` is `_id = #0` (the hot-ids side of `_id NOT IN (…)`). A records
  scan is a `SEQ_SCAN` whose `Table` is `records` or ends in `.records`, or any
  `READ_PARQUET`. Its `Filters` value may be a string (split on `\n`) or an
  array of strings; strip a leading `optional: `. It passes when one line
  matches `(^|\()\s*` + `regexp.QuoteMeta(col)` + `\s*(>=|>|<=|<|=)\s`. A failing
  scan's problem names its kind, its `Table` and its filters. `Check` runs
  `EXPLAIN (FORMAT json) ` + query on `db` with `args`, reads the
  `explain_value` column, calls `checkPlan`, and errors when there are
  problems or fewer scans than `min`; the error carries an indented dump of
  the plan (name and `extra_info` per node). The package doc states the
  statistics trap from "Verified before planning".

- [ ] **Step 4: Run, expect PASS** — `go test ./internal/duckstore/plantest/ -count=1`

- [ ] **Step 5: Write failing fixture tests** (`duckstoretest/pushdown_test.go`)
  - `TestPushdownFixture`: `OpenPushdown(t, t.TempDir())`; `all_records` holds
    `len(PushdownRecords())` rows, `count(DISTINCT _id)` the same, and one or
    more rows with NULL `_time`; `plantest.Check` on `SELECT _id FROM
    all_records WHERE _time >= make_timestamp_ns(CAST(? AS BIGINT)) AND _time
    <= make_timestamp_ns(CAST(? AS BIGINT))` with `PushdownFrom.UnixNano(),
    PushdownTo.UnixNano()`, column `_time`, returns exactly `PushdownScans`,
    run once on `e.DB()` and once on the `*sql.Conn` of `e.ReadOnly`.
  - `TestCheckDetectsCast`: on the same engine, `CREATE VIEW
    memory.main.cast_check AS SELECT _id, CAST(timezone('UTC', _time) AS
    TIMESTAMPTZ) AS "time" FROM memory.main.all_records`; `Check` on `SELECT
    _id FROM cast_check WHERE "time" >= ?` (arg `PushdownFrom`) with column
    `_time` returns a non-nil error.

- [ ] **Step 6: Implement `pushdown.go`**

  Records (all app `shop`, `record.Record{Seq, Time, Source, AppKey, Fields,
  Raw}`, `Raw` the record's JSON): for each arrival day `PushdownToday-3 …
  PushdownToday` write, with `Seq = day<<32 + n`: an `edge` log at
  `PushdownEarly` and one at `PushdownLate` (`service.instance.id` `I-edge`);
  `mid` logs and spans inside `[PushdownFrom, PushdownTo]`, at times with
  sub-µs parts (e.g. `.123456500`), carrying `service.name` `shop-api`,
  `service.instance.id` `I-mid`, `vcs.ref.head.name` `main`, `host.name`
  `laptop` (spans: `trace_id`, `span_id`, `name` `GET /x`, `duration_ms` as
  `json.Number` "5", `Source: record.SourceOtel`); one untimed log. Flow:
  `OpenFiles(config.Input{}, nil, FileOptions{Dir: dir, KeepDays: 3650,
  NoMerge: true})`, `Add` all, `Sync`, `Archive(PushdownToday)` (archives days
  −3, −2, −1), then `Add`+`Sync` a late `mid` log with arrival day
  `PushdownToday-2` (so that archive overlaps a hot day), `Close`, and reopen
  with the same options (the reopened engine plans the overlap group). Fail
  `t` on any error. `PushdownRecords` returns every record including the late one.

- [ ] **Step 7: Run, expect PASS**
  `go test ./internal/duckstore/plantest/ ./internal/duckstore/duckstoretest/ -count=1 && go vet ./internal/duckstore/... && gofmt -l internal/`
  (gofmt prints nothing).

- [ ] **Step 8: Commit** — `test: plan check for time filters, pushdown fixture`

---

### Task 2: `_ts` column and schema version 3

**Review:** full (schema, migration of every stored file) · **Model:** opus

**Files:**
- Modify: `internal/duckstore/tables.go` (`columns`), `writer.go` (`row`, `applyFill`, new `tsMicros`), `model.go` (`modelSelect`), `version.go` (`SchemaVersion = 3`), `archive.go` (`validateRows`), `migrate.go` (`step`, `steps`, `chain`, `migrateArchive`, `migrateFile`/`fillFile`)
- Create: `internal/duckstore/migrate_v3.go`, `internal/duckstore/ts_test.go`, `internal/duckstore/migrate_v3_test.go`
- Modify tests: `internal/duckstore/migrate_v2_test.go` (expected version → `SchemaVersion`, `_ts` check), `internal/store/open_test.go:404` (`"schema 2"` → built from `duckstore.SchemaVersion`); any other test that breaks on the new column
- Modify: `CLAUDE.md` (one bullet, below)

**Interfaces:**
- Consumes: nothing from Task 1 (it can land first or second).
- Produces:
  - `columns` ends with `{"_ts", "TIMESTAMPTZ"}`; `all_records` has `_ts`.
  - `func tsMicros(ns int64) int64` — Unix ns to Unix µs, half away from zero.
  - `const tsExpr = "CAST(timezone('UTC', _time) AS TIMESTAMPTZ)"` (writer.go or tables.go).
  - `func (e *Engine) checkTs(src string) error` — error unless no row of
    query `src` has `_ts IS DISTINCT FROM` `tsExpr`.
  - Model views: `_ts AS "time"`.
  - `step` gains the column form:
    ```go
    type step struct {
        from  int
        apply func(e *Engine, oldRows string, put func([]record.Record) error) error // record form
        rows  func(oldRows string) string // column form: the new layout as a SELECT over the old
        alter func(table string) []string // column form: statements taking the DuckDB file's records table to the new layout in place
    }
    var steps = []step{{from: 1, apply: renormalizeV1}, {from: 2, rows: addTsRows, alter: addTsAlter}}
    ```

- [ ] **Step 1: Write failing tests** (`ts_test.go`, package `duckstore`)
  - `TestTsMicrosMatchesDuckDB`: for ns in {0, 1, −1, 499, 500, 1499, 1500,
    1999, −499, −500, −1500, −86400000000500, `minTime.UnixNano()`,
    `maxTime.UnixNano()`}, `tsMicros(ns)` equals `rawEngine(t)`'s `SELECT
    epoch_us(CAST(timezone('UTC', make_timestamp_ns(CAST(? AS BIGINT))) AS
    TIMESTAMPTZ))`; also the literal expectations from "Verified before planning".
  - `TestTsMatchesTime`: an `OpenFiles` engine set up to merge (reuse
    `openMerge`/`exportDays`/`mergeNow` from `merge_test.go`); add logs and
    spans over several arrival days with times `…T10:00:00.123456500Z`,
    `1969-12-31T23:59:59.999999500Z`, and untimed records, then give some
    untimed ones a time with `SetTime` (→ `applyFill`), `Archive`, merge;
    `SELECT count(*) FROM all_records WHERE _ts IS DISTINCT FROM ` + `tsExpr`
    is 0, `count(_ts) = count(_time)`, and both hot and archived rows exist.
    Same check on an `OpenMemory` engine (memory part only).

- [ ] **Step 2: Write failing migration tests** (`migrate_v3_test.go`)

  Fixture `writeV2Folder(t, dir) []string`: `writeV1Folder` (it writes at the
  current version, despite its name; extend it or add a variant with one
  untimed record), then downgrade every file to version 2: each archive via
  `COPY (SELECT * EXCLUDE (_ts) FROM read_parquet(p)) TO p+".x" (FORMAT parquet`
  + `kvMetadata(2, kv...)` + `)` with `kv` from `archiveKV(p, kvCommitKey,
  kvProducerKey)`, then rename over `p`; the DuckDB file via `ATTACH`, `ALTER
  TABLE … DROP COLUMN _ts`, `stampFile(alias, 2)`, `DETACH`. Assert every
  file's columns equal a literal `v2ColumnNames` string (the version 2 names,
  written out, never derived from `columns`) and `versions` are all 2.
  - `TestMigrateV3`: `Migrate` → every file at `SchemaVersion`; per file the
    `(_id, hash(_raw), attributes)` rows equal those before; columns equal
    `columnList()` (quotes stripped, as `TestMigrateV2` compares); `_ts`
    equals `tsExpr` on every row, NULL for the untimed one; archive base
    names unchanged; `archiveKV` commit and producer equal those before;
    `_fields` rows unchanged; `noTmp`.
  - `TestMigrateV3ResumesAfterFailure`: `migrator{target: SchemaVersion,
    steps: steps, failAfterFiles: 1}.run(...)` returns a `*MigrationError`;
    the first file is at 3, the rest at 2 with their bytes unchanged
    (`snapshot`); then `Migrate` finishes and `TestMigrateV3`'s checks hold.
  - `TestMigrateV3KeepsArchiveNames`: a v3 folder with a merged file (merge
    helpers) and a superseded one (as `superseded_test.go` makes one),
    downgraded, migrated: the archive directory's file names are identical
    before and after, and `OpenFiles` then reads the same row count as before
    the downgrade.
  - `TestMigrateV3WideArchiveLowMemory`: `lowMemory(t, 256<<20)`, a day of
    90 000 `wideRec` rows (as `TestArchiveWideDayUnderLowMemory`), archived,
    downgraded, `Migrate` succeeds with all rows kept.
  - In `migrate_v2_test.go`: expected versions become `SchemaVersion`, and
    `TestMigrateV2` also checks `_ts` equals `tsExpr` on every row (v1 → v3
    through the record step then the column step).

- [ ] **Step 3: Run, expect FAIL** — `go test ./internal/duckstore/ -run 'TestTs|TestMigrateV' -count=1`

- [ ] **Step 4: Column, writers, model**
  - `columns`: append `{"_ts", "TIMESTAMPTZ"}` last (so `columnList`,
    `tableDDL`, `archiveSelect` carry it unchanged).
  - `row()`: when `TimeFits(r.Time)`, also `time.UnixMicro(tsMicros(r.Time.UnixNano())).UTC()`, else nil; appended last.
  - `applyFill`: `SET _time = make_timestamp_ns(CAST(? AS BIGINT)), _ts =
    CAST(timezone('UTC', make_timestamp_ns(CAST(? AS BIGINT))) AS
    TIMESTAMPTZ)` with `ns` twice — not `_ts = tsExpr`, which would read the
    row's old (NULL) `_time`.
  - `modelSelect`: `"_ts AS \"time\""` in place of the cast, and
    `relation(..., append(promotedIdentity(), "_ts"), lit)`. Grep comments
    for `timezone('UTC', _time)` (model.go, `internal/query/tosql.go`) and fix
    any that describe the view's `"time"` as a cast.
  - `validateRows`: after `compareRows`, `e.checkTs(archiveSelect([]string{file}))`.

- [ ] **Step 5: Migration**
  - `migrate_v3.go`: literal `v2ColumnList` (the version 2 column names,
    comma separated, written out); `addTsRows(old) = "SELECT " + v2ColumnList
    + ", " + tsExpr + " AS _ts FROM (" + old + ")"`; `addTsAlter(t) =
    ["ALTER TABLE "+t+" ADD COLUMN _ts TIMESTAMPTZ", "UPDATE "+t+" SET _ts =
    "+tsExpr]`.
  - `migrator`: a `columnOnly(from int) (bool, error)` (every step from
    `from` to `target-1` has `rows`; error when a version has no step).
    `chain` (record path) passes column steps before a record step on as a
    rewritten SELECT for that step to read, and skips column steps after the
    last record step: `put` writes `row()`, the current layout, which already
    holds their columns. Update `step`'s doc comment to describe both forms.
  - `migrateArchive`, column-only: no `mig_out` table; `src` = each step's
    `rows` applied in turn to `read_parquet(path)`; `exportParquet("SELECT "
    + columnList() + " FROM (" + src + ")", tmp, kvMetadata(m.target, kv...))`,
    then `failHere(i)`, `validateRows(old, tmp, false)`, `syncFile`, chmod
    0600, rename, sync dir — the order and cleanup the record path uses.
  - `migrateFile`/`fillFile`, column-only: inside the existing transaction,
    run each step's `alter(pt.ref())`, `failHere(i)`, `checkTs("SELECT * FROM
    "+pt.ref())`, `stampFile`. Tallies and `_instances` are left as they are
    (no row is rewritten). The record path additionally runs `checkTs` on
    `records_new` before the swap.
  - `SchemaVersion = 3`.

- [ ] **Step 6: Run, expect PASS** —
  `go test ./internal/duckstore/... ./internal/store/ -count=1` then the whole
  suite `go test ./... -count=1` (fix tests that assumed the old column set or
  version 2; never weaken what they check), `go vet ./...`, `gofmt -l .`.

- [ ] **Step 7: CLAUDE.md** — in "DuckDB from tests and tools", after the
  `exportParquet` bullet, add:
  > - `_ts` (TIMESTAMPTZ, µs) is `_time` as the model's `"time"` shows it,
  >   stored so a `"time"` filter prunes. Every writer of `_time` sets `_ts`
  >   too: `row()` through `tsMicros` (half away from zero, as DuckDB casts),
  >   and SQL as `CAST(timezone('UTC', <new _time>) AS TIMESTAMPTZ)` — in an
  >   `UPDATE`, from the new value, not the column. `validateRows` and
  >   `TestTsMatchesTime` check it.

- [ ] **Step 8: Commit** — `feat(duckstore): store _ts so "time" filters prune; schema 3`

  Note for the orchestrator's report: once this lands, the user's serve
  (under air) migrates their data folder on restart: about 15–30 s
  unreachable for ~445 MB of archives (`loghorn.migrating` tells clients).

---

### Task 3: Plan tests for the model, ToSQL and the page; help text

**Review:** standard · **Model:** default

**Files:**
- Create: `internal/duckstore/pushdown_test.go` (package `duckstore_test`, external, so it can import `duckstoretest` and `plantest`)
- Create: `internal/store/pushdown_test.go`
- Modify: `internal/query/tosql_model_test.go` (it already runs ToSQL over the real model views; the spec named `tosql_duckdb_test.go`, but that file runs the duckdb CLI over hand-made tables, which have no `_ts`)
- Modify: `help_topics.go` (`sqlHelp`), `internal/web/sql.go` (timeout message and its comment), `CLAUDE.md`

**Interfaces:**
- Consumes: Task 1 (`plantest.TimeFilters`, `plantest.Check`, `duckstoretest.OpenPushdown`, `PushdownRecords`, `PushdownScans`, `PushdownFrom/To`); Task 2 (`_ts`, the view's `_ts AS "time"`).
- Produces: nothing other tasks use.

- [ ] **Step 1: Model tests** (`internal/duckstore/pushdown_test.go`)
  - `TestModelTimePushdown`: two engines — `duckstoretest.OpenPushdown`
    (min `PushdownScans`) and `duckstore.OpenMemory` with `PushdownRecords()`
    added and synced (min `{Tables: 1}`). Apply `duckstore.ModelDDL` with log
    and span tables (fields from the records) and one favorite with `View:
    SELECT * FROM spans WHERE name = 'GET /x'` (see `Favorites` in
    `duckstore.Model`), via `e.WithModel`, and inside it `e.ReadOnly`. On
    `logs` and `spans`, column `_ts`, each of: `"time" >= ?`, `"time" < ?`,
    `"time" BETWEEN ? AND ?` (args `PushdownFrom`, `PushdownTo`), `"time" >=
    now() - INTERVAL 1 HOUR` (passes only because every part holds
    `PushdownLate`), and `"time" >= ?` on `favorites."<id>"`.
  - `TestModelTimePushdownDetectsCast`: on the file engine, a hand-made view
    `memory.main.old_logs AS SELECT CAST(timezone('UTC', _time) AS
    TIMESTAMPTZ) AS "time" FROM memory.main.all_records WHERE _source =
    'log'`; `plantest.Check` with `"time" >= ?` and column `_ts` (and with
    `_time`) returns an error.

- [ ] **Step 2: ToSQL test** (`tosql_model_test.go`)
  `TestToSQLPushesTimeDown`: over `OpenPushdown` (open the engine directly;
  `backend{e}` from `backend_test.go` gives `RunSQL` its backend), with the
  model applied as `TestToSQLOverModel` does: (a) a log samples query with
  `Range{From, To}` = `PushdownFrom`/`PushdownTo` in RFC 3339; (b) the same
  with a resolved focus on instance `I-mid` (resolve it as
  `TestToSQLFocusDuckDB` does). `ToSQL(q, s, &res)`, then
  `plantest.TimeFilters` on the SQL (no args) with column `_ts`, min
  `PushdownScans`.

- [ ] **Step 3: Page-query test** (`internal/store/pushdown_test.go`)
  `TestPageQueriesPushTimeDown`: `e := duckstoretest.OpenPushdown(t,
  t.TempDir())`, `s := wrap(e, ModeHistorical)`. Set `queryBackend` (restore
  it with `t.Cleanup`) to a backend that records every `(q, args)` passed to
  `QueryContext` before delegating (as `countingBackend` in `focus_test.go`
  wraps). For each case run `s.Query(ctx, sch, q, now)` (`now` =
  `PushdownTo.Add(time.Hour)`, `sch` from `s.Schema("shop", source)`), then
  for each recorded statement except the StreamTotal one (it ends with
  `SELECT (SELECT count(*) FROM r), (SELECT count(*) FROM m)`), run
  `plantest.TimeFilters(t, e.DB(), q, args, "_time", duckstoretest.PushdownScans)`.
  Cases (app `shop`): samples with from+to; to only; a focus (`Focus{App:
  "shop", Run: "I-mid"}`) with and without a range; search with a range;
  table (group by a field, a count); graph; heatmap of spans; heatmap with
  `Cell` (`From`/`To` inside the range, `Hi` set). Fail if a case records no
  statement. If a case's statement does not push down, do not change the
  page's query: stop and report it with the plan (the spec says these already
  push down).

- [ ] **Step 4: Run, expect PASS** —
  `go test ./internal/duckstore/ ./internal/query/ ./internal/store/ -run 'Pushdown|PushTimeDown|PushesTimeDown|DetectsCast' -count=1 -v`

- [ ] **Step 5: Text** (decision 1; the old texts say a `"time"` range reads everything)
  - `sqlHelp`, the sentence `use "time" to line up logs and spans.` becomes
    `use "time" to line up logs and spans, and for time ranges: a "time" range
    skips archived records outside it unread, where start, end and timestamp
    are read from every record.`
  - `sqlHelp`, the line `A "time" range selects the right rows but still
    reads every record.` becomes `A "time" range skips older records unread
    too.`
  - `internal/web/sql.go`: the timeout message keeps `bound seq` (asserted by
    `internal/web/sql_test.go`) and replaces `; a "time" range alone still
    reads every one)` with `) or "time" (WHERE "time" >= now() - INTERVAL 1
    HOUR)`; fix the comment above it, which says no scan can prune by "time".
  - `CLAUDE.md`, "Commands and serve" or "Web view": add
    > - A page query that selects records by time must add a case to
    >   `TestPageQueriesPushTimeDown` (`internal/store/pushdown_test.go`).
    >   Plan tests use `plantest.TimeFilters` over `duckstoretest.OpenPushdown`;
    >   their bounds must fall inside every part's time range, or DuckDB's
    >   statistics drop the filter (always true) or the scan (always false).

- [ ] **Step 6: Run** — `go test . ./internal/web/ -count=1` (covers
  `TestQueryUsageExamplesRun`, `TestReadmeUsageMatchesHelp`, the help-length
  cap), then `go test ./... -count=1`, `go vet ./...`, `gofmt -l .`.

- [ ] **Step 7: Commit** — `test: plan tests for "time" and page time filters; help says "time" prunes`

---

### Task 4: Bound the aggregate view's outer scan

**Review:** standard · **Model:** opus (decision 2: which bound is safe)

**Files:**
- Create: `internal/duckstore/spanbound.go`, `internal/duckstore/spanbound_test.go`
- Modify: `internal/store/store.go` (`AggregateRecords`), `internal/store/aggregate_test.go`, `README.md`, `docs/features.md`

**Interfaces:**
- Consumes: Task 1 (`plantest`, `duckstoretest.OpenPushdown`, `PushdownFrom/To`, `PushdownScans`). Independent of Tasks 2–3 (the outer bound is on `_time`).
- Produces:
  ```go
  // MaxSpanDuration is the longest duration_ms of any stored span, as a
  // duration rounded up to the nanosecond; ok is false when it can't be told
  // (a footer unread, a row group with values but no statistics). The caller
  // holds ReadLock.
  func (e *Engine) MaxSpanDuration(ctx context.Context) (d time.Duration, ok bool)
  // aggregateWhere is AggregateRecords' condition over all_records and its
  // arguments; the caller holds s.read().
  func (s *Store) aggregateWhere(ctx context.Context, name, service string, from, to time.Time, f *query.Focus) (string, []any, error)
  ```

The bound (decision 2, "the range padded by the longest trace"): a trace's
spans start within its root's span, so every span of a trace with a candidate
in `[from, to]` starts in `[from − D, to + D]`, where `D` is the longest
stored span duration. Spans outside it (an async span starting after its
root ended) are dropped; that is accepted. Untimed spans follow the page's
range rules (`rangeConds`): outside any range with a `from`, inside one with
only a `to`.

- [ ] **Step 1: Failing tests**
  - `spanbound_test.go` `TestMaxSpanDuration`: an `OpenMemory` engine with no
    spans → `(0, true)`; with spans of 5 and 1500.5 ms → 1500.5 ms, ok; an
    `OpenFiles` engine with a 2000 ms span archived and a 10 ms span hot →
    2000 ms, ok.
  - `aggregate_test.go` `TestAggregateRecordsKeepsSpansBeforeRange`: one
    trace: root `checkout` at `T−1s`, 3000 ms; child `work` at `T+0.5s`,
    10 ms (parent root); sibling `audit` at `T−0.9s`, 5 ms (parent root);
    another trace's `work` at `T+2h`. `AggregateRecords("work", "*", T,
    T+1min, nil)` returns the root, `work` and `audit` of the first trace and
    nothing of the second.
  - `aggregate_test.go` `TestAggregateRecordsPushTimeDown`: `s :=
    wrap(duckstoretest.OpenPushdown(...), ModeHistorical)`;
    `aggregateWhere(ctx, "GET /x", "shop", PushdownFrom, PushdownTo, nil)`;
    `plantest.TimeFilters(t, s.e.DB(), "SELECT _id FROM all_records WHERE " +
    where, args, "_time", plantest.Scans{Tables: 3, Parquet: 6})` (outer scan
    and both candidate subqueries). Also with a focus on instance `I-mid`.

- [ ] **Step 2: Run, expect FAIL** —
  `go test ./internal/duckstore/ ./internal/store/ -run 'MaxSpanDuration|AggregateRecords' -count=1`

- [ ] **Step 3: Implement**
  - `MaxSpanDuration`: the max of `max(duration_ms)` over each hot part's
    table where `_source = 'otel'` (the parts as `hotIDs` lists them) and,
    for every archive in `e.arch.files` (superseded and expired included: a
    superset only widens the bound), `parquet_metadata(path)` rows with
    `path_in_schema = 'duration_ms'`: `stats_max_value` cast to DOUBLE. A row
    group with NULL `stats_max_value` counts as no spans only when
    `stats_null_count = num_values`; otherwise, or on any error, `ok` is
    false. Read on `e.db` (read side).
  - `aggregateWhere`: today's body of `AggregateRecords` (candidates `cand`,
    the trace/parent condition, args doubled), plus, when `from` or `to` is
    set and `MaxSpanDuration` is ok, an outer bound ANDed before the `trace_id
    IN` part: `_time >= make_timestamp_ns(CAST(? AS BIGINT))` with `from − D`
    (when `from` is set), `_time <= …` with `to + D` (both set), or `(_time
    IS NULL OR _time <= …)` (only `to`). `AggregateRecords` calls it and
    passes the result to `s.e.Records`.

- [ ] **Step 4: Run, expect PASS** — same command as Step 2, plus
  `go test ./internal/store/ -count=1` (`TestAggregateRecordsScoped` keeps passing).

- [ ] **Step 5: User docs (required by the user)** — state the limit where
  users read about the aggregate view: in `README.md`'s **Aggregate operation
  view** paragraph and in `docs/features.md`'s "Range and cap" bullet, add
  that a trace's spans are read from the range widened by the longest stored
  span on each side, so a span that starts after its trace's root span has
  ended (an async follow-up, say) can be left out of the aggregate. Plain
  user wording; no internal names.

- [ ] **Step 6: Run the suite** — `go test ./... -count=1`, `go vet ./...`, `gofmt -l .`

- [ ] **Step 7: Commit** — `perf(store): bound the aggregate view's trace scan by the range and the longest span`

---

## Order

Task 1 → Task 2 → Task 3 → Task 4. Task 2 does not use Task 1 and could run
first; Task 3 needs both; Task 4 needs only Task 1. A final whole-branch
review (Opus) follows.
