# Archive Retention Implementation Plan

> **For agentic workers:** Executed with the `orchestrating-plans` skill: one task-runner subagent per task, each dispatching its own fresh reviewer. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** serve keeps 60 days in DuckDB + Parquet only (no text logs), with per-producer archive files, a weekly merge of small files, and a disk cap that evicts the heaviest producer first, never reading a row twice.

**Architecture:** serve's text logs go; the store is DuckDB's file plus immutable Parquet archives. Every archive change is a *commit* (new files replace old files, recorded in each new file's kv metadata) so a crash at any point recovers to exactly one copy of each row. Export splits a closed day by producer; merge and cap eviction are further commits run from `Engine.archive`.

**Tech Stack:** Go, DuckDB (go-duckdb, cgo), Parquet via DuckDB `COPY`, BurntSushi/toml.

**Spec:** `docs/superpowers/specs/2026-12-05-archive-retention-design.md` — read it first; this plan does not repeat its rules.

## Global Constraints

- Commit straight to `main`, one commit per task, ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- The working tree has the user's unrelated uncommitted changes (`.gitignore`, `README.md`, `images/`, untracked files). Stage only files you changed, by name; never `git add -A`/`.`. **Never stage `README.md`**: write README edits to the working tree and list them in your result; the orchestrator reports them.
- Follow `/Users/jim/code/loghorn/CLAUDE.md` (tests never reach a real serve or data folder: set `LOGHORN_SOCKET`, `LOGHORN_DATA_DIR`, `HOME`; socket dirs under `os.MkdirTemp("/tmp", …)`; binary tests append `noAgent`).
- Another session (`remove-run-id`) is committing to `main` in parallel (query, store/focus, web, dispatch, README). Both sessions share one working tree, so commit only your own files by name; if `git commit` reports conflicts or the build breaks on their changes, stop and report. Task 5 must not commit `internal/web/server.go` until the orchestrator confirms with `remove-run-id`: write the change, then report "web change ready" and stop before committing it.
- `_instances` deletes key on the columns in `internal/duckstore/instances.go` (`app_key`, `service`, `first_id`, `last_id`, `day`); `EnsureInstances` must still be able to rebuild from whatever archive files remain (see `rebuildSource`).
- Defaults: `keep-days` 60, `archive-cap` `"10GiB"`, `HeavyRows` 1,000,000, `MergeBytes` 128 MiB, merge bucket 7 days (`day / 7`).
- Archive names: `records-YYYY-MM-DD.parquet` (legacy, gen 0, shared) and `records-<first>[_<last>][.<producer>].g<gen>.parquet`; producer = 12 lowercase hex of SHA-256(`app_key + "\x00" + service`).
- kv metadata keys: `loghorn.commit` = `{"gen":g,"files":[names],"replaces":[names]}`, `loghorn.producer` = `{"app":…,"service":…}`; the existing schema-version key stays.
- Verification for every task, at the end: `go build ./... && go vet ./... && go test ./...` all pass; and `golangci-lint run --no-config --default=none -E unused --tests=false ./internal/...` prints nothing.

## Review Focus

1. Crash between publishing a commit's files and deleting what they replace (export and merge): a reopen must count each row once — covered by Task 2's hook tests, reused in Tasks 3 and 4.
2. A late row for a day already merged: it must not vanish, nor duplicate the merged rows — Task 4 test `TestMergeLateRowsForMergedDay`.
3. An upgrade on a real data folder holding text logs and a legacy `records-YYYY-MM-DD.parquet` archive: nothing lost, text gone after — Task 1 `TestUpgradeTextMarked`/`Unmarked`, Task 2 `TestLegacyArchiveName`.
4. Cap smaller than one producer's newest file: no eviction loop, one warning — Task 5 `TestCapNothingEvictable`.
5. Expired days inside a merged file straddling the cutoff: never shown — Task 4 `TestExpiryHidesStraddlingMerged`.

---

### Task 1: serve stops writing text logs

Review: full · Model: opus

**Files:**
- Modify: `internal/serve/serve.go` (Start, `logs`/`spans` fields, `logSink`, `spanSink`, `preload` removed, `openStore`), `internal/serve/router.go`, `tag.go`, `adopt.go` (comments, write paths)
- Create: `internal/logfile/lock.go` (`LockDir`)
- Modify: `internal/store/open.go` (drop text import and mark), `internal/duckstore/files.go`, `migrate.go`, `engine.go`
- Create: `internal/store/upgrade_text.go` (the one-time upgrade)
- Modify tests that read the data folder's text: `internal/serve/serve_test.go`, `internal/store/open_test.go`, `internal/duckstore/files_test.go`, `migrate_test.go`, `cmd_run_test.go`, `otel_e2e_test.go`, `agent_test.go`, and any other the build or `grep -rn 'loghorn\.log\|traces\.jsonl\|TakeImported\|MarkComplete\|ClearStale\|ImportedFile'` finds
- Modify: `CLAUDE.md` (startup notes: no text import; `store.Open` = Migrate → OpenFiles → Archive → index), `docs/DECISIONS.md` (entry: text logs removed, why)
- README (working tree only): the data-folder paragraph drops the text files

**Interfaces:**
- Produces: `logfile.LockDir(dir string) (release func() error, err error)` — source-tree check (`*SourceTreeError`), `MkdirAll` 0700, `.gitignore`, the folder lock (`*LockedError`), exactly as `logfile.Open` does before opening a file; `Open` calls it.
- Produces: `store.Open` no longer reads text; the upgrade function `upgradeText(o Options, today int) error` in `upgrade_text.go`, called first in `openWriter`.
- Removes: `duckstore.ImportedFile`, `Imported`, `TakeImported`, `(*Engine).MarkComplete`, `ClearStale`, `store.KeepDays` stays for now (Task 2 replaces it).

- [ ] **Step 1: Failing tests**
  - `internal/serve`: `TestServeWritesNoTextLogs` — start serve on a temp data dir, send one log and one span over OTLP/HTTP, stop; assert no `loghorn.log` / `loghorn.traces.jsonl` exist and a restarted serve's store returns both records.
  - `TestServeLockStillRefusesSecondServe` — second `Start` on the same dir fails with `*logfile.LockedError`.
  - `internal/store`: `TestUpgradeTextMarked` — dir with a marked store holding records A and text files holding A: after `Open`, records = A, no text files, no mark file. `TestUpgradeTextUnmarked` — unmarked store holding a subset, text holding A+B: after `Open`, records = A+B exactly once, no text files. `TestOpenNoTextImport` — a dir with only a store: `Open` leaves its records alone.
  - `internal/duckstore`: the skipped-record warning says `lost`, never `text`.
- [ ] **Step 2: Run** `go test ./internal/serve/ ./internal/store/ ./internal/duckstore/` — the new tests fail.
- [ ] **Step 3: Implement** per spec Part 1. The upgrade keeps the old import code path (moved, not duplicated) in `upgrade_text.go` with a comment that it can be deleted one release later; text file names come from `logfile.LogBase/LogSuffix/SpansBase/SpansSuffix`. `openWriter` becomes: `upgradeText` → `duckstore.Migrate` (always) → `OpenFiles` → `Archive(today)` → `ensureInstances` → `ready`. Memory fallback keeps no preload and logs `DuckDB: …; records are kept in memory for this session only`.
- [ ] **Step 4: Run** the full verification (Global Constraints). All pass.
- [ ] **Step 5: Commit** `feat: serve keeps records in DuckDB and Parquet only; text logs removed`

---

### Task 2: config, archive names, commits and recovery, expiry

Review: full · Model: opus

**Files:**
- Modify: `internal/config/config.go` (`ServeConfig.KeepDays int` `toml:"keep-days,omitzero"`, `ArchiveCap string` `toml:"archive-cap,omitempty"`, `ParseSize(string) (int64, error)`, `(ServeConfig) Retention() (keepDays int, capBytes int64)` with defaults, validation in `validate`)
- Modify: `internal/store/open.go` (`Options.KeepDays int`, `Options.ArchiveCap int64`; `store.KeepDays` removed), `internal/serve/serve.go` (pass them)
- Modify: `internal/duckstore/files.go` (`FileOptions{Dir; KeepDays int; ArchiveCap int64; HeavyRows int; MergeBytes int64; RunAttrs}`)
- Create: `internal/duckstore/commit.go` (names, commit, recovery)
- Modify: `internal/duckstore/archive.go` (`archiveFile`, `listArchives`, `archiveDay` uses `commit`, `expireArchives`, `archiveSelects` cutoff), `version.go` (`storedFiles` over the new names)
- Tests: `internal/config/config_test.go`, `internal/duckstore/commit_test.go`, `archive_test.go`

**Interfaces:**
- Produces in `duckstore`:
  - `type archiveFile struct { first, last int; producer string; gen int; path string; bytes int64 }`
  - `func archiveName(first, last int, producer string, gen int) string`
  - `func parseArchiveName(name string) (first, last int, producer string, gen int, ok bool)` — legacy names give gen 0, producer "".
  - `func producerKey(app, service string) string` (12 hex)
  - `type commitMeta struct { Gen int `json:"gen"`; Files []string `json:"files"`; Replaces []string `json:"replaces"` }`
  - `type newFile struct { name, src string; producer *producerID }` where `type producerID struct{ App, Service string }` and `src` is the SELECT whose rows the file holds
  - `func (e *Engine) commit(out []newFile, replaces []archiveFile, hotLo, hotHi int64) error` — the spec's steps 1–4 (writer, `wmu` held). `hotLo == hotHi` means no hot rows to delete. Each output is deduped by `_id` and validated; `count(*) = count(DISTINCT _id)` checked over all outputs together; the union of outputs is compared to the union of sources with `compareRows`.
  - `func (e *Engine) nextGen() int`
  - `func recoverCommits(dir string, files []archiveFile) ([]archiveFile, error)` — called by `listArchives` on the writer.
  - Test hook fields on `Engine`: `stopCommitAfter int` (1 = after the first rename, 2 = after all renames, 3 = after the view swap; the commit returns `errStopped` there).
- Consumes: `compareRows`, `syncFile`, `kvMetadata` (extend it to take extra key/values).

- [ ] **Step 1: Failing tests**
  - config: `TestServeRetentionDefaults` (60, 10 GiB), `TestParseSize` (`"0"`→0, `"512MiB"`→512<<20, `"10GiB"`, `"1TiB"`, `"100"`→100; `"10GB"`, `"-1"`, `"x"` → error), `TestValidateKeepDays` (0 ok, 3651 → error naming `serve.keep-days`).
  - `TestArchiveNameRoundTrip` for one-day, range, producer, and the legacy name.
  - `TestCommitCrashAfterFirstRename` / `AfterAllRenames` / `AfterSwap`: archive a day with `stopCommitAfter` = 1, 2, 3; close; reopen; assert the view's `count(*)`, `sum(_id)`, `bit_xor(hash(_raw))` equal the original rows', and the archive dir holds only one generation's files for the day.
  - `TestCommitRefusesDuplicateIds`: an export source holding one `_id` twice publishes one row for it.
  - `TestLegacyArchiveName`: a dir holding `records-2026-12-02.parquet` opens, reads it, and a re-export of that day replaces it with a `.g<N>` file.
  - `TestExpiryKeepsDays`: with `KeepDays: 60`, a 59-day-old file stays, a 61-day-old one goes.
- [ ] **Step 2: Run** `go test ./internal/config/ ./internal/duckstore/` — new tests fail.
- [ ] **Step 3: Implement.** `archiveDay` becomes one commit: source = hot rows of the day ∪ rows of the day's existing single-day files whose `_id` isn't hot; one shared output (the producer split is Task 3); R = those files. Expiry = commit with no outputs. `archiveSelects` adds `WHERE _id >= cutoff << 32` when any file has `first < cutoff`.
- [ ] **Step 4: Run** the full verification. All pass.
- [ ] **Step 5: Commit** `feat(duckstore): archive commits with crash recovery, keep-days and archive-cap settings`

---

### Task 3: export splits a day by producer

Review: full · Model: sonnet

**Files:**
- Modify: `internal/duckstore/archive.go` (`archiveDay`)
- Tests: `internal/duckstore/archive_test.go`

**Interfaces:**
- Consumes: `commit`, `newFile`, `producerID`, `archiveName`, `FileOptions.HeavyRows` (0 → 1,000,000).
- Produces: producer files carry `loghorn.producer`; `archiveFile.producer` set from the name.

- [ ] **Step 1: Failing tests** (`HeavyRows: 10`)
  - `TestExportSplitsHeavyProducer`: 25 rows app `a`/service `x`, 5 rows `a`/`y`, 3 rows `b`/no service: one producer file for `a/x` (25 rows, kv `{"app":"a","service":"x"}`), one shared file (8 rows); view totals = 33.
  - `TestReExportReplacesSplit`: after the export, 4 late rows for `a/y` (append with ids of that day directly under `wmu`); re-archive: exactly one generation of files for the day remains, view count 37, no `_id` twice.
  - `TestExportCrashKeepsOneCopy`: `stopCommitAfter: 1` with two outputs; reopen; counts exact.
- [ ] **Step 2: Run** `go test ./internal/duckstore/ -run 'Export|ReExport'` — fail.
- [ ] **Step 3: Implement** the split query from spec Part 2 (`GROUP BY _app_key, coalesce("service.name", '')`), one `newFile` per heavy producer, one shared for the rest (omitted when empty), one commit.
- [ ] **Step 4: Run** the full verification.
- [ ] **Step 5: Commit** `feat(duckstore): a day's archive splits off producers with over HeavyRows rows`

---

### Task 4: merge small shared files

Review: full · Model: sonnet

**Files:**
- Create: `internal/duckstore/merge.go` (`func (e *Engine) mergeArchives(today int) error`, called from `archive()` after expiry)
- Tests: `internal/duckstore/merge_test.go`

**Interfaces:**
- Consumes: `commit`, `hotDays`, `archiveFile.bytes`, `FileOptions.MergeBytes` (0 → 128 MiB).

- [ ] **Step 1: Failing tests**
  - `TestMergeWeek`: 7 shared single-day files in one bucket (days `7k … 7k+6`, all ≤ today−2) → one file `records-<first>_<last>.g<N>.parquet`; totals unchanged.
  - `TestMergeRespectsBucket`: days spanning two buckets → two files.
  - `TestMergeSkipsHotAndYesterday`: a day with hot rows and yesterday's file stay single.
  - `TestMergeRespectsBytes`: `MergeBytes` smaller than two files → those two not merged.
  - `TestMergeLeavesProducerFiles`.
  - `TestMergeLateRowsForMergedDay`: late rows for a merged day are exported to a single-day file; view count exact; the next merge folds it in; still exact.
  - `TestMergeCrashKeepsOneCopy`: `stopCommitAfter` 1 and 2; reopen; exact.
  - `TestExpiryHidesStraddlingMerged`: a merged file whose first days are past `KeepDays` stays on disk but its expired rows are not in `all_records`.
- [ ] **Step 2: Run** `go test ./internal/duckstore/ -run 'Merge|Straddling'` — fail.
- [ ] **Step 3: Implement** per spec Part 3.
- [ ] **Step 4: Run** the full verification.
- [ ] **Step 5: Commit** `feat(duckstore): merge small archive files into weekly files`

---

### Task 5: cap eviction, usage report, docs

Review: full · Model: opus

**Files:**
- Create: `internal/duckstore/cap.go` (`func (e *Engine) enforceCap() error` from `archive()` after merge; `func (e *Engine) ArchiveUsage() Usage`; types `Usage`, `ProducerUsage` exactly as in the spec)
- Modify: `internal/store` (pass-through `func (s *Store) ArchiveUsage() (duckstore.Usage, bool)`; false for a memory store)
- Modify: `internal/web/server.go` (`GET /api/storage` → JSON of `Usage`; 404 when the store has none), `cmd_status.go` (prints the storage lines when serve is up)
- Tests: `internal/duckstore/cap_test.go`, `internal/web` handler test (via `httptest.NewServer`), `cmd_status_test.go`
- Docs: `docs/DECISIONS.md` (retention entry); README (working tree only): `[serve] keep-days`, `archive-cap`, how eviction picks

**Interfaces:**
- Consumes: `commit` (no outputs, R = the evicted file), `archiveFile.producer/bytes`, `FileOptions.ArchiveCap`, `warnOnce`/`warnKeyed`.
- Produces: `Usage`, `ProducerUsage`, `Engine.ArchiveUsage`, `/api/storage`; `status` lines `storage: <bytes> of <cap>, <keep> days` (`no cap` when 0) and `  <app>/<service>: since YYYY-MM-DD (cap)` per capped producer.

- [ ] **Step 1: Failing tests** (`HeavyRows` small, file sizes from the real files)
  - `TestCapEvictsHeaviestProducer`: producers `a` (10× rows) and `b` over 4 days, cap below the total: only `a`'s oldest files go, `b` keeps all 4 days, `a` keeps its newest.
  - `TestCapFallsBackToSharedByAge`: no producer files; oldest shared file goes, newest stays.
  - `TestCapNothingEvictable`: cap smaller than the newest files: no file deleted, exactly one warning containing `archive-cap`, a second `archive()` doesn't warn again.
  - `TestCapDropsInstancesOfEvicted`: `_instances` rows of the evicted producer-day go; another producer's stay.
  - `TestArchiveUsage`: bytes, cap, keep days, producers by bytes descending, `Capped` set after an eviction.
  - web: `TestStorageEndpoint` returns the JSON; status: `TestStatusPrintsStorage` against a fake socket server answering `/api/session` and `/api/storage`.
- [ ] **Step 2: Run** `go test ./internal/duckstore/ ./internal/web/ . -run 'Cap|Usage|Storage'` — fail.
- [ ] **Step 3: Implement** per spec Part 4.
- [ ] **Step 4: Run** the full verification.
- [ ] **Step 5: Commit** `feat: archive-cap evicts the heaviest producer's oldest files; storage in status`
