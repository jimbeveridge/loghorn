# Schema v2, plan 1: migrations, v2 records, no streams — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use orchestrating-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Store records in the v2 schema (no `_stream`, `_app_key`, promoted OTel columns, `"span.kind"`, plain-text lines as records), with versioned, resumable Go migrations that bring `loghorn.duckdb` and every Parquet archive to the same version before serve (or `run -serve`'s child) starts.

**Architecture:** `internal/duckstore` gains a schema version (a `_meta` table in the DuckDB file, Parquet key-value metadata `loghorn.schema_version` in each archive) and a migrator that runs from `store.Open`, before the engine opens the files. The v1→v2 step re-normalizes every row from `_raw` with the current normalizer, carrying over the values `_raw` can't reproduce. Streams disappear from the read path first (task 3, storage unchanged), then from storage and the record model (task 4).

**Tech Stack:** Go (cgo), DuckDB via `github.com/duckdb/duckdb-go/v2` (DuckDB 1.x bundled; `KV_METADATA` and `parquet_kv_metadata()` verified with DuckDB 2.0 CLI), Parquet.

**Spec:** `docs/superpowers/specs/2026-12-03-schema-v2-favorites-design.md` (§1, §2, §3, §6 storage half). Plans 2 (favorites replace streams and pins, `?app=`/"App" UI rename, Save dialog, columns from each result) and 3 (SQL surface for the LLM) follow.

## Global Constraints

- Commit straight to main; one commit per task at least; every commit builds and passes `go test ./...` (tests of removed behaviour are deleted with it).
- Between this plan and plan 2 the page's stream list, Heatmap `*` stream, pins and favorites' `stream` may be broken or ignored (Jim: acceptable). No stopgap UI.
- loghorn is public: no private app names in code, tests, docs or commits (use `shop-api`, `mail-worker`, …).
- Tests never reach a real serve or the real data folder: `LOGHORN_SOCKET`, `LOGHORN_DATA_DIR`, `HOME` set to temp dirs; socket paths under `os.MkdirTemp("/tmp", …)`; binary tests append `noAgent` (see `CLAUDE.md`).
- Unset `AI_AGENT` for any `duckdb` CLI a test runs. Engine config is locked in `harden()`; nothing may `SET` after it.
- Startup ordering (`CLAUDE.md`): serve takes the lock, then opens the store (migration then import), then binds. `run` must not launch the child before `startOneShot` returns. A migration failure or a newer-schema file fails serve's start (undoing what came before); other store failures keep today's memory fallback.
- Column names: loghorn's own calculated columns start with `_`; promoted columns are named exactly as their OTel attribute and quoted in SQL.
- Progress output never counts per record: the live counter redraws once per 100,000 records; per-file totals come from metadata (`duckdb_tables().estimated_size`, Parquet `parquet_file_metadata().num_rows`), not `count(*)`.
- Plan 2 owns: the `?service=`→`?app=` URL and API JSON rename, the "Service"→"App" label, `query.Query.Service`, `trace.Node.Service`, pins, favorites' `stream` conversion. Don't rename those here.

## Review Focus

1. **Crash between files of one migration** (archives done, DuckDB file not; or one archive done of three): the next start migrates only what's left, nothing is migrated twice, and no query ever sees two versions. Test: task 2 `TestMigrateResumesAfterFailure`.
2. **A write failure mid-file** (disk full): the `.tmp` (or the new table) is removed, the old file is untouched, serve exits with a `*MigrationError`, and the next start retries. Test: task 2 `TestMigrateFailureLeavesFileIntact`.
3. **An archived day that still has rows in the hot table** (a crash between publishing an archive and deleting its rows, see `archiveSelects`): both copies migrate, and queries still show each `_id` once. Test: task 4 `TestMigrateV2DayInBothTableAndArchive`.
4. **A stored row whose `_raw` no longer normalizes** (or normalizes as a different source): the row is kept with the carried-over values and empty attributes, never dropped; validation counts it. Test: task 4 `TestMigrateV2KeepsUnparseableRow`.
5. **A fresh install or an already-current folder**: no output, no `loghorn.migrating` file, no rewrite (file mtimes unchanged). Test: task 2 `TestMigrateNothingToDo`.

---

### Task 1: Record model — plain text, `AppKey`, key collisions, promoted values

**Files:**
- Modify: `internal/record/record.go`, `internal/record/span.go`
- Create: `internal/record/promoted.go`
- Modify (mechanical rename): every user of `Record.Service`, `record.ServiceKey`, `record.DefaultService`, `Store.SetFallbackService` (`internal/store/store.go`, `internal/recorder/recorder.go`, `internal/serve/adopt.go`, `internal/serve/router.go`, `internal/duckstore/writer.go`, `internal/duckstore/read.go`, `internal/trace/*.go`, `internal/web/server.go`, tests)
- Test: `internal/record/record_test.go`, `internal/record/promoted_test.go`

**Interfaces:**
- Produces:
  - `record.Record.AppKey string` (renamed from `Service`; same meaning: filled by `AppKey(fields)`, then the run's service, then the store fallback).
  - `func record.AppKey(fields map[string]any) string` (renamed `ServiceKey`, same lookup order).
  - `const record.DefaultApp = "default"` (renamed `DefaultService`); `func (s *Store) SetFallbackApp(key string)`.
  - `const record.StreamText = "text"`, `const record.StreamUnlabeled = "log"`: **temporary**, the stream of a plain-text line and of a JSON log with no stream label; task 4 deletes them.
  - `var record.PromotedColumns = []string{"service.name", "service.namespace", "service.instance.id", "deployment.environment.name", "process.pid", "otel.scope.name", "span.kind"}`.
  - `type record.Promoted struct { ServiceName, ServiceNamespace, ServiceInstanceID, DeploymentEnvironmentName, OtelScopeName, SpanKind string; ProcessPID *int64 }` and `func record.PromotedOf(r Record) Promoted`.
  - `const record.NestedPrefix = "_nested."`.

- [ ] **Step 1: Write failing tests**
  - `TestNormalizePlainText`: entry from `adapter.RawTextAdapter` for `panic: boom\n` → ok; `Source == SourceLog`, `Stream == StreamText`, `Fields["message"] == "panic: boom"`, `Raw == "panic: boom"`; a GitHub-prefixed line keeps the prefix's time in `r.Time`; a line the adapter gave severity ERROR has `Fields["severity"] == "ERROR"`; no severity detected → no `severity` key.
  - `TestNormalizePlainTextBlank`: `""`, `"   "`, `"\r\n"` → not ok.
  - `TestNormalizeUnlabeledJSON`: `{"msg":"hi","level":"info"}` (no `labels.schema`, no OTLP origin, no httpRequest) → ok, `Stream == StreamUnlabeled`.
  - `TestNormalizeDottedKeyWins`: `{"http":{"route":"a"},"http.route":"b","labels":{"schema":"x"}}` → `http.route == "b"`, `_nested.http.route == "a"`; the same with key order reversed in the input text gives the same fields; `{"http":{"route":"a"},"http.route":"a",…}` → `http.route == "a"` and no `_nested.` key.
  - `TestSpanAttributeDottedKeyWins`: a span whose attributes are `{"db":{"system":"pg"},"db.system":"mysql"}` → `db.system == "mysql"`, `_nested.db.system == "pg"`.
  - `TestPromotedOf` (table): resource beats record (`otel.resource.service.name:"a"` + `service.name:"b"` → `ServiceName == "a"`); record-only (`service.name:"b"` → `"b"`); `otel.resource.process.pid` as `json.Number("50523")` → `*ProcessPID == 50523`; pid `"x"` or `1.5` → nil; `otel.scope.name` → `OtelScopeName`; span with `kind:"SERVER"` → `SpanKind == "server"`; a log with a `kind` field → `SpanKind == ""`.
  - `TestAppKey`: the existing `TestServiceKey` cases, renamed.

- [ ] **Step 2: Run** `go test ./internal/record/ -run 'PlainText|Unlabeled|DottedKey|Promoted|AppKey'` — expect FAIL (undefined names, rejected lines).

- [ ] **Step 3: Implement**
  - `Normalize`: the `default:` branch (no JSON object) builds a plain-text record when `strings.TrimSpace(e.Message) != ""`: fields `message` (the line without trailing `\r\n`), `severity` (`e.Severity`'s name when detected), `timestamp` (RFC 3339 of `e.Timestamp` when non-zero); `Raw` = trimmed line; `Time` = `e.Timestamp`. A JSON log with no stream after the existing lookups gets `StreamUnlabeled` instead of being rejected. Update `Normalize`'s doc comment.
  - Collision rule, shared by the log normalizer (`payload`, `flatten`) and `spanRecord`'s attribute loop: track for each written path whether it came from a literal key spelled with that path's dots at the point of writing; when a nested expansion and a literal key produce the same path with different values, the literal one stays at the path and the nested one goes to `NestedPrefix + path`; equal values keep one copy. Promotion and the existing `jsonPayload.`/`attributes.` collision prefixes are unchanged.
  - `PromotedOf`: for each OTel key `k` except scope and kind, the first non-empty of `fields["otel.resource."+k]`, `fields[k]`; `OtelScopeName` from `fields["otel.scope.name"]`; `SpanKind` = lower-cased `fields["kind"]` for `SourceOtel` records only; `ProcessPID` only from a `json.Number` that parses as int64.
  - The renames, with `gofmt`/`gopls rename` where possible; comments that say "service key" say "app key".

- [ ] **Step 4: Run** `go test ./...` — expect PASS. `go vet ./...` clean.

- [ ] **Step 5: Commit** `feat(record): plain-text records, AppKey, dotted keys win over nested, promoted values`

---

### Task 2: Schema versions and the migration framework

**Review: full** (schema/migrations, file replacement, crash safety). **Model: opus.**

**Files:**
- Create: `internal/duckstore/version.go` (stamps, reading versions, errors), `internal/duckstore/migrate.go` (migrator, per-file migration, validation), `internal/duckstore/progress.go` (progress lines, `loghorn.migrating`)
- Modify: `internal/duckstore/files.go` (`_meta` on create), `internal/duckstore/archive.go` (stamp archives; split `validate`)
- Test: `internal/duckstore/migrate_test.go`, `internal/duckstore/version_test.go`

**Interfaces:**
- Consumes: `Engine.rebuild`, `row`, `saveTallies`, `columnList`, `tableDDL`, `fieldsDDL`, `archiveSelect`, `syncFile` (existing).
- Produces:
  - `const SchemaVersion = 1` (task 4 sets 2).
  - `const MetaTable = "_meta"`: `(key VARCHAR PRIMARY KEY, value VARCHAR)`; key `schema_version`. A DuckDB file without it is version 1; a Parquet file without `loghorn.schema_version` is version 1. Version 1 is never written as a stamp.
  - `type NewerSchemaError struct { File string; Found, Current int }`; `Error()` = `"<File> was written by a newer loghorn (schema <Found>; this loghorn reads schema <Current>); upgrade loghorn to open it"`.
  - `type MigrationError struct { File string; Err error }`; `Error()` = `"upgrading <File> to schema <SchemaVersion>: <Err>"`; `Unwrap()`.
  - `type MigrateOptions struct { Dir string; Progress io.Writer; Live bool; Now func() time.Time }` (nil `Progress`: silent; `Live`: `Progress` is a terminal).
  - `func Migrate(in config.Input, warn func(string), o MigrateOptions) error`: checks every file first and returns `*NewerSchemaError` before changing anything; otherwise migrates every file below `SchemaVersion`; returns nil and prints nothing when there is nothing to do.
  - `func ClearStale(dir string) error`: removes the DuckDB file (and `.wal`) and archives when any is below `SchemaVersion`; returns `*NewerSchemaError` (removing nothing) when any is above. Used when the files are about to be re-imported from text anyway.
  - `const MigratingFile = "loghorn.migrating"`; `type MigrationStatus struct { PID, Done, Total int; File string; Updated time.Time }` (JSON); `func ReadMigrating(dir string, now time.Time) (MigrationStatus, bool)`: false when absent, unreadable, or `Updated` older than 2 minutes (a crashed migration's leftover).
  - Internal: `type step struct { from int; apply func(e *Engine, oldRows string, put func([]record.Record) error) error }` — `oldRows` is a SELECT over one file's rows in version `from`'s layout; `put` writes rows in version `from+1`'s layout. `type migrator struct { target int; steps []step; failAfterFiles int /* test hook: fail the file after this many */ }`; `Migrate` uses `migrator{target: SchemaVersion, steps: steps}` where `var steps []step` is empty in this task.

- [ ] **Step 1: Write failing tests** (a test migrator with `target: 2` and a test step 1→2 that rewrites `message` to upper case and keeps everything else; fixture helper `writeV1Folder(t, dir)` makes a DuckDB file with today's DDL and 3 archives of 3 days, a few rows each, through the existing writer and `Archive`)
  - `TestNewFileIsStamped`: `OpenFiles` on an empty dir → `_meta.schema_version == SchemaVersion` (task 4 flips this to "2"); `SchemaVersion == 1` writes no row (version 1 is "no stamp").
  - `TestArchiveIsStamped`: after `Archive`, `parquet_kv_metadata` of the file has `loghorn.schema_version` = `SchemaVersion` when > 1; absent at 1.
  - `TestMigrateNothingToDo`: current folder → nil, empty progress output, no `loghorn.migrating`, mtimes unchanged.
  - `TestMigrateUpgradesEveryFile`: v1 folder, test migrator → every archive and the DuckDB file at version 2, every `message` upper case, same `_id` set and count per file, tallies present for every retained day.
  - `TestMigrateRefusesNewer`: one archive stamped 3 → `*NewerSchemaError{File: <archive path>, Found: 3, Current: 2}`; no file changed (mtimes, content).
  - `TestMigrateResumesAfterFailure`: `failAfterFiles: 1` → `*MigrationError`; exactly one archive at 2, the others and the DuckDB file at 1; no `.tmp` left; a second run with no hook finishes; the already-migrated archive is not rewritten (mtime unchanged).
  - `TestMigrateFailureLeavesFileIntact`: a step whose `put` fails on the second batch → `*MigrationError`; the failing file's bytes unchanged; no `.tmp`; `loghorn.migrating` removed.
  - `TestMigrateProgress`: v1 folder with 4 files, `Live: false` → output lines match, in order:
    ```
    loghorn: upgrading stored records to schema 2 (one time)
    loghorn:   1/4 records-<day1>.parquet… done in <d>
    loghorn:   2/4 records-<day2>.parquet… done in <d>
    loghorn:   3/4 records-<day3>.parquet… done in <d>
    loghorn:   4/4 loghorn.duckdb (<n> records)… done in <d>
    loghorn: upgrade done in <d>
    ```
    (archives first, oldest first; the DuckDB file last, because its tallies cover the archived days). With `Live: true` and a batch size forced to 2 rows, the output also has `\r`-redrawn `… <k> records` updates at each multiple of the test's live interval (production: 100,000).
  - `TestReadMigrating`: written during a migration (observed from the test step) → `Done`, `Total`, `File`; after → absent; a file with `Updated` 3 minutes old → false.
  - `TestClearStale`: through the internal `clearStale(dir string, target int) error` (which `ClearStale` calls with `SchemaVersion`): v1 folder, target 2 → files removed; with an archive stamped 3 → `*NewerSchemaError`, nothing removed; everything current → nothing removed.

- [ ] **Step 2: Run** `go test ./internal/duckstore/ -run 'Stamped|Migrate|ReadMigrating|ClearStale'` — expect FAIL.

- [ ] **Step 3: Implement**
  - Versions: DuckDB file version via `SELECT value FROM <alias>.main._meta WHERE key = 'schema_version'` (missing table → 1); archive version via `parquet_kv_metadata(path)` (missing key → 1). Archive export adds `KV_METADATA {'loghorn.schema_version': '<SchemaVersion>'}` to its `COPY` when `SchemaVersion > 1`.
  - `Migrate` opens its own in-memory engine (`open(in, warn)`, so `rebuild` uses the configured input), never `harden()`s it, and closes it before returning. Archives are migrated first, oldest first, then the DuckDB file.
  - Per archive: read through `archiveSelect([]string{path})`, apply the step chain from the file's version to `target` into a temporary in-memory table (each step reads the previous step's table), `COPY … TO <path>.tmp (FORMAT parquet, COMPRESSION zstd, KV_METADATA {…})` ordered by `_id`, validate, `syncFile`, rename, `syncFile` the directory.
  - DuckDB file: `ATTACH` it; in one transaction create `records_new` (target DDL), fill it through the steps in batches of 20,000 rows by `_id`, validate, drop `records`, rename `records_new` to `records`, drop and recreate `_fields` with the target DDL and refill it from every row of the file and every (now current) archive through `saveTallies`, upsert `_meta.schema_version`; `COMMIT`. On error `ROLLBACK`.
  - Validation for a migration: count, min/max/sum of `_id`, `bit_xor(hash(_raw))` (not `attributes`, which re-normalizing may change). Archive publishing keeps comparing `attributes` too: split today's `validate` into `validateRows(src, file string, attrs bool)`.
  - Progress: header line only when at least one file needs migrating; per-file totals from metadata; `Live` redraws `\r loghorn:   i/n name… <k> records` once per 100,000 rows (a package var the test can lower); without `Live`, only the finished lines. `loghorn.migrating` is written (temp file + rename) at each file start and each live interval, and removed on success and on failure.

- [ ] **Step 4: Run** `go test ./internal/duckstore/... && go vet ./internal/duckstore/` — expect PASS. Then `go test ./...` — PASS.

- [ ] **Step 5: Commit** `feat(duckstore): schema version stamps and a resumable migration framework`

---

### Task 3: Streams leave the read and query path

Storage still writes `_stream` (task 4 removes it); nothing reads it after this task.

**Files:**
- Modify: `internal/duckstore/read.go`, `internal/duckstore/model.go`, `internal/store/store.go`, `internal/store/sql.go`, `internal/query/query.go`, `internal/query/sqlrun.go`, `internal/query/tosql.go`, `internal/schema/types.go`, `internal/schema/infer.go`, `internal/schema/saved.go`, `internal/web/server.go`, `cmd_query.go`, `README.md` (help block), `dispatch.go` only if `topHelp` mentions the model
- Test: the matching `_test.go` files; `internal/web` handler tests; `cmd_query_sql_test.go`; `cli_query_e2e_test.go`

**Interfaces:**
- Consumes: task 1's `Record.AppKey`.
- Produces:
  - `func (e *Engine) Relation(source, app string, cols []schema.Field) (string, []any)`: base columns `_id, _time, _time_inherited, _app_key*, _source, _raw` (*still the `_service` column until task 4; alias it `_app_key` in the SELECT), `_text`, then `vi`, `xi` per field as today.
  - `func (e *Engine) Rebuild(id int64, t time.Time, inherited bool, app, source, raw string) record.Record`.
  - `func (e *Engine) Tallies(source, app string) (map[string]schema.Tally, error)`: every path of every kind of source.
  - `type ModelTable struct { Source string; Fields []schema.Field }`; model views `memory.main.logs` and `memory.main.spans` (no more `logs."<stream>"`), model columns `seq, time, app_key, raw` then the fields; `loghorn.tables` lists `logs` and `spans`; the `logs`/`spans` schemas are no longer created.
  - `func (s *Store) Schema(app, source string) (schema.Schema, error)` (cache key `[2]string`); `func (s *Store) Apps(source string, from, to time.Time) ([]Count, error)` replaces `Kinds` (the per-app counts it returned as `services`); `Store.Streams` and `StreamCount` deleted.
  - `schema.Schema` loses `Stream`; `func schema.FromTallies(source string, tallies map[string]Tally) Schema`.
  - `query.Query.Stream` stays as a field, documented "ignored since schema v2; favorites saved with it still load" and never read.
  - Web: `GET /api/streams` removed; `GET /api/kinds` answers `{"kinds": [], "services": <Apps>}` (the page's app picker keeps working); `GET /api/schema` and `POST /api/query` no longer require `stream`; `server.effective(svc, source string)`.
  - SQL text from `-to-sql` and the `-sql` help: tables `logs` and `spans`; the app filter is `app_key = '<app>'`; examples updated (`SELECT app_key, count(*) AS n FROM logs WHERE "loghorn.run.id" = loghorn.this_run_id() GROUP BY ALL`; `DESCRIBE spans`).

- [ ] **Step 1: Update tests first**
  - `TestRelationIgnoresStream` (duckstore): records of two old streams in one source → one `Relation("log", "*", cols)` returns both.
  - `TestModelViews` (duckstore): after `ModelDDL`, `SELECT count(*) FROM logs` and `FROM spans` work; `SELECT * FROM loghorn.tables` has exactly the rows `logs` and `spans`; column `app_key` exists.
  - `TestToSQLUsesSourceTable` (query): a URL query with `source:"otel"` and `service:"shop-api"` → SQL reads `FROM spans` and has `app_key = 'shop-api'`; no `stream` needed (the old `"sql: no stream"` error is gone).
  - Web: `/api/query` without `stream` → 200; `/api/kinds?source=otel` → `kinds` is `[]`, `services` has per-app counts; `/api/streams` → 404.
  - Delete tests of per-stream behaviour (per-stream views, `Streams`, kinds counts per stream, `stream is required`); keep their coverage of the remaining behaviour.
  - `TestReadmeUsageMatchesHelp` stays green with the new help text.

- [ ] **Step 2: Run** the touched packages' tests — expect FAIL.

- [ ] **Step 3: Implement** the interfaces above. Field inference per (app, source) merges all old kinds' tallies with `schema`'s existing merge rules; field settings (`fields-<source>.toml`) apply as today.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` — PASS. Smoke: `go run ./internal/web/demo <a JSON log file>` starts and `/api/query` with no stream returns rows (the sidebar may be empty: accepted).

- [ ] **Step 5: Commit** `refactor: read and query records by source and app, not stream`

---

### Task 4: The v2 records schema and the v1→v2 migration

**Review: full** (schema, migration, data rewrite). **Model: opus.**

**Files:**
- Modify: `internal/duckstore/tables.go`, `internal/duckstore/writer.go`, `internal/duckstore/read.go`, `internal/duckstore/migrate.go` (register the step), `internal/duckstore/version.go` (`SchemaVersion = 2`), `internal/record/record.go`, `internal/record/span.go`, `internal/trace/trace.go`, `docs/DECISIONS.md`
- Create: `internal/duckstore/migrate_v2.go`, `internal/trace/group.go`
- Test: `internal/duckstore/migrate_v2_test.go`, `internal/duckstore/engine_test.go`, `internal/duckstore/bench_test.go`, `internal/trace/group_test.go`, `internal/record/*_test.go`

**Interfaces:**
- Consumes: task 1 `PromotedOf`, `PromotedColumns`, `AppKey`; task 2 `step`, `migrator`, `SchemaVersion`; task 3 `Relation`, `Rebuild`, `Tallies` signatures.
- Produces:
  - Records columns, in order: `_id BIGINT, _time TIMESTAMP_NS, _time_inherited BOOLEAN, _source VARCHAR, _app_key VARCHAR, "service.name" VARCHAR, "service.namespace" VARCHAR, "service.instance.id" VARCHAR, "deployment.environment.name" VARCHAR, "process.pid" BIGINT, "otel.scope.name" VARCHAR, trace_id VARCHAR, span_id VARCHAR, parent_span_id VARCHAR, "span.kind" VARCHAR, severity VARCHAR, message VARCHAR, duration_ms DOUBLE, attributes JSON, _raw BLOB`. `_stream` and `_service` gone. Empty promoted values are NULL.
  - `_fields`: `(day INTEGER, app_key VARCHAR, source VARCHAR, path VARCHAR, n BIGINT, kinds INTEGER, PRIMARY KEY (day, app_key, source, path))`.
  - `SchemaVersion = 2`; `steps = []step{{from: 1, apply: renormalizeV1}}`.
  - `func (r Record) SourceOrLog() string` replaces `r.Key().Source`.
  - `func trace.spanGroup(kind string, f map[string]any) string`: read-time colour group for the waterfall with exactly today's `SpanStream` outputs (`gen_ai`, `messaging`, `rpc`, `db`, `http.server`, `http.client`, `span`) and precedence; `trace.Node.Type` is set from it, so `trace.js` is unchanged.
  - Removed: `Record.Stream`, `StreamKey`, `Record.Key`, `AllStreams`, the `Stream*` constants (incl. task 1's temporary two), `spanRules`, `SpanStream`, the `span.type` field and its `spanOwnFields` entry, `otlpStream`, `OTLPDefaultStream`, `HTTPRequestStream`, `labels.schema`-based acceptance in `Normalize`. Grep comments for every removed name (`CLAUDE.md`: comments in `tosql.go`/`sqlrun.go` once named Go functions).

- [ ] **Step 1: Write failing tests**
  - `TestRowV2` (duckstore): an OTLP span record with resource `service.name`, `service.namespace`, `service.instance.id`, `deployment.environment.name`, `process.pid`, scope name and `kind:"server"` → each column holds its value, `"span.kind" == "server"`, `attributes` still has every field; a plain-text log → promoted columns NULL, `message` set.
  - `TestTalliesKeyedByApp`: two records of one app and source with different former streams → one tally row per path.
  - `TestMigrateV2` (fixture: a v1 folder written by a helper that creates the **v1 DDL literally** (copy today's `columns` list into the test as `v1Columns`) with rows: a span, a JSON log with `labels.schema`, an OTLP log, a row with `_time_inherited = true` and a `_time` that `_raw` doesn't contain, a row whose `_service` is `shop-api` though its `_raw` names no service, a row with `_service = 'default'`; two archives and the DuckDB file) → after `Migrate`: every file at 2; per `_id`: `_time`, `_time_inherited`, `_source` and `_app_key` equal the v1 `_time`, `_time_inherited`, `_source`, `_service`; promoted columns filled from `_raw`; `_stream` absent; `_fields` has `app_key` and no `kind`; progress shows `3/3`.
  - `TestMigrateV2DayInBothTableAndArchive`: a day with rows both in the DuckDB file and its archive (as a crash between publish and delete leaves it) → after migration `SELECT count(*), count(DISTINCT _id) FROM all_records` are equal, and every row is v2.
  - `TestMigrateV2KeepsUnparseableRow`: a v1 row whose `_raw` is `not json at all` with `_source = 'otel'` → still present after migration, carried values intact, `attributes` `{}`.
  - `TestSpanGroup` (trace): the cases of today's `TestSpanStream`, moved and pointed at `spanGroup`.
  - Promoted read path: `TestRelationReadsPromotedColumn`: a schema field `service.name` → the generated SQL reads `"service.name"`, not `attributes`.
  - `BenchmarkPresenceFilters` (bench_test.go): 3 days × 300,000 spans (generated, half archived to Parquet): `"span.kind" = 'server' AND attributes->>'http.request.method' IS NOT NULL` and `"span.kind" = 'client' AND attributes->>'db.system.name' IS NOT NULL`, count and first 100 rows by `_time`.

- [ ] **Step 2: Run** `go test ./internal/... -run 'RowV2|TalliesKeyedByApp|MigrateV2|SpanGroup|PromotedColumn'` — FAIL.

- [ ] **Step 3: Implement**
  - Table DDL, `row` (promoted values from `PromotedOf`, `_app_key` from `r.AppKey`), `saveTallies`, `Relation` base columns, `rowsToRecords`/`Rebuild` (no stream).
  - `relation()`: a field whose `Path` is in `record.PromotedColumns` reads its column (converted to the field's type as `modelValue` does) instead of extracting from `attributes`.
  - `renormalizeV1(e, oldRows, put)`: read `_id, _time, _time_inherited, _service, _source, _raw` in batches of 20,000 by `_id`; rebuild each with `e.rebuild(source, raw)`; on failure keep `record.Record{Source: source, Fields: map[string]any{}, Raw: raw}`; set `Seq = _id`, `Time` (NULL `_time` stays zero, written NULL), `TimeInherited`, `AppKey = _service`; `put` the batch (rows through `row`).
  - `Normalize`: with no stream, every JSON object, YAML document and non-blank plain-text line is a record. Note in the `Normalize` doc comment what rejection used to filter (lines with no stream label) and that `-filter`/alerts are unaffected because they work on entries, not records.
  - Run the benchmark: `go test ./internal/duckstore/ -run '^$' -bench PresenceFilters -benchtime 5x`. If either filter's p50 is over 500 ms, promote `"http.request.method"` and `"db.system.name"` to VARCHAR columns (add to `PromotedColumns` and the DDL, before `"span.kind"`) in this same version, and rerun.
  - `docs/DECISIONS.md`: new entry "Schema v2: versioned migrations, no stored stream, promoted OTel columns" (date, decision, why, consequences: plain-text lines become records; old binaries can't read a v2 folder; the benchmark numbers).

- [ ] **Step 4: Run** `go test ./... && go vet ./...` — PASS. Then `golangci-lint run --no-config --default=none -E unused --tests=false ./internal/...` until it prints nothing.

- [ ] **Step 5: Commit** `feat(duckstore): schema v2 records and the v1→v2 migration`

---

### Task 5: Migration at startup — serve, `run -serve`, and what clients say

**Review: full** (startup ordering, process lifecycle, data deletion in `ClearStale`).

**Files:**
- Modify: `internal/store/open.go`, `internal/serve/serve.go`, `cmd_serve.go`, `cmd_run.go`, `cmd_status.go`, `cmd_ui.go`, `cmd_query.go` (only where they report serve not running), `CLAUDE.md`
- Test: `internal/store/open_test.go`, `internal/serve/serve_test.go`, `cmd_run_serve_test.go`, `cmd_status_test.go`, `e2e_test.go`

**Interfaces:**
- Consumes: task 2 `Migrate`, `ClearStale`, `NewerSchemaError`, `MigrationError`, `ReadMigrating`, `MigrateOptions`; task 4's v2.
- Produces:
  - `recorder.Options` gains `RunID string`; `serve` sets it wherever it sets `Service` (`internal/serve/router.go` `recorderFor`, `internal/serve/adopt.go`). A plain-text record (no JSON object) stored by that recorder gets `Fields["loghorn.run.id"] = RunID` when the field is absent and `RunID != ""`, so a record's run is known for plain text as for tagged JSON. Live only: `loghorn.log` still writes plain-text lines unchanged (tagging them on disk is deferred, Jim 2026-12-03), so a re-import from text has no run for them. Test `TestPlainTextRecordCarriesRunID` (recorder): a recorder with `RunID: "r1"` storing `boom` → the stored record's `loghorn.run.id == "r1"`; a JSON line keeps its own run id.
  - `store.Options` gains `Progress io.Writer` and `ProgressLive bool`.
  - `openWriter`: when the files are marked imported, `duckstore.Migrate(o.Input, o.Warn, MigrateOptions{Dir: o.Dir, Progress: o.Progress, Live: o.ProgressLive, Now: o.Now})` runs before `OpenFiles`; any error is returned. When not marked imported, `duckstore.ClearStale(o.Dir)` runs before `OpenFiles` (the import rebuilds them); a `*NewerSchemaError` is returned.
  - `OpenFiles` refuses (error naming the file and both versions) a DuckDB file or archive whose version isn't `SchemaVersion`, as a guard: after `openWriter` nothing should reach it.
  - `serve.Options` gains `LogIsTerminal bool`; `openStore() error`: a `*duckstore.NewerSchemaError` or `*duckstore.MigrationError` fails `Start` (after undoing the log files, as other start failures do); any other store error keeps today's memory fallback.
  - `cmd_serve.go` and `startOneShot` set `LogIsTerminal` from `term.IsTerminal` on the log's fd.
  - Client wording when no socket answers and `duckstore.ReadMigrating(datadir, now)` is true: `loghorn serve is upgrading stored records (<Done> of <Total>); try again when it finishes` (status, ui, query), and for `run`: `loghorn: serve is upgrading stored records (<Done> of <Total>); recording this run to <dir> for serve to adopt` in place of today's "serve isn't running; recording this run to …" line (`cmd_run.go:454`, `serveDownMessage` at `cmd_run.go:514`).

- [ ] **Step 1: Write failing tests**
  - `TestOpenMigratesImportedFiles` (store): a v1 folder marked imported → `Open` returns a store whose records are v2; `Progress` got the header line.
  - `TestOpenClearsStaleUnimported` (store): a v1 folder not marked imported, with text logs → files rebuilt from text at v2 (count equals the text's records, including a plain-text line).
  - `TestOpenRefusesNewer` (store): an archive stamped 3 → `Open` error is `*NewerSchemaError`; nothing removed.
  - `TestStartFailsOnNewerSchema` (serve): `Start` returns the error, the lock is released and no socket exists.
  - `TestRunServeMigratesBeforeChild` (binary, `cmd_run_serve_test.go`): data dir with a v1 folder marked imported; `loghorn run -serve -- sh -c 'echo child-started'` with `LOGHORN_ALLOW_AGENT=1`, stderr and stdout merged in order → the `upgrade done` line appears before `child-started`.
  - `TestRunServeNewerSchemaStillRunsChild` (binary): an archive stamped 3 → stderr has `can't start serve:` with the `NewerSchemaError` text; the child still runs and its exit code is run's.
  - `TestStatusReportsMigration` (binary): a fresh `loghorn.migrating` in the data dir and no socket → `status` exits 1 and prints `upgrading stored records (2 of 4)`; with `Updated` 3 minutes old → today's "isn't running" text.

- [ ] **Step 2: Run** `go test . ./internal/store/ ./internal/serve/ -run 'Migrat|Stale|Newer|Upgrad'` — FAIL.

- [ ] **Step 3: Implement** the interfaces above. Keep `run`'s order: flags, config, probe, `startOneShot` (which migrates) or `serveDown`, then the child.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` — PASS. Hand smoke (scratch `LOGHORN_DATA_DIR`, `LOGHORN_SOCKET`, `HOME`; `LOGHORN_ALLOW_AGENT=1`): copy a v1 fixture folder in, run `loghorn serve` in a terminal, see the counter and `upgrade done`, then `loghorn query -sql 'SELECT "span.kind", count(*) FROM spans GROUP BY ALL'`.

- [ ] **Step 5:** `CLAUDE.md` "Startup ordering": add that `store.Open` migrates (or clears stale files before a text import) before the engine opens them, that a newer-schema or failed migration fails serve's start, and that `loghorn.migrating` is how clients tell "upgrading" from "not running". Commit `feat: migrate stored records at serve start, before run's child; report progress`.
