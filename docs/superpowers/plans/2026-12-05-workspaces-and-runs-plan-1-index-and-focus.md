# Workspaces and runs, plan 1: identity, the instance index and the focus — Implementation Plan

> **For agentic workers:** executed with the orchestrating-plans skill; one runner per task. Steps use checkbox (`- [ ]`) syntax.

**Goal:** Records carry host and git identity; a small index `_instances` (one row per process, per launch, and per day-group of identity-less records) is kept beside the records; a request may carry a **focus** (`{app, constraints, run, at}`) that the server resolves through the index to the records it selects, in queries, favorite counts, the aggregate view and generated SQL.

**Architecture:** `run` and serve stamp `host.name` and `vcs.*` at ingest. The writer upserts `_instances` in the same transaction as each batch (Go assigns each record its instance); `store.Open` rebuilds it in one SQL pass when it is missing or the per-app `runs.toml` changed. `internal/query` holds the focus value, focus rules, and the pure resolution (lanes, This run) from index rows to a `Resolved`, which renders as a SQL condition over `all_records` (parameters) or over the model views (literals). The store resolves, then passes the condition into the relation every query reads. Requests **without** a focus keep today's behaviour in this plan; plan 2 makes the workspace the default, adds the API and page, and retires `this-run`.

**Tech Stack:** Go (cgo, DuckDB via duckdb-go), OTLP protobuf, TOML (BurntSushi).

**Spec:** `docs/superpowers/specs/2026-12-04-workspaces-and-runs-design.md` — this plan covers "Where identity comes from", §1, §2, §3, §4's focus value and `FocusRule`, §6 (`loghorn.instances`, `-focus`, generated SQL), §8. Plan 2 (`2026-12-05-workspaces-and-runs-plan-2-page-and-cli.md`) covers §4's page and `ui`/`here`/`query` in a repo, §5's endpoints, the default focus, and removing `this-run`.

## Global Constraints

- Commit straight to main (no branch); one or more commits per task; every commit passes `go build ./... && go vet ./... && go test ./...`. Stage only the task's files: the working tree has unrelated changes.
- loghorn is public: no private app names, paths, attributes or run ids anywhere. Examples: `shop`, `shop-api`, `myapp`, `laptop`, `git@github.com:me/shop.git`, `fix-bids`, `acme.run.id`.
- Tests never reach a real serve, data folder or config: set `LOGHORN_SOCKET`, `LOGHORN_DATA_DIR` and `HOME` (or `XDG_CONFIG_HOME`) to temp dirs; sockets under `os.MkdirTemp("/tmp", …)`; binary tests append `noAgent` (`loghornCmd`, `newServeEnv` do).
- Handler tests use `httptest.NewServer`; number values in test records are `json.Number`.
- The writer state (`Engine` fields documented as writer state, including the new indexer) is touched only under `e.wmu`. `Engine.warned` is writer-only: from store code use `Engine.Warn`.
- DuckDB config is locked in `harden()`: no `SET` after it, in code or tests. Unset `AI_AGENT` for any `duckdb` CLI process a test runs.
- A DuckDB decimal literal is DECIMAL: cast to DOUBLE where SQL must match Go floats. Put a cheap test on a raw value before an expensive expression (`durationSQL` pattern).
- `"commit"` is a SQL keyword: always quote the index column.
- Constants (one place each): `QuietAfter = time.Hour` (lane drops out of This run), `PidGap = 30*time.Minute` (pid reuse), `ActiveWithin = 5*time.Minute` (active marker, used in plan 2).
- Identity attributes are read **resource first**: `otel.resource.<attr>`, else `<attr>`, as `record.PromotedOf` does.

## Calls made in this plan (Jim may correct)

1. **Run key** = the instance row's `key`, or `run:<value>` when it has a `run_value`. The prefix keeps a run-attribute value from colliding with `this`, `all` or an instance id.
2. **Focus JSON has no `app`**: the app comes from the request (`q.app`, `?app=`). A NULL constraint is JSON `null`, and an empty value in URL parameters and `-focus` (`branch=`).
3. **Untimed records** (NULL `_time`) are outside every focused selection (the focus window excludes them), as they are outside any range with a From. Only "no focus" (or no constraints with `run=all`) sees them.
4. **This run with no runs**: when the matching rows hold no instance, pid or launch row (only identity-less groups, e.g. `loghorn open` of a file), This run selects every matching group row. Otherwise an imported file's default view would be empty.
5. **Index per part.** Like `_fields`, `_instances` exists in the memory catalog and the file. The view `memory.main.all_instances` merges both by `(kind, key)`, so a session that fell back to memory mid-way still resolves.
6. **Two builders, one meaning.** Live maintenance is Go (`indexer.assign`); the rebuild is one SQL statement. A parity test pins them to the same rows. The group key is `'group:' || md5(...)`, computed identically in both.
7. **A failed rebuild warns and leaves the fingerprint unset** (the next start retries); it does not fail serve's start.
8. **Captured lines carry identity as top-level fields**: JSON lines through `tagRecord`, plain-text lines through the recorder (as the run id is today). A plain-text line re-imported from text after the DuckDB file was lost loses them, as it loses its run id today, and becomes part of a group.
9. **Model views gain identity columns**, always present and read resource first: `"service.name"`, `"service.instance.id"`, `"process.pid"`, `"deployment.environment.name"`, `"host.name"`, `"vcs.repository.url.full"`, `"vcs.ref.head.name"`, `"vcs.ref.head.revision"`, `"loghorn.run.id"`. Generated SQL needs them to express a resolved focus. An inferred field with one of these paths is that column.
10. **`favorites."<id>"` views don't exist yet** (schema-v2 plan 3). `query -h`'s join example uses `spans`; the favorites example comes with plan 3.
11. **No focus = no filter in this plan** (today's behaviour), and `this-run` stays. Plan 1 ships with the page unchanged.

## Review Focus

1. **A batch that fails and is retried** (memory fallback, `writeRows` row by row, a rolled-back transaction). The index counts each stored record exactly once, and the pid sessions are not advanced by a rolled-back batch. Tests: task 3 `TestInstancesRollback`, `TestInstancesAcrossParts`.
2. **Pid reuse and pre-fork workers.** Interleaved pids of one server stay one instance each. The same pid after more than 30 minutes of silence is a new instance, after 29 minutes the same one, and across a serve restart (the session cache empty) too. Tests: task 3 `TestPidInstances`, `TestPidInstanceAfterRestart`.
3. **Rebuild versus live.** The same records written live and then rebuilt give identical `_instances` rows, including NULL facets, NULL times and a run attribute. Test: task 4 `TestRebuildMatchesLive`.
4. **Imported or identity-less data.** A focus with `run=this` over an app whose records have no instance, pid or launch id still shows them. Groups split by UTC day and facets, and are selectable by `env`. Tests: task 5 `TestResolveThisRunOnlyGroups`, task 6 `TestQueryFocusGroups`.
5. **The user already sets identity**: `OTEL_RESOURCE_ATTRIBUTES` with `host.name` or `vcs.ref.head.name`, or a repo URL with `,` or `=`. `run` keeps the user's values and encodes its own so the SDK reads them back intact. Tests: task 1 `TestChildEnvIdentity`.

---

### Task 1: Identity at ingest

**Files:**
- Create: `internal/record/identity.go`, `workspace.go` (package main), `workspace_test.go`
- Modify: `internal/otlp/env.go` (`ChildEnv`), `internal/otlp/runscope.go` (`RunLine.Attrs`), `internal/otlp/receiver.go`, `internal/otlp/grpc.go` (host fill), `internal/shipper/shipper.go` (`Resource.Attrs`), `internal/incoming/incoming.go` (`Meta.Attrs`), `internal/recorder/recorder.go` (`Options.Attrs`), `internal/serve/tag.go`, `internal/serve/router.go`, `internal/serve/adopt.go`, `internal/serve/serve.go` (`Options.Host`), `cmd_run.go` (`connectServe`, `connectIncoming`)
- Test: `internal/record/identity_test.go`, `internal/otlp/env_test.go`, `internal/otlp/receiver_test.go`, `internal/otlp/grpc_test.go`, `internal/serve/serve_test.go`, `internal/recorder/recorder_test.go`, `internal/incoming/incoming_test.go`, `cmd_run_serve_test.go`

**Interfaces:**
- Produces:
  - `record`: `const AttrHost = "host.name"`, `AttrRepo = "vcs.repository.url.full"`, `AttrBranch = "vcs.ref.head.name"`, `AttrCommit = "vcs.ref.head.revision"`. `func Identity(fields map[string]any, attr string) string`: the string at `otel.resource.<attr>`, else at `<attr>`, else "".
  - `type otlp.ResourceAttr struct{ Key, Value string }`.
  - `func otlp.ChildEnv(environ []string, endpoint, runID string, attrs []ResourceAttr, grpc bool) []string`: as today, and it appends each attr to `OTEL_RESOURCE_ATTRIBUTES` after `loghorn.run.id`, unless the user's value already has that key. Values are percent-encoded for `%`, `,`, `=` and bytes outside `0x21`–`0x7E` (the W3C baggage form SDKs decode).
  - `func (r *otlp.Receiver) SetHost(host string)`: from then on every logs and traces request, over HTTP and gRPC, gets `host.name = host` on each Resource that has no `host.name`. This happens before `SplitRunLines` and the mapping.
  - `otlp.RunLine.Attrs map[string]string`: the run resource's other string attributes (all but service.name, loghorn.run.id and loghorn.input).
  - `shipper.Resource.Attrs []otlp.ResourceAttr`, sent as resource attributes. `incoming.Meta.Attrs map[string]string` `json:"attrs,omitempty"`.
  - `recorder.Options.Attrs map[string]string`: set as fields on a stored **plain-text** record that lacks them (beside the existing `RunID` rule).
  - `serve.tagRecord(rec []byte, service, runID string, attrs map[string]string) []byte` and `taggedSink(sink, service, runID, attrs)`: a JSON record gains each attr as a top-level field unless it has that key or `otel.resource.<key>`.
  - `serve.Options.Host string` (empty: `os.Hostname()`), passed to `Receiver.SetHost`.
  - package main: `type gitInfo struct{ Root, Repo, Branch, Commit string }`. `func readGit(dir string) (gitInfo, bool)` runs `git -C dir` with `rev-parse --show-toplevel`, `remote get-url origin`, `branch --show-current` and `rev-parse HEAD`, keeping a field empty when its command fails or prints nothing. It is false outside a work tree or without git. `func runIdentity(environ []string, host string, g gitInfo, inGit bool) []otlp.ResourceAttr`: `host.name`, then `vcs.repository.url.full`, `vcs.ref.head.name` and `vcs.ref.head.revision` when non-empty (a detached HEAD has no branch), then `service.namespace` when the child's `OTEL_RESOURCE_ATTRIBUTES` sets it (last entry wins). The result goes to `ChildEnv`, `shipper.Resource.Attrs` and `incoming.Meta.Attrs`.

- [ ] **Step 1: Write failing tests**
  - `TestIdentityResourceFirst`: `{"otel.resource.host.name":"a","host.name":"b"}` → `"a"`; only `host.name` → `"b"`; a non-string → `""`.
  - `TestChildEnvIdentity`: attrs `host.name=laptop`, `vcs.repository.url.full=git@github.com:me/a,b.git`, `vcs.ref.head.name=fix=1` give `OTEL_RESOURCE_ATTRIBUTES=loghorn.run.id=<id>,host.name=laptop,vcs.repository.url.full=git@github.com:me/a%2Cb.git,vcs.ref.head.name=fix%3D1`. With the user's `OTEL_RESOURCE_ATTRIBUTES=host.name=box,service.namespace=shop`, the user's `host.name` is kept and loghorn's is not added.
  - `TestReceiverFillsHost` (HTTP JSON, HTTP protobuf, gRPC): a log and a span from a resource without `host.name` are stored with `otel.resource.host.name = "h1"`, and one with `host.name = "other"` keeps it.
  - `TestRunLineAttrs`: a `loghorn.run` scope with resource `host.name`, `vcs.ref.head.name` gives `RunLine.Attrs` with both.
  - `TestTagRecordAttrs`: `{"msg":"x"}` gains `"host.name":"laptop"`. `{"otel.resource":{"host.name":"box"}}` and `{"host.name":"box"}` keep `box`. Non-JSON is unchanged.
  - `TestRecorderAttrsPlainText`: a plain-text line through a recorder with `Attrs{"host.name":"laptop"}` is stored with field `host.name = laptop`. A JSON line is left to `tagRecord`.
  - `TestReadGit` (temp repos via `git init`, skip when git is missing): main checkout with `origin` → all four fields; no `origin` → `Repo == ""`; `git worktree add` (`.git` is a file) → that worktree's branch and root; detached HEAD → `Branch == ""`, `Commit` set; a plain temp dir → false.
  - `TestRunStampsIdentity` (`cmd_run_serve_test`, binary with `noAgent`, in a temp git repo on branch `fix-bids`): the child (a test helper that prints its `OTEL_RESOURCE_ATTRIBUTES` and one JSON line) sees `vcs.ref.head.name=fix-bids` and `host.name`. The stored captured line has `host.name` and `vcs.ref.head.name` fields.
  - `TestAdoptKeepsAttrs`: an incoming folder whose `meta.json` has `attrs` → adopted lines carry them. An old `meta.json` without `attrs` still adopts.

- [ ] **Step 2: Run** `go test ./internal/record/ ./internal/otlp/ ./internal/serve/ ./internal/recorder/ ./internal/incoming/ . -run 'Identity|ChildEnv|FillsHost|RunLineAttrs|TagRecord|RecorderAttrs|ReadGit|StampsIdentity|AdoptKeepsAttrs' -count=1` → FAIL.

- [ ] **Step 3: Implement.** The host fill edits the decoded request's `Resource.Attributes` in place, in one helper shared by the HTTP and gRPC paths. `cmd_run.go` computes `runIdentity` once, before launching the child (CLAUDE.md startup ordering), with `os.Hostname()` and `readGit(cwd)`.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` → PASS.

- [ ] **Step 5: Commit** `feat: stamp host and git identity on run's child, its captured lines and OTLP that lacks a host`

---

### Task 2: Captured lines join the child's app and service

**Files:**
- Modify: `internal/serve/router.go`, `internal/serve/serve.go` (spans pass the router), `internal/recorder/recorder.go`
- Test: `internal/serve/serve_test.go`, `internal/recorder/recorder_test.go`

**Interfaces:**
- Consumes: task 1's `RunLine.Attrs`, `tagRecord(…, attrs)`, `recorder.Options.Attrs`.
- Produces:
  - `func (r *recorder.Recorder) SetIdentity(app string, attrs map[string]string)`: under the recorder's lock; records stored after it use `app` as `App` and `attrs` as `Attrs`.
  - `func (r *router) otlpSpan(line []byte)` and the extended `otlpLog`. From a line that carries `loghorn.run.id`, the router learns that run's `service.name` (top-level) and `service.namespace` (`otel.resource` → `service.namespace`), once, from the first such line. The run's later captured lines are tagged with the learned `service.name`, plus `service.namespace` when there is one, and stored under app = namespace, else service. A run not yet seen keeps what it learned in a map beside `marked`, evicted the same way.
  - serve wires spans as `func(l []byte) { s.router.otlpSpan(l); s.spanFn(l) }`.

- [ ] **Step 1: Write failing tests** (`serve_test`, through the receiver, as the existing dedupe tests do)
  - `TestRunLinesJoinChildApp`: a plain-text run line from run `R` with service `shop-npm` is stored under app `shop-npm`. Then an OTLP log with `loghorn.run.id=R`, `service.name=shop-api` and resource `service.namespace=shop` arrives. The next plain-text line and the next JSON line of `R` are stored with `_app_key = shop` and `"service.name" = shop-api`. The earlier line is unchanged.
  - `TestRunLinesJoinChildAppFromSpan`: the same, with the first OTLP being a span.
  - `TestRunLinesJoinBeforeFirstLine`: OTLP for `R` arrives before any line of `R`. `R`'s first line already joins.
  - `TestRunLinesKeepOwnName`: a run whose child sends no OTLP keeps `runService`'s name.

- [ ] **Step 2: Run** `go test ./internal/serve/ -run 'JoinChild|JoinBefore|KeepOwnName' -count=1` → FAIL.

- [ ] **Step 3: Implement.** Learning needs only `encoding/json` on the mapped line's two keys; the dedupe (`MarkOTLP`) is unchanged.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` → PASS.

- [ ] **Step 5: Commit** `feat(serve): a run's captured lines take its child's app and service from the child's first OTLP`

---

### Task 3: The `_instances` index, maintained by the writer

**Review: full** (new table, the writer's transaction, data deletion at expiry). **Model: opus.**

**Files:**
- Create: `internal/duckstore/instances.go`, `internal/duckstore/instances_test.go`
- Modify: `internal/duckstore/tables.go` (DDL, `part.instancesRef`, `all_instances` in `rebuildViews`), `internal/duckstore/engine.go` (memory part DDL, indexer field), `internal/duckstore/files.go` (`createTables`, `FileOptions.RunAttrs`), `internal/duckstore/writer.go` (`writeTx`), `internal/duckstore/archive.go` (`expireArchives`), `internal/record/identity.go` (index kind constants), `CLAUDE.md`

**Interfaces:**
- Consumes: task 1's `record.Identity` and `Attr*` constants; `record.PromotedOf`; `record.RunIDField`.
- Produces:
  - `record.IndexInstance = "instance"`, `IndexPid = "pid"`, `IndexLaunch = "launch"`, `IndexGroup = "group"`.
  - Table `<catalog>.main._instances` in every part, created with `records` and `_fields`:
    `kind VARCHAR, key VARCHAR, app_key VARCHAR, host VARCHAR, repo VARCHAR, branch VARCHAR, env VARCHAR, service VARCHAR, "commit" VARCHAR, pid BIGINT, run_value VARCHAR, day INTEGER, first_time TIMESTAMP_NS, last_time TIMESTAMP_NS, first_id BIGINT, last_id BIGINT, n BIGINT, PRIMARY KEY (kind, key)`.
    It is not a schema version change: an older file gets the table at its next open, and task 4 fills it.
  - View `memory.main.all_instances`: the same columns, one row per `(kind, key)` across parts. Bounds are min/max, `n` is a sum, and the other columns are the first non-NULL value.
  - `const PidGap = 30 * time.Minute`.
  - `func GroupKey(app string, host, repo, branch, env, service, commit *string, day *int) string` = `"group:"` + lower-hex md5 of the fields joined by `"\x1f"`, NULL written as `"\x00"`, `day` in decimal.
  - Per record, kind and key, first match wins:
    1. `"service.instance.id"` (`PromotedOf`) → `instance`, key = the id.
    2. `process.pid` → `pid`. The session key is `(app, host, service, pid)`. A record joins the open session unless its `_time` is more than `PidGap` after the session's `last_time`; then a new session starts. key = `pid:<host>:<service>:<pid>:<first _id>`, NULL as empty. A record with no time joins the open session (or starts one).
    3. `loghorn.run.id` (resource first) → `launch`, key = `launch:<id>`.
    4. else `group`, key = `GroupKey(...)`, `day` = UTC day number of `_time` (`unix/86400`), NULL for a record with no time.
  - Facets: `host`, `repo`, `branch`, `commit` = `record.Identity` of the `Attr*`. `env`, `service` = `PromotedOf`. `pid` for pid rows. `run_value` = `Identity(fields, runAttrs[app])` when the app has a run attribute, never for groups. A row keeps the first non-NULL value of each facet (an instance's `commit` is its first record's).
  - `type indexer struct` (writer state, under `wmu`) with `func (x *indexer) assign(recs []record.Record) (rows []instRow, commit func())`. `assign` aggregates a batch to one row per key without changing the session cache; `commit` applies the batch's pid sessions to the cache. A cache miss loads the session's latest row from `all_instances` (`kind='pid'`, same app, host, service and pid; latest `last_time`), so sessions continue across serve restarts.
  - `writeTx` upserts `rows` into `p`'s `_instances` after `saveTallies`, inside the same transaction (`INSERT … ON CONFLICT (kind, key) DO UPDATE` extending the bounds, adding `n`, `coalesce`-ing the facets), and calls `commit()` only after `COMMIT` succeeds.
  - `func (e *Engine) SetRunAttrs(m map[string]string)` (takes `wmu`) and `FileOptions.RunAttrs map[string]string`, read by the indexer.
  - `expireArchives` also deletes from each writable file part's `_instances` the rows whose `last_id < cutoff<<32` (record ids carry their arrival day in the high 32 bits).

- [ ] **Step 1: Write failing tests** (`instances_test.go`, on `OpenMemory`, `OpenFiles` in a temp dir and the existing `failWrites`/`rejectRow` hooks; records built as the existing duckstore tests do)
  - `TestInstanceRows`: two spans with `otel.resource.service.instance.id=A` and one with `B` → two `instance` rows. Each has `n`, `first_id`/`last_id`, `first_time`/`last_time` and facets `host`, `repo`, `branch`, `env`, `service`, `commit` from the resource attributes.
  - `TestPidInstances`: pids 101 and 102 interleaved over 10 minutes → two rows. Pid 101 again 29 minutes after its last record → the same row. Then again 31 minutes later → a new row whose key ends `:<its first _id>`.
  - `TestPidInstanceAfterRestart`: write pid 101, close and reopen the files engine, write pid 101 ten minutes later → still one row.
  - `TestLaunchAndGroupRows`: a plain-text record with `loghorn.run.id=R` → `launch:R`. Two records with no identity, same facets, on two UTC days → two `group` rows whose keys equal `GroupKey(...)` and whose `day` differ. An `env=staging` one is a third group.
  - `TestInstancesNullTime`: a record with no `_time` counts in `n`, leaves `first_time`/`last_time` NULL when it is the only one, and doesn't erase the bounds of a row that has them.
  - `TestRunValue`: `SetRunAttrs({"shop": "acme.run.id"})`; two instances with `otel.resource.acme.run.id=S1` → both rows have `run_value = S1`. Another app has none.
  - `TestInstancesRollback`: a batch whose second record `rejectRow` refuses. The stored records' rows count exactly the stored records, and a pid whose only record was refused has no session afterwards (the next record of that pid starts at its own `_id`).
  - `TestInstancesAcrossParts`: with `failWrites` set after a first batch, later batches go to memory. `all_instances` gives one row for the instance with `n` = all its records and bounds over both parts.
  - `TestExpireDeletesInstances`: rows whose `last_id` is below the cutoff go when archives expire; a row that spans the cutoff stays.

- [ ] **Step 2: Run** `go test ./internal/duckstore/ -run 'Instance|Pid|LaunchAndGroup|RunValue|Expire' -count=1` → FAIL.

- [ ] **Step 3: Implement** as in Interfaces. Pre-aggregate in Go so each batch upserts at most one row per key, in multi-row `INSERT`s of ≤500 rows (as `insertTallies` does).

- [ ] **Step 4: Run** `go test ./... && go vet ./...` → PASS. Run `go test ./internal/duckstore/ -run XXX -bench 'Write' -benchtime 3x` before and after. The write benchmark may slow by at most 15%; report both numbers in the commit body.

- [ ] **Step 5: Add to CLAUDE.md** (DuckDB section): "`_instances` (one row per instance, pid session, launch and per-day group) is upserted in `writeTx`, in the batch's transaction. The pid-session cache in `indexer` is writer state under `wmu`, and changes only after `COMMIT` (`assign` → `commit`)."

- [ ] **Step 6: Commit** `feat(duckstore): an _instances index of processes, launches and identity-less groups, kept by the writer`

---

### Task 4: Rebuilding the index; `runs.toml`

**Review: full** (rewrites a table at startup; startup ordering).

**Files:**
- Create: `internal/duckstore/instances_rebuild.go`, `internal/svcconf/runs.go`, `internal/svcconf/runs_test.go`
- Modify: `internal/duckstore/files.go` (fingerprint stamp in `createTables`; remember a missing `_instances` at attach), `internal/store/open.go` (`Options.RunAttrs`, call after `Archive`), `internal/serve/serve.go` (`openStore` reads `runs.toml`; the memory fallback calls `SetRunAttrs`), `internal/duckstore/bench_test.go`
- Test: `internal/duckstore/instances_test.go`, `internal/store/open_test.go`, `internal/serve/serve_test.go`

**Interfaces:**
- Consumes: task 3's table, `GroupKey`, `PidGap`, `indexer`.
- Produces:
  - `func svcconf.RunAttributes(base string) (map[string]string, []error)`: reads every `<base>/services/<escaped>/runs.toml`, keyed by `UnescapeKey(<escaped>)`, with value `run_attribute` (TOML `run_attribute = "acme.run.id"`). Empty values are left out. A file that doesn't parse is skipped with its error returned.
  - `_meta` key `instances_config` = `instancesConfig(runAttrs)`: `"instances 1"` followed by `"\n<app>=<attr>"` per app, sorted. The `1` is bumped whenever the index's meaning changes.
  - `func (e *Engine) EnsureInstances(progress io.Writer) error`, under `wmu`. If the file's `_instances` was missing at attach, or `instances_config` differs from the current value, it runs in one transaction: `DELETE FROM` the file's `_instances`, one `INSERT … SELECT` over `memory.main.all_records`, then stamp `instances_config`. It writes `loghorn: indexing runs in <n> records…` and `loghorn: indexed runs in <duration>` to `progress` (nil: silent). A new file (its `records` table created at this open) is stamped at creation and never rebuilt.
  - The rebuild SQL gives the same rows as `indexer.assign`. Facets are read resource first (`coalesce(json_extract_string(attributes, '/otel.resource.<attr>'), json_extract_string(attributes, '/<attr>'))`). Pid sessions use `lag(_time) OVER (PARTITION BY _app_key, host, "service.name", "process.pid" ORDER BY _time, _id)`, with a new session when the gap is over `PidGap` and a session key from the session's `min(_id)`. The group key is `'group:' || md5(concat_ws(chr(31), …))` with `chr(0)` for NULL.
  - `store.Options.RunAttrs map[string]string`, passed to `duckstore.FileOptions.RunAttrs`. `openWriter` calls `e.EnsureInstances(o.Progress)` after `e.Archive(today)` in both branches. An error is warned (`loghorn: indexing runs failed (<first line>); focus filters may miss records until the next start retries`) with the stamp left unset. The open still succeeds.

- [ ] **Step 1: Write failing tests**
  - `TestRunAttributes`: `services/shop/runs.toml` with `run_attribute = "acme.run.id"`, `services/a%2Fb/runs.toml` with an empty value, and a broken `services/x/runs.toml` → `{"shop": "acme.run.id"}` and one error naming `x`.
  - `TestRebuildMatchesLive`: write a fixture through the writer: instances, interleaved pids with a 31-minute gap, a launch, groups over two days with NULL facets, a NULL-time record, and a run attribute. Copy `_instances`, then force a rebuild (delete the stamp and reopen). The rows are equal, compared as sorted rows of all columns.
  - `TestGroupKeySQL`: `GroupKey` in Go equals the SQL expression for the same values, NULLs included.
  - `TestEnsureInstancesOnUpgrade`: a file whose `_instances` was dropped (an older loghorn's file) → after `store.Open` the index has rows, and progress printed both lines. A second open prints nothing and doesn't rebuild (count the statements, or check that progress stays empty).
  - `TestEnsureInstancesOnConfigChange`: reopen with `RunAttrs{"shop": "acme.run.id"}` → rows gain `run_value`. Reopen with the same map → no rebuild.
  - `TestServeReadsRunsToml` (`serve_test`): a config base with `runs.toml` for `shop` → instances of `shop` have `run_value`.

- [ ] **Step 2: Run** `go test ./internal/duckstore/ ./internal/store/ ./internal/svcconf/ ./internal/serve/ -run 'RunAttributes|RebuildMatches|GroupKeySQL|EnsureInstances|RunsToml' -count=1` → FAIL.

- [ ] **Step 3: Implement** as in Interfaces. `EnsureInstances` runs before `ready`, so before serve binds (CLAUDE.md "Startup ordering").

- [ ] **Step 4: Measure.** Add `BenchmarkRebuildInstances` (2,000,000 records over 200 instances, 50 pid sessions and 40 groups, half in a Parquet archive) and run `go test ./internal/duckstore/ -run XXX -bench RebuildInstances -benchtime 1x`. Report the time in the commit body. Over 10 s means the in-`Open` build is wrong for real data: stop and report it (BLOCKED) instead of committing.

- [ ] **Step 5: Run** `go test ./... && go vet ./...` → PASS.

- [ ] **Step 6: Commit** `feat: rebuild the run index at serve start when missing or when runs.toml changes`

---

### Task 5: The focus value, focus rules and resolution

**Review: full** (decides what every view selects). **Model: opus.**

**Files:**
- Create: `internal/query/focus.go`, `internal/query/resolve.go`, `internal/query/focus_sql.go`
- Modify: `internal/query/query.go` (`Query.Focus`; `Validate` validates it), `internal/favorites/favorites.go` (drop focus on save)
- Test: `internal/query/focus_test.go`, `internal/query/resolve_test.go`, `internal/query/focus_sql_test.go`, `internal/favorites/favorites_test.go`

**Interfaces:**
- Produces (all in `internal/query`):
  - `type Facet string`; `FacetHost = "host"`, `FacetRepo = "repo"`, `FacetBranch = "branch"`, `FacetEnv = "env"`, `FacetService = "service"`, `FacetCommit = "commit"`. `var Facets` lists them in that order; `var WorkspaceFacets = []Facet{FacetHost, FacetRepo, FacetBranch}`; `var LaneFacets` is all but commit. `func (f Facet) Attr() string` returns `host.name`, `vcs.repository.url.full`, `vcs.ref.head.name`, `deployment.environment.name`, `service.name` and `vcs.ref.head.revision`. `func (f Facet) Column() string` returns the `_instances` column (`"commit"` quoted).
  - `const RunThis = "this"`, `RunAll = "all"`. `const QuietAfter = time.Hour`, `ActiveWithin = 5 * time.Minute`.
  - `type Focus struct { App string; Constraints map[Facet]*string; Run string; At time.Time }`: `App` is not in its JSON; a nil `*string` is NULL; `Run ""` means this; a zero `At` means now. JSON is `{"host":"laptop","branch":null,"run":"this","at":"<RFC 3339>"}`, written with facets in `Facets` order, then `run` (always), then `at` (when set). An unknown key fails: `focus: unknown facet "x"`.
  - `func (f Focus) Validate() error`: `at` not in the future by more than a minute.
  - `func FocusFromValues(v url.Values) (*Focus, error)`: nil, nil when none of `run`, `at` or a facet name is present. An empty facet value is NULL.
  - `func (f Focus) Values() url.Values` (the inverse; `run` always). `func ParseFocusFlag(s string) (Focus, error)` reads `host=laptop,branch=,run=this,at=…`. `func (f Focus) Key() string`: canonical text (app, sorted constraints, run, at) to group counts by. `func (f Focus) String() string`: `host=laptop branch=(none) run=this`, for comments and `here`.
  - `func WorkspaceFocus(app string, host, repo, branch *string) Focus`, with `run=this`.
  - `type FacetRule struct { Mode string; Value *string }` (`Mode`: `follow`, `any` or `fixed`). `type FocusRule struct { Facets map[Facet]FacetRule; Run string; Range *Range }`: a missing facet and a `Run` of `""` or `follow` follow; `Range nil` follows. JSON and TOML tags are `facets`, `run` and `range` with `omitempty`. `func (r FocusRule) Apply(page Focus) Focus` and `func (r FocusRule) ApplyRange(page Range) Range`.
  - `Query.Focus *Focus` `json:"focus,omitempty" toml:"-"`; `Query.Validate` calls `Focus.Validate` when set.
  - `type InstanceRow struct { Kind, Key, App string; Host, Repo, Branch, Env, Service, Commit, RunValue *string; PID *int64; Day *int; First, Last time.Time; FirstID, LastID, N int64 }`, where a zero `First`/`Last` is NULL. `func (r InstanceRow) RunKey() string` is `"run:"+*RunValue`, else `Key`. `func (r InstanceRow) Facet(f Facet) *string`.
  - `type Run struct { Key string; Lane map[Facet]*string; Commit *string; First, Last time.Time; N int64; Instances int; This bool }` and `type Lane struct { Facets map[Facet]*string; Runs []Run }`. `func Lanes(f Focus, rows []InstanceRow, now time.Time) []Lane` gives every run of every lane of the matching rows: lanes by latest activity, runs newest first, and `This` marks the runs This run picks. Plan 2's `/api/focus/runs` serves it.
  - `func Resolve(f Focus, rows []InstanceRow, now time.Time) *Resolved`. It keeps the rows whose `App` equals `f.App` and whose facets equal every constraint (NULL equals NULL), and with `at = f.At` or `now`, the rows with `First` zero or ≤ `at`. Then by run:
    - `all`: every kept row.
    - a run key: the instance, pid and launch rows with that `RunKey()`.
    - `this`: "instances" are the kept rows of kind instance, pid or launch; with none, every kept row (call 4). Runs group the instances by `RunKey()`, with start = min `First`. `newest` = max over the instances of min(`Last`, `at`). For each lane (the `LaneFacets` values of an instance), the latest run touching it, ordered by start then key, is chosen when its `Last ≥ newest − QuietAfter`. `since` = the earliest chosen start. Selected: the instances of the chosen runs, plus every launch and group row with `Last ≥ since`.
  - `type Resolved struct { Focus Focus; Rows []InstanceRow; From, To time.Time; Since time.Time; Empty bool }`: `From`/`To` = min `First`/max `Last` of `Rows`; `Empty` when `Rows` is empty.
  - `func (r *Resolved) Cond(bind func(v any) string) string`: the SQL condition over `all_records` columns (spec §2). `Empty` gives `false`. Otherwise it is `_time BETWEEN <From> AND <To>` AND (the OR of the kinds' conditions):
    - instance: `"service.instance.id" IN (…)`, one `IN` per 1000 ids.
    - pid: `"process.pid" = ? AND "service.name" IS NOT DISTINCT FROM ? AND _app_key = ? AND _id BETWEEN ? AND ? AND "service.instance.id" IS NULL AND <host> IS NOT DISTINCT FROM ?`.
    - launch: `_app_key = ? AND _id BETWEEN ? AND ? AND "service.instance.id" IS NULL AND "process.pid" IS NULL AND <launch id> = ?`.
    - group: `_app_key = ? AND _id BETWEEN ? AND ? AND _time >= <day start> AND _time < <next day>`, every facet `IS NOT DISTINCT FROM` its value (env and service on their columns, the others resource first from JSON), `"service.instance.id" IS NULL AND "process.pid" IS NULL AND <launch id> IS NULL`.
    
    Times bind as Unix nanoseconds through `make_timestamp_ns(CAST(? AS BIGINT))`, as `nsArg` does.
  - `func (r *Resolved) ModelCond() (string, error)`: the same condition over the model views (task 7's identity columns, `seq`, `"time"`, `app_key`), with literals.
  - `type FocusInfo struct { Since *time.Time `json:"since,omitempty"`; Empty bool `json:"empty,omitempty"` }` and `func (r *Resolved) Info() *FocusInfo` (nil for a nil `Resolved`).
  - `favorites.Book.Create` and `Update` store `Query.Focus = nil` (and the returned `Listed` has none).

- [ ] **Step 1: Write failing tests**
  - `TestFocusJSON`: a round trip keeps a NULL branch distinct from an absent one; the output has stable key order; `{"bogus":"x"}` fails; `"run"` defaults to `this` on decode.
  - `TestFocusValuesAndFlag`: `FocusFromValues(host=laptop&branch=&run=this)` → host set, branch NULL. No focus parameters → nil. `ParseFocusFlag("host=laptop,repo=git@github.com:me/shop.git,run=all")` → the same as the values form. `Values()` round-trips.
  - `TestFocusRuleApply`: the spec's "Spans slowed this week" rule (app/service/env follow; repo, branch, host any; run all; range 7d) applied to a workspace focus with `env=dev` → constraints `{env: dev}`, run `all`; `ApplyRange` → From `7d`. A fixed value replaces the page's. The zero rule returns the page focus unchanged.
  - `TestResolveThisRunLanes`: backend runs at 09:00 and 10:00 and worker runs at 09:30, all in one workspace, with newest = 10:20 → This run = the 10:00 backend and the 09:30 worker. Add a test-tier lane whose last run ended at 08:00 → it is not chosen, and `Lanes` still lists it with `This == false`.
  - `TestResolveThisRunAt`: the same rows with `At` = 09:45 → the 09:00 backend and the 09:30 worker.
  - `TestResolveRunAttribute`: two instances with `RunValue` S1 → one run `run:S1` with `Instances == 2`.
  - `TestResolveLaunchAndGroups`: a launch row active in the backend lane beside its OTLP instance → both selected. A group row whose `Last` is before `since` → not selected; one after → selected.
  - `TestResolveThisRunOnlyGroups`: only group rows → all of them, and `Empty == false`.
  - `TestResolveConstraints`: `{branch: NULL}` keeps only rows with NULL branch; `{commit: abc}` with run `all` keeps that commit's rows on every lane.
  - `TestResolveRunKey`: run = an instance key → that instance's rows only; an unknown key → `Empty`.
  - `TestCondShapes` (`focus_sql_test`, text): `Empty` → `false`; 2,500 instance ids → three `IN` lists; parameter count equals the `?` count.
  - `TestCondSelects` (DuckDB through `duckstore.OpenMemory`, records written by the writer, rows read from `all_instances` by a test helper): for instance, pid, launch and group focuses, `SELECT _id FROM all_records WHERE <Cond>` returns exactly the expected ids. A record of the same pid on another host is not returned.
  - `TestFavoriteDropsFocus`: `Create` with `Query.Focus` set → the saved TOML has no `focus`, and `Listed.Query.Focus == nil`.

- [ ] **Step 2: Run** `go test ./internal/query/ ./internal/favorites/ -run 'Focus|Resolve|Cond|DropsFocus' -count=1` → FAIL.

- [ ] **Step 3: Implement** as in Interfaces. `Resolve`, `Lanes` and `Cond` share one helper that picks This run, so the two answers cannot drift.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` → PASS.

- [ ] **Step 5: Commit** `feat(query): the focus value, focus rules, and resolving a focus through the instance index`

---

### Task 6: Queries, counts and the aggregate view take the focus

**Review: full** (every record query goes through it).

**Files:**
- Create: `internal/store/focus.go`
- Modify: `internal/duckstore/read.go` (`Relation`), `internal/query/sqlrun.go` (`Backend`, `RunSQL`, `Result`), `internal/query/counts.go`, `internal/query/run.go` (`Result.Focus`, `Result.Resolved`), `internal/store/store.go` (`Query`, `Counts`, `AggregateRecords`), `internal/web/server.go` (`query`, `listFavorites`, `aggregate`), `internal/store/bench_test.go`, `CLAUDE.md`
- Test: `internal/store/focus_test.go`, `internal/query/backend_test.go` (fake backend signature), `internal/web/server_test.go`, `internal/web/favorites_test.go`

**Interfaces:**
- Consumes: task 5's `Focus`, `Resolve`, `Resolved.Cond`, `InstanceRow`; task 3's `all_instances`.
- Produces:
  - `Backend.Relation(source, app string, cols []schema.Field, cond string, condArgs []any) (string, []any)`, and `Engine.Relation` the same. A non-empty `cond` is ANDed into the innermost `WHERE` on `all_records`, before any JSON field is read, and its arguments follow the source and app arguments. The model views pass `""`.
  - `func (s *Store) ResolveFocus(ctx context.Context, f query.Focus) (*query.Resolved, error)`: reads the candidate rows (`SELECT … FROM all_instances WHERE app_key = ? AND <constraint per facet: column IS NOT DISTINCT FROM ?> AND (first_time IS NULL OR first_time <= ?)`) under the read lock, then calls `query.Resolve(f, rows, s.now())`.
  - `RunSQL(ctx, b, s, q, now, runStart time.Time, rf *Resolved) (Result, error)`: a nil `rf` adds no filter. The result gains `Focus *FocusInfo` `json:"focus,omitempty"` and `Resolved *Resolved` `json:"-"`.
  - `Counts(ctx, b, s, source, specs, from, to time.Time, rf *Resolved)`: `rf`'s condition goes in the relation, shared by every spec.
  - `Store.Query`: when `q.Focus != nil` and `q.App` is a single app (not `""` or `"*"`), it sets `q.Focus.App = q.App`, resolves, and passes the result. Otherwise no filter.
  - `Store.Counts(ctx, sch, source, specs, from, to time.Time, f *query.Focus)` and `Store.AggregateRecords(name, app string, from, to time.Time, f *query.Focus)`: the focus narrows the candidate roots only (traces still come whole), with the same single-app rule.
  - Web: `/api/query` takes `q.focus`. `/api/favorites` and `/api/aggregate` take `?focus=<focus JSON>`, applied with `?app=`. A focus that doesn't parse or validate → 400 `bad focus: …`. A request without a focus behaves as today.

- [ ] **Step 1: Write failing tests**
  - `TestQueryFocusWorkspace` (store, records through `Store.Add`): two worktrees (`branch` `main` and `fix-bids` on host `laptop`), each with two restarts of `shop-api` → `Query` with `Focus{host: laptop, branch: fix-bids, run: this}` returns only the newest `fix-bids` instance's records. `Result.Focus.Since` is its start. `run: all` returns both of its instances.
  - `TestQueryFocusGroups`: identity-less records with `deployment.environment.name` `staging` and `dev` → `{env: staging, run: all}` returns only staging's.
  - `TestQueryFocusEmpty`: a focus matching nothing → no rows, `Result.Focus.Empty`.
  - `TestQueryFocusAllApps`: `App "*"` with a focus → unfiltered, `Result.Focus == nil`.
  - `TestQueryFocusManyInstances`: 5,000 instances in one workspace with `run: all` → every record returned.
  - `TestCountsFocus`: two specs counted in a focus → counts only inside it, in one statement.
  - `TestAggregateFocus`: roots of two workspaces; the focus keeps one workspace's roots, and a kept root's trace includes a span from another workspace's instance.
  - Web: `TestQueryEndpointFocus` (`POST /api/query` body with `focus` → filtered; `"focus":{"bogus":1}` → 400). `TestFavoritesFocusParam` (counts narrowed by `?focus=`). `TestAggregateFocusParam`.

- [ ] **Step 2: Run** `go test ./internal/store/ ./internal/query/ ./internal/web/ -run 'Focus' -count=1` → FAIL.

- [ ] **Step 3: Implement** as in Interfaces.

- [ ] **Step 4: Measure.** Add `BenchmarkQueryFocus` (1,000,000 records over 40 instances in 4 workspaces, half archived; samples view with a workspace focus and `run: this`). Run `go test ./internal/store/ -run XXX -bench QueryFocus -benchtime 3x`. The target is under 500 ms per query (`ResolveFocus` included); report the number in the commit body. If it misses, check that DuckDB prunes on `_time`: put the window first in the condition, and compare `EXPLAIN ANALYZE` with and without it.

- [ ] **Step 5: Run** `go test ./... && go vet ./...` → PASS.

- [ ] **Step 6: Add to CLAUDE.md** (Commands and serve): "A request's focus resolves in `Store.ResolveFocus` (index rows) and `query.Resolve` (lanes, This run). Only the resolved condition reaches SQL, inside the relation's innermost `WHERE`. A new record query must take a `*query.Resolved` and pass its `Cond` to `Relation`, or the focus doesn't narrow it."

- [ ] **Step 7: Commit** `feat: queries, favorite counts and the aggregate view take a focus, resolved through the index`

---

### Task 7: Generated SQL, `loghorn.instances` and `query -focus`

**Files:**
- Modify: `internal/duckstore/model.go` (identity columns, `loghorn.instances`), `internal/query/tosql.go` (`SQLHeader`, the focus condition), `cmd_query.go` (`-focus`, URL focus parameters, help), `CLAUDE.md`
- Test: `internal/duckstore/model_test.go`, `internal/query/tosql_test.go`, `internal/query/tosql_duckdb_test.go`, `internal/store/sql_test.go`, `cmd_query_test.go`, `cmd_query_sql_test.go`

**Interfaces:**
- Consumes: task 5's `Resolved.ModelCond`, `Focus.String`, `ParseFocusFlag`, `FocusFromValues`; task 6's `Result.Resolved`.
- Produces:
  - Model views `logs` and `spans` gain, after `raw`, the identity columns of call 9, read resource first. Promoted ones come from their columns; the others use the `coalesce(json_extract_string(…))` form of task 4. A field with the same path has no column of its own. `SQLHeader` names them in a new line: `Identity columns, always present, read from the resource first: …`.
  - `CREATE VIEW memory.loghorn.instances AS SELECT kind, key, coalesce('run:' || run_value, key) AS run_key, app_key, host, repo, branch, env, service, "commit", pid, day, CAST(timezone('UTC', first_time) AS TIMESTAMPTZ) AS first_time, …last_time…, first_id, last_id, n FROM memory.main.all_instances`, added to `ModelDDL`.
  - `ToSQL`: when `r != nil && r.Resolved != nil`, the WHERE gains `ModelCond()`, preceded by the comment `-- focus: <Focus.String()>, resolved <RFC 3339 now>: <n> instances, <m> groups`.
  - `query -focus 'host=laptop,branch=main,run=this'` sets `q.Focus`. The page URL's own focus parameters (`host`, `repo`, `branch`, `env`, `service`, `commit`, `run`, `at`) also set it, through `FocusFromValues`. `-focus` wins over the URL. `-sql` with `-focus` is a usage error: `-focus doesn't apply to -sql; filter on loghorn.instances instead`.
  - `queryUsage` adds `loghorn.instances` with two examples: a worktree's runs (`SELECT run_key, service, "commit", min(first_time) AS started, sum(n) AS n FROM loghorn.instances WHERE branch = 'fix-bids' GROUP BY ALL ORDER BY started DESC`), and spans of its latest run joined on `"service.instance.id"`. A note follows: the join covers `instance` rows only, and `query -focus … -to-sql` prints the exact filter.

- [ ] **Step 1: Write failing tests**
  - `TestModelIdentityColumns`: `DESCRIBE spans` lists the nine identity columns. A span with `otel.resource.host.name=a` and a top-level `host.name=b` reads `a`.
  - `TestInstancesView`: `SELECT run_key FROM loghorn.instances` through `Store.SQL` gives `run:S1` for a run-attribute instance and the key otherwise.
  - `TestToSQLFocus` (text): the comment line and the condition are present; a nil `Resolved` gives today's SQL.
  - `tosql_duckdb_test`: add focus cases (instance, pid, launch, group). The SQL, run by the `duckdb` CLI over the test's model (with `AI_AGENT` unset), selects the same `seq`s as `RunSQL` with the same `Resolved`.
  - `TestQueryFocusFlag` (`cmd_query_test`, fake serve): `-focus 'host=laptop,branch=,run=all'` sends `"focus":{"host":"laptop","branch":null,"run":"all"}`. A URL with `&host=laptop&run=this` sends that focus. With both, `-focus` wins. `-sql … -focus x` exits 2 with the message.

- [ ] **Step 2: Run** `go test ./internal/duckstore/ ./internal/query/ ./internal/store/ . -run 'IdentityColumns|InstancesView|ToSQLFocus|DuckDB|FocusFlag' -count=1` → FAIL.

- [ ] **Step 3: Implement** as in Interfaces.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` → PASS. By hand, with exported scratch `LOGHORN_SOCKET`, `LOGHORN_DATA_DIR`, `HOME` and `LOGHORN_ALLOW_AGENT=1`, start serve and send it spans (a small OTLP JSON `curl` to `/v1/traces` with two `service.instance.id`s and a `vcs.ref.head.name`). Then `loghorn query -sql 'SELECT * FROM loghorn.instances'` lists two rows, and `loghorn query -focus 'branch=fix-bids,run=all' -to-sql '/?q={"source":"otel","app":"shop"}'` prints the focus comment. (Under app `*` a focus is ignored, so no comment appears.)

- [ ] **Step 5: Add to CLAUDE.md** (DuckDB section): "Generated SQL holds a **resolved** focus: literal index keys and bounds, over the model views' identity columns. There is no SQL form of This run to keep equal to `query.Resolve`."

- [ ] **Step 6: Commit** `feat: generated SQL carries the resolved focus; loghorn.instances; query -focus`
