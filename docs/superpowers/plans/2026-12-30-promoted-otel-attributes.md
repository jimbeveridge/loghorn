# Promoted OTel attributes implementation plan

> **For agentic workers:** run with the `orchestrating-plans` skill, one task runner per task.

**Goal:** 54 standard OpenTelemetry attributes are typed columns of the records table, so a filter or a group on one takes about 0.3 s over 10.7M spans instead of 13 s.

**Architecture:** `record.StandardColumns` is the one list. `row()` fills the columns with what `schema.Convert` gives, `storedRead` reads them bare, and everything that copies whole rows follows `columnList()`. Tasks 2 and 3 add what keeps the wider files cheap and moves the test views to the columns. Task 5 adds a one-time store conversion, used on a clone; task 6 deletes it and measures the final build.

**Tech Stack:** Go with cgo (duckdb-go, DuckDB 2.0.1), Parquet.

**Spec:** `docs/superpowers/specs/2026-12-16-promoted-otel-attributes-rfc.md` ("the RFC"). Issue #32.

## Global Constraints

- The column list, names, types and order are the RFC's "The attribute list": HTTP, database, messaging, RPC, errors, events, GenAI, then `host.name` and `vcs.ref.head.revision`. 54 columns, VARCHAR or BIGINT, after `_test`. `SchemaVersion` is 7. Once task 1 has landed, no task changes the layout: the converter of task 5 is built from its own commit and must write what the final build reads.
- The attribute always stays in `attributes`. No older attribute name is mapped (#34).
- The product gets no migration: `CheckVersions` refuses schema 6 with every file unchanged.
- loghorn is a public repository. No name, path, service, route, span name or other data of the private app whose store is measured goes into code, tests, docs, commit messages or reports. Query outputs and the query file stay in the scratchpad.
- **Never touch the real data folder (`~/Library/Application Support/loghorn*`), the real serve or `/tmp/loghorn.sock`,** not even to read. Work on clones only. For anything run by hand, `export` `LOGHORN_DATA_DIR`, `LOGHORN_SOCKET` (a short path under `mktemp -d /tmp/lh.XXXX`) and `HOME`, one variable per `export`: zsh doesn't split `env $VARS`. A scratch serve also needs `LOGHORN_ALLOW_AGENT=1` and `-web-port 0 -otlp-http-port 0 -otlp-grpc-port 0`. Never pipe into loghorn. Stop only processes you started, by PID.
- Work in `/Users/jim/code/loghorn/.claude/worktrees/promoted-attrs`, on branch `promoted-attrs`. Commit with explicit pathspecs. Don't push. Every commit message ends with these two lines:

```
Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>
Claude-Session: https://claude.ai/code/session_01BwT7CMk7pi3nUVcLQBMo8W
```

- Every task ends with `gofmt -l .` printing nothing, `go build ./...` and `go vet ./...` passing, and its named tests passing.
- A prototype's diff is at `/private/tmp/claude-501/s/674439312152/scratchpad/proto.patch`. It is unreviewed spike code with known faults (it has the metadata cache off, for one). Consult it for where a change goes; don't apply or copy it.

## Review Focus

- A string, or an array of strings, that is odd text in a standard attribute (invalid UTF-8, NUL, `<`, a megabyte long): the record is stored, and its column equals what reading the JSON gives. DuckDB refuses the whole row for a bad VARCHAR, and the record is lost. (Task 1)
- A value that doesn't fit an int column (`"abc"`, `1.5`, past int64), and a field whose type isn't the column's: the record is stored, and a field typed string still shows every value. (Task 1)
- An archive file replaced under the same name while serve runs: queries see the new file, not a cached footer. (Task 2)
- A merge or archive that loses or changes a stored column: refused by `compareRows`. (Task 2)
- A test result with an empty `test.case.result.status`, or with none: a log is no result, a span named after its test still is one. (Task 3)

---

### Task 1: Store and read the standard columns

Model: opus
Review: full

**Files:**
- Create: `internal/record/standard.go`, `internal/record/standard_test.go`, `internal/duckstore/standard.go`
- Modify: `internal/record/promoted.go` (`PromotedColumns` and the comments that say `host.name` and `vcs.ref.head.revision` live in JSON alone), `internal/duckstore/tables.go` (`columns`), `writer.go` (`row`), `version.go` (`SchemaVersion`), `read.go` (`storedRead` and its comment), `model.go` (`columnsView`)
- Test: `internal/duckstore/stored_read_test.go`, `stored_pushdown_test.go`, `ts_test.go`, `internal/store/lossless_test.go`, `sql_test.go`, `sql_favorites_test.go`, `internal/record/promoted_test.go`, `internal/query/tosql_focus_test.go`, `tosql_where_test.go`

**Interfaces:**
- Produces, in package `record`:
  - `type StandardColumn struct { Name string; Int, Resource bool }`: `Int` is a BIGINT column, else VARCHAR; `Resource` is read resource first.
  - `var StandardColumns []StandardColumn`, in the RFC's order.
  - `func Standard(path string) (StandardColumn, bool)`: a map lookup, as `storedRead` runs once per field of a wide model.
  - `PromotedColumns` is today's 9 names, then `StandardColumns`' names.
- Produces, in package `duckstore`:
  - `func standardField(c record.StandardColumn) schema.Field`: `Path` `c.Name`, `Type` `schema.TInt` or `schema.TString`.
  - `func standardValue(r record.Record, c record.StandardColumn) any`: `int64`, `string` or nil, as the column stores it.

- [ ] **Step 1: the list.** Write `TestStandardColumns`: 54 entries; no name twice, nor one of the first 9; `Resource` for exactly `host.name` and `vcs.ref.head.revision`; `Int` for exactly these 10: `http.response.status_code`, `http.request.body.size`, `http.response.body.size`, `server.port`, `db.response.returned_rows`, `db.operation.batch.size`, `messaging.batch.message_count`, `code.line.number`, `gen_ai.usage.input_tokens`, `gen_ai.usage.output_tokens`. See it fail, then add the list. `TestPromotedOf` compares the first 9 names.
- [ ] **Step 2: failing tests for the values.** In `stored_read_test.go`:
  - Add every standard name to `storedFields`, and `-0`, `" 5 "`, `"+5"`, `"a<b"`, `["a<b","é"]` to `storedValues`.
  - Parity: for a standard column and a field of the column's type, value and bad flag equal the JSON read, with one exception: a value that doesn't fit an int column is NULL and **not** bad.
  - `TestStoredReadForms` cases: `http.route` string and json → `readColumn`; `http.route` int → `readJSON`; `http.response.status_code` int → `readColumn`; the same as string or float → `readJSON`; `host.name` string → `readColumn`, int → `readPromotedJSON`. Same answers for logs and spans.
- [ ] **Step 3: `standardValue`.** Own key only, but for `Resource`: `otel.resource.<name>`, else `<name>`, strings only, as `PromotedOf` reads the vcs names. The value is `schema.Convert(v, standardField(c))`; `Bad`, `Empty` and `""` give nil. One exception: `Convert` marshals an array with HTML escapes (`\u003c`), and `attributes()` doesn't, so an array or object is encoded as `attributes()` encodes it, falling back as it does for a number that isn't JSON. Share that encoder; don't write a second one. If parity still differs for some value, match the JSON read and say so in a comment.
- [ ] **Step 4: write path.** `columns` gets the 54 after `_test` (quoted names), `row()` appends `standardValue` for each, `SchemaVersion = 7`.
- [ ] **Step 5: read path.** In `storedRead`, for a promoted path: the column's type is BIGINT for `process.pid` and `Int` columns. Types match → `readColumn`. No match → `readJSON` for a standard column that isn't `Resource`, because the column has dropped the values that don't fit it; else `readPromotedJSON`, as today. In `columnsView`, `n` stays NULL for the first 9 and the two `Resource` columns, and is counted for the other 52.
- [ ] **Step 6: more tests.**
  - `TestPromotedVcsColumns`: also `host.name` and `vcs.ref.head.revision` against `attrIdentitySQL`, with a case where the resource and the record both have the key, and one where it is a number.
  - `TestStandardColumnPushdown` in `stored_pushdown_test.go`: a filter on `"http.route"` (string) and on `"http.response.status_code"` `>= 500` (int) reaches every scan through `Relation` and through the `spans` view (`plantest.Check`), and `GROUP BY "http.route"` over the view has no `json_extract` in its `EXPLAIN`. The values must vary inside every part, or the statistics decide the filter.
  - `TestOddLinesAreStored`: a JSON log line with an invalid UTF-8 byte in every standard VARCHAR attribute (build the line from `record.StandardColumns`), one with a NUL (`\u0000`) in each, and one with a 1 MB `db.query.text`. Each is stored once and reads back equal.
- [ ] **Step 7: tests that expected the old layout.** `TestColumnsView`: `"http.route"` is `[[true 1]]`, `"host.name"` is `[[true <nil>]]`, and the fast lists gain `host.name`, `vcs.ref.head.revision` and, for logs, `http.route`. `TestFavoritesBadFilter`: `host` gives `"host.name" = 'x'`. `TestFavoriteViewSkipsBadFavorite`, `TestToSQLRefusesIdentityPathFields` and `TestWhereSQLInvalid` use `loghorn.run.id`, which is still refused, in place of `host.name`; the second also gets an assertion that `host.name` is accepted.
- [ ] **Step 8: verify.** `go test ./internal/record ./internal/schema ./internal/duckstore/... ./internal/store ./internal/query ./internal/serve`. `TestTestViews` passes unchanged: its view still reads JSON. Commit: `feat(duckstore): schema 7 stores 54 standard OTel attributes as columns`.

### Task 2: Metadata cache, export width and row comparison

Review: full

**Files:**
- Modify: `internal/duckstore/engine.go` (`open`), `export.go` (`exportParquet`, the comment of `exportRowOverhead`), `archive.go` (`compareRows`)
- Test: `internal/duckstore/export_test.go`, `archive_test.go`, `guard_test.go`

**Interfaces:**
- Consumes: `record.StandardColumns`, `columns`, `columnList()`.
- Produces: `compareRows`' signature is unchanged. `func otherColumns() []string`: the quoted names of every column but `_raw` and `attributes`.

- [ ] **Step 1: the cache.** Failing test `TestParquetMetadataCacheIsOn` on a file engine: `SELECT current_setting('parquet_metadata_cache')` is true on `e.DB()`, on two connections taken at once. Then add `SET GLOBAL parquet_metadata_cache = true` to `open`'s settings. A plain `SET` changes only the writer's connection, which made a first measurement show no gain: say so in the comment, with why the cache is needed (the footers of 12 archives grew from 10.7 to 24.2 MB, and DuckDB parses them at every bind).
- [ ] **Step 2: a replaced file.** `TestMetadataCacheSeesReplacedFile`: query an archive through `all_app_records`, replace the file under the same name by a rename with one that has another row count and a later modification time (`os.Chtimes`), query again: the new count. If DuckDB serves the stale footer, stop and report BLOCKED; don't drop the test.
- [ ] **Step 3: the width.** `exportParquet`'s size query also sums `strlen` of every standard VARCHAR column, in the same single scan. Test `TestArchiveWideQueryTextUnderLowMemory`, beside `TestArchiveWideDayUnderLowMemory` and like it: `lowMemory(t, 256<<20)`, 60,000 spans, each with a distinct 1,500-byte `db.query.text`; the archive succeeds and holds every `_id`.
- [ ] **Step 4: the comparison.** Failing test `TestCompareRowsSeesEveryColumn`: for each of `"http.route"`, `"server.port"`, `status`, `_test` and `_ts`, comparing a source with a copy where that column is NULL in one row fails, and comparing equal rows passes. Then add a third hash to `compareRows`: `hash(<otherColumns, comma separated>)`, reduced per row before the dedup like the other two, and `bit_xor`ed.
- [ ] **Step 5: verify.** `go test ./internal/duckstore/... -run 'Cache|Export|Archive|Merge|Compare|Import|Remove|Outside|LowMemory'`, then all of `go test ./internal/duckstore/...`. Commit: `feat(duckstore): cache Parquet footers; size and check archives by every column`.

### Task 3: A span's name and the test views from columns

Review: full

**Files:**
- Modify: `internal/duckstore/read.go` (`storedRead` and its comment), `model.go` (`testViews`' comment, `testCaseSelect`)
- Test: `internal/duckstore/stored_read_test.go`, `stored_pushdown_test.go`, `model_test.go` (`TestTestViews`), `internal/store/sql_test.go`

**Interfaces:**
- Consumes: `storedRead`, the standard columns.
- Produces: `storedRead(record.SourceOtel, name as string or json)` is `"message", readColumn`. A log's `name` stays `readJSON`.

- [ ] **Step 1: the name.** Failing tests: `TestStoredReadForms` cases for `name` on spans (string → `readColumn`, int → `readJSON`) and on logs (`readJSON`); `name` in the parity test (a value that isn't a string may read NULL, as for `status`); a pushdown test that `name = '…'` on the `spans` view filters the scan's `message` column. Implement in `storedRead`: `relation` already takes the column's name from its first result. Update `TestColumnsView`'s fast list of spans.
- [ ] **Step 2: the views.** `testCaseSelect` reads `"test.case.name"`, `"test.case.result.status"`, `"test.suite.name"`, `"exception.message"`, `"exception.type"` and a span's `message` (its name) as columns. `status_message` stays `loghorn.attr`. The condition stays in the same SELECT as the columns. Both comments say why model columns aren't used there and must now fit the stored ones.
- [ ] **Step 3: the empty result.** An empty `test.case.result.status` is now missing. In `TestTestViews`, logs L and M (TestG, TestH) are no test cases any more: move them to the "no test case" records and take their rows out of the wanted list. Add a span named after its `test.case.name` with an empty result: one case, judged by its status. Change `testViews`' comment and the help topic that describes a test result (`grep -n 'result.status' help_topics.go`) if it says an empty one counts.
- [ ] **Step 4: verify.** `go test ./internal/duckstore/... ./internal/store ./internal/query && go test . -run 'Query|Help|Tests'`. Commit: `feat(duckstore): read a span's name and the test views from stored columns`.

### Task 4: Help and docs

**Files:**
- Modify: `help_topics.go`, `docs/DECISIONS.md`, `CLAUDE.md`; `README.md` only if `TestReadmeUsageMatchesHelp` asks for it
- Test: `TestQueryUsageExamplesRun`, `TestReadmeUsageMatchesHelp`, `TestColumnsView`

Use the repository's `cli-design` skill for the help text.

- [ ] **Step 1: `loghorn help query sql`.** In "Fast columns": the standard OpenTelemetry attributes are fast: name the groups (`http.*`, `url.*`, `server.*`, `db.*`, `messaging.*`, `rpc.*`, `error.type`, `exception.*`, `code.*`, `event.name`, `test.*`, `gen_ai.*`), with "for the exact list" pointing to the `loghorn.columns` query that is there. `name` and `"host.name"` are fast too. The slow examples become the app's own attributes and `start`. Add: `loghorn.attr(attributes, 'http.route')` parses every record's JSON where `"http.route"` doesn't. In the notes on SQL from a page URL, only `"loghorn.run.id"` is still refused for being an identity column.
- [ ] **Step 2: `docs/DECISIONS.md`.** Entry D-081 "Standard OTel attributes are stored as columns too", in the form of D-078: the list and why it is fixed; the JSON copy stays; the value rule and the type-mismatch rule; the metadata cache; an empty test result no longer counts; schema 7 with no migration. Decided by the user: the copy stays, NULL for a wrong type, hot table and archives, no mapping of older names. The rest: Claude. Cost: archives +9.1%, writes about 38% slower. Rejected: per-file columns, VARIANT. Link the RFC.
- [ ] **Step 3: `CLAUDE.md`.** Change only what is now wrong or a trap: in the `relation`/`storedRead` bullet, that a standard column is `standardValue` (the JSON read's value) and that a type mismatch reads the JSON; in the bullet on the locked engine config, that a setting for the read queries needs `SET GLOBAL`. At most six lines more in all.
- [ ] **Step 4: verify.** `go test . -run 'Help|Usage|Readme|Docs|Topic'`, and read `go run . help query sql` once. Commit: `docs: standard OTel attributes are fast columns (D-081)`.

### Task 5: The one-time conversion from schema 6 to 7

Model: opus
Review: full

It is run by hand and deleted in task 6, as `loghorn-migrate-v6` was: see `git show 38cd31a` for its form.

**Files:**
- Create: `cmd/loghorn-migrate-v7/main.go`, `main_test.go`, `internal/duckstore/migrate_v7.go`, `migrate_v7_check.go`, `migrate_v7_test.go`, `internal/duckstore/duckstoretest/v6.go`

**Interfaces:**
- Consumes: `standardField`, `standardValue`, `jsonConv`, `jsonPointer`, `attrIdentitySQL`, `exportParquet`, `compareRows`, `eachRange`, `readArchives`, `fileVersions`, `stampFile`, `kvMetadata`, `kvCommitKey`.
- Produces:
  - `func ConvertV7(from, to string, progress io.Writer) error`
  - `func CheckV7(before, after string, w io.Writer) (ok bool, err error)`
  - `loghorn-migrate-v7 -from DIR -to NEWDIR` and `loghorn-migrate-v7 -check -before DIR -after DIR`; exit 0, 1 (failed) or 2 (usage).
  - `func duckstoretest.WriteV6(dir string, now time.Time) error`: `WriteStore`'s store plus a span and a test log with standard attributes, with the 54 columns dropped (`SELECT * EXCLUDE`, `ALTER TABLE … DROP COLUMN`) and both files stamped 6, commit key kept.

- [ ] **Step 1: failing tests** (`migrate_v7_test.go`): on `WriteV6`'s store, `ConvertV7` then `CheckV7` pass; the new folder opens with `OpenFiles`, and a filter on `"http.route"` finds its span; every file of `from` is byte for byte as it was; the archives keep their names and commit keys; `CheckVersions` passes on the new folder. `ConvertV7` refuses, writing nothing: a `to` that exists and isn't empty, `to` inside `from` or the same, a file not at schema 6, a `commit-*.json` journal, and an unpublished import (`importN`). `CheckV7` fails when, in the copy, a standard column is wrong in one row, an old column changed in one row, a row is missing, or a file is missing.
- [ ] **Step 2: `ConvertV7`.** The caller holds `from`'s lock (`logfile.LockDir`, in `main.go`). Each archive, superseded ones too, goes through `exportParquet` to the same name in `to`, stamped 7. The new columns come from one list extraction per row (`json_extract(attributes, [ptr1, …]) AS js` in an inner SELECT, then `jsonConv("js[i]", standardField(c))`), and `attrIdentitySQL` for the two `Resource` columns: one extraction per path ran out of memory. The DuckDB file is copied with its `.wal`, if any; in the copy a new records table in today's layout is filled the same way, replaces the old one, and is stamped and checkpointed, in one transaction. Other tables stay as they are. Spill goes to `to`. Files get mode 0600. One progress line per file: name, bytes before and after, seconds. On an error, `to` is left and named in the message. At the end it prints how to put the new folder in place with serve stopped. It never does that itself.
- [ ] **Step 3: `CheckV7`.** Per file: same names, versions 6 and 7, same commit key; count, and `bit_xor` of a hash over all 27 old columns, equal. Then, for every row of `after`, each standard column equals `standardValue` computed **in Go** from the row's `attributes` JSON (decoded with `UseNumber`): the conversion is SQL, so the check must not reuse it. Read in ranges (`eachRange`), decode in parallel, and report per column how many are wrong with up to 5 `_id`s. Ends with `Every check passed.`
- [ ] **Step 4: verify.** `go test ./internal/duckstore/... -run V7 && go test ./cmd/loghorn-migrate-v7`. Commit: `feat: one-time conversion of a store from schema 6 to 7, and its check`.
- [ ] **Step 5: run it on the clone.** Build it into the scratchpad. The schema 6 clone is `/private/tmp/claude-501/s/674439312152/scratchpad/base` (leave it unchanged). Convert it to `<scratchpad>/final/data`, which must not exist yet, under `/usr/bin/time -l`, then run the check. Expect about 3 minutes, 13 files and `Every check passed.` Write the time, the peak memory, the sizes and the commit hash of step 4 to `<scratchpad>/final/convert.txt`. Fix what fails, commit, and repeat into a fresh folder. If the clone is missing, report BLOCKED: don't make a new one from the real folder.

### Task 6: Delete the conversion, then measure the final build

Model: opus

**Files:**
- Delete: every file task 5 created
- Modify: `docs/superpowers/specs/2026-12-16-promoted-otel-attributes-rfc.md`

- [ ] **Step 1: delete.** Remove task 5's files and whatever only they used (find it with the `golangci-lint … -E unused` command in `CLAUDE.md`). In the RFC's "The existing store", name the commit that has the converter and the commands to build it from there (`git worktree add --detach <dir> <commit>`, `go build ./cmd/loghorn-migrate-v7`), and say that the author's store is converted only when the user says so, before the branch lands. `go build ./... && go vet ./... && go test ./internal/duckstore/...`. Commit: `Delete the one-time conversion to schema 7`.
- [ ] **Step 2: equality and times.** Build loghorn into the scratchpad from the clean worktree. In `<scratchpad>/scripts` are `serve.sh BIN DIR` (a scratch serve on `DIR/data`), `bench.py DIR BIN RUNS QUERIES OUT` (the CLI queries) and `pages.py DIR RUNS OUT` (the page's requests); `DIR`, `BIN` and `OUT` are names inside the scratchpad, and the serve's output must go to `<DIR>.out`. Run `q.sql` with 7 runs on `final`, then the pages with 7 runs. `diff -r` the query output with `r-base` (main's answers): no difference is allowed. Compare each page answer with `p-base` as JSON, ignoring `to` and float differences under 1e-9 relative. Any other difference is a bug: find it before going on.
- [ ] **Step 3: targets.** Every query and page request under 500 ms, but for the three that the RFC explains: `query_text_attr`, `nonpromoted` and `logs_event`. A query more than 20% slower than the RFC's "all" column, or than main's time where that is lower, is investigated: rerun it alone first, as other work on the machine disturbs the times.
- [ ] **Step 4: the RFC.** Set the status to implemented, put the final build's numbers in the "all" column and in "Storage" where they differ, and say they are the final build's. Run `go test ./internal/duckstore -run xxx -bench 'BenchmarkWrite$' -benchtime 5x` and correct "Writing" the same way. Stop the serve you started. Commit: `docs: promoted attributes RFC, the final build's measurements`.
