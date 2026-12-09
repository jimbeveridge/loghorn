# Environment Replaces the Tests Scope — Implementation Plan (1 of 2)

> **For agentic workers:** REQUIRED SUB-SKILL: Use orchestrating-plans (one task-runner subagent per task, each dispatching its own fresh reviewer) to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Store a derived environment (`_env`) and the worktree's repo and branch as columns on every record, index `env_key` in every index row's key, and make the environment part of the focus (URL `env`, `-focus env=`, the page's environment box), replacing the App | Tests scope.

**Architecture:** Schema v4 is a column step (as v3 added `_ts`): three stored columns, filled from the stored row in SQL, written by `row()` for new records. The instance index gains `env_key` in its primary key, so a process whose records split between `dev/app` and `dev/test` has a row per environment. In the focus, `env` stays a `query.Facet` but now means `_env` (index column `env_key`): every focus path (`focusWhere`, `Resolve`, facet pickers, URLs, JSON, `-focus`) carries it for free, and `Resolved.Cond` adds `_env = ?` so records of the other environment of a split process stay out. Runs, This run and the id lists stay (plan 2 removes them).

**Tech Stack:** Go (cgo, DuckDB), vanilla JS page under `go:embed`, node `--test` for pure JS modules.

**Spec:** `docs/superpowers/specs/2026-12-08-focus-env-design.md` (this plan is its "Delivery" item 1).

## Global Constraints

- Work only in `/Users/jim/code/loghorn-focus-env` (branch `focus-env`); never touch `/Users/jim/code/loghorn`.
- `CLAUDE.md` in the repo is binding (startup ordering, `_ts` writers, `exportParquet`, test isolation with `LOGHORN_SOCKET`/`LOGHORN_DATA_DIR`/`HOME`, `noAgent`, loader sequence numbers, `.sb-field` rows, `[hidden]` rule).
- loghorn needs cgo: never `CGO_ENABLED=0` for packages that import DuckDB.
- loghorn is public: no private app names anywhere; test apps are `shop`, `cart`, etc.
- `_env` value is `<where>/<what>`; today `where` is always `dev`, `what` is `test` when the record itself has a key starting `test.` or `otel.resource.test.`, else `app`. Values: `dev/app`, `dev/test` (`record.EnvDevApp`, `record.EnvDevTest`). `deployment.environment.name` is never read or written for `_env`.
- Model views show `_env` as **`env_key`**; `loghorn.instances.env` stays `deployment.environment.name`.
- Pushdown: every page query that selects by time keeps a case in `TestPageQueriesPushTimeDown` (`internal/store/pushdown_test.go`); `_env` and facet conditions must not stop the `_ts`/`_time` filter reaching the scan.
- Performance: focus conditions are column comparisons; `_env`, repo and branch must never be computed from `attributes` or `_raw` at query time.
- Migration: resumable (`SchemaFailure`), progress on serve's log, archives copied through `exportParquet` only.
- Old URL keys are read for one release: `tests=only` → `env=dev/test`; an `env` value that is not one of the app's environments is dropped by the page (default env instead).
- Commit messages end with:
  ```
  Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>
  Claude-Session: https://claude.ai/code/session_01BwT7CJj2FyNPYVXt7SqHLP
  ```

## Decisions this plan makes (spec left them open or implied)

- **Promoting repo and branch** is done by appending `record.AttrRepo` and `record.AttrBranch` to `record.PromotedColumns`. Consequence (intended, as `service.name` already behaves): a *field* `vcs.ref.head.name` read through `Relation` or the model is the stored resource-first value, no longer the record's own top-level attribute.
- **Index column name** for `_env` is `env_key` in `_instances` too. Primary key becomes `(kind, key, env_key)`. An `_instances` without `env_key` is dropped and recreated (a PK can't be altered), then rebuilt by `EnsureInstances` (`instancesConfig` → `"instances 5"`).
- **`env` stays a `query.Facet`** (`FacetEnv = "env"`), re-pointed: `Column()` → `env_key`, `Attr()` → `""` (no record attribute). It is never NULL: an empty or `*` value means "no constraint" (All environments); `Validate` rejects a JSON `"env": null`. `LaneFacets` drops `FacetEnv` (lanes no longer split by `deployment.environment.name`).
- **`tests=only` mapping** is the literal `dev/test` (the only test environment today); the page then drops it like any unknown env when the app has no `dev/test`, landing on the default.
- **Runs mode** (kept until plan 2) is narrowed by the focus's env instead of the Tests scope: `loghorn.runs` gains `env_key` in its grouping, `Focus.RunsCond(envCol)` compares it.
- **Page, plan 1 worktree part:** the header path becomes app › environment › workspace › run inside one boxed group; the workspace and run selects are today's controls, re-housed. Environment = All disables (and clears) workspace and run. The App | Tests switch is removed.
- **"All environments" in the page** is written `env=*` in the page URL and `localStorage`, and sent as no `env` key in `focusJSON()`. A remembered or URL focus with no `env` param is "not chosen yet": the page adopts the default env when the env list loads.
- **Filter field** of the environment box is shown only when the app has more than 5 environments (today it has at most 2); the select itself lists "All environments" then the envs newest first.

## Review Focus

1. **A process whose records split** (resource has no `test.*`, some spans carry `test.case.name`): index has one row per env with its own bounds; under `dev/test` only the marked records show, under `dev/app` only the unmarked, under All both — Task 2 `TestInstancesEnvKeySplit`, Task 3 `TestQueryFocusEnvSplitProcess`.
2. **Old remembered state or URL** (`tests=only`, `env=production` from the retired facet, no `env` at all): the page lands on a real environment of the app, never an empty view with no way out — Task 3 `TestFocusOldKeys`, Task 4 `pickEnv` cases in `envs.test.mjs`.
3. **Upgrade interrupted or chained**: a v2 store goes to v4 in one run (two column steps), and a run that fails after some archives resumes with only the rest — Task 1 `TestMigrateV2ToV4`, `TestMigrateV4ResumesAfterFailure`.
4. **An `_instances` built by an older loghorn** (PK `(kind, key)`): opening must replace the table, or every upsert fails on `ON CONFLICT (kind, key, env_key)` and the store falls back to memory — Task 2 `TestOldInstancesTableReplaced`.
5. **Odd identity values** (branch only on the record not the resource, a numeric branch, `""`): the stored column equals `identityColumn`'s old JSON expression (resource first, strings only, `""` as NULL) in the writer and in the migration alike — Task 1 `TestPromotedVcsColumns`.

---

### Task 1: Schema v4 — `_env` and promoted repo/branch columns

**Review: full** (schema, migration). Model: default.

**Files:**
- Modify: `internal/record/promoted.go` (`PromotedColumns`, `Promoted`, `PromotedOf` and its comment)
- Modify: `internal/record/identity.go` (add env constants)
- Modify: `internal/duckstore/tables.go:14-27` (`columns`), add `envSQL`, `testKeysSQL`
- Modify: `internal/duckstore/writer.go:196-232` (`row`)
- Modify: `internal/duckstore/instances.go:277-288` (add `envOf` beside `isTestRecord`)
- Modify: `internal/duckstore/instances_rebuild.go:195` (test column uses `testKeysSQL`)
- Create: `internal/duckstore/migrate_v4.go`
- Modify: `internal/duckstore/migrate.go:58` (`steps`), `:384`, `:443` (validation calls)
- Modify: `internal/duckstore/version.go:18` (`SchemaVersion = 4`)
- Modify: `internal/duckstore/archive.go:404-427` (`validateRows`, `checkTs` → `checkStored`)
- Modify: `internal/duckstore/model.go:23,184-196,280-293` (`modelColumns`, `identityColumn`, `modelSelect`)
- Modify: `internal/query/tosql.go:88` (`modelColumns`)
- Test: `internal/duckstore/migrate_v4_test.go` (new), `internal/duckstore/ts_test.go`, `internal/duckstore/migrate_v3_test.go`, `internal/duckstore/model_test.go`, `internal/record/promoted_test.go`, `internal/store/sql_test.go`, `internal/store/sql_favorites_test.go`

**Interfaces:**
- Produces:
  - `record.EnvDevApp = "dev/app"`, `record.EnvDevTest = "dev/test"` (consts, `internal/record/identity.go`).
  - `record.PromotedColumns` ends with `record.AttrRepo, record.AttrBranch`; `record.Promoted` gains `VCSRepositoryURLFull, VCSRefHeadName string` (filled resource first, strings only, `""` when missing).
  - Records table columns, in order, end with `_ts, "vcs.repository.url.full" VARCHAR, "vcs.ref.head.name" VARCHAR, _env VARCHAR`.
  - `func envOf(fields map[string]any) string` (duckstore): `record.EnvDevTest` when `isTestRecord(fields)`, else `record.EnvDevApp`.
  - `const testKeysSQL` (duckstore): `coalesce(len(list_filter(json_keys(attributes), lambda k: starts_with(k, 'test.') OR starts_with(k, 'otel.resource.test.'))) > 0, false)` — the one SQL form of `isTestRecord`.
  - `const envSQL = "'dev/' || CASE WHEN " + testKeysSQL + " THEN 'test' ELSE 'app' END"`.
  - `func attrIdentitySQL(attr string) string` (duckstore `model.go`): today's non-promoted branch of `identityColumn` (JSON, resource first, strings only, `""` as NULL). `identityColumn` calls it for non-promoted attrs.
  - Model views `logs`/`spans` gain column `env_key` (`_env AS env_key`, placed right after `app_key`); `"vcs.repository.url.full"` and `"vcs.ref.head.name"` read the stored columns. `"env_key"` joins `modelColumns` in both `duckstore/model.go` and `query/tosql.go` (a field of that name gets no column).

- [ ] **Step 1: Write failing tests**

In `internal/duckstore/migrate_v4_test.go` (mirror `migrate_v3_test.go`'s helpers; `v3ColumnNames` written out, never derived):

```go
// downgradeV3 drops "vcs.repository.url.full", "vcs.ref.head.name", _env from
// every stored file of dir (archives through COPY ... EXCLUDE with ROW_GROUP_SIZE
// 1024, the DuckDB file by ALTER TABLE DROP COLUMN) and stamps 3.

func TestMigrateV4(t *testing.T) {
	// writeV3Folder: a DuckDB file and two archives holding, per app "shop":
	//  r1 {"test.case.name":"TestX"}                      -> _env 'dev/test'
	//  r2 {"otel.resource.test.suite.name":"s"}           -> 'dev/test'
	//  r3 {"shop.test.file":"x"}                          -> 'dev/app' (app's own key)
	//  r4 {"otel.resource.vcs.ref.head.name":"main","vcs.ref.head.name":"other"} -> branch 'main'
	//  r5 {"vcs.ref.head.name":"feat"}                    -> branch 'feat'
	//  r6 {"vcs.ref.head.name":7} / {"vcs.ref.head.name":""} -> branch NULL
	//  r7 {"otel.resource.vcs.repository.url.full":"https://example.com/shop"} -> repo set
	// After Migrate(config.Input{}, nil, MigrateOptions{Dir: dir}):
	//  every file is stamped 4; columns equal columnList(); per _id the three
	//  columns equal the expected values above; _raw/attributes hashes unchanged.
}
func TestMigrateV2ToV4(t *testing.T)               // writeV2Folder → Migrate → stamped 4, _ts, _env, vcs columns all set
func TestMigrateV4ResumesAfterFailure(t *testing.T) // migrator{target: SchemaVersion, steps: steps, failAfterFiles: 1}: first archive at 4, rest at 3; second run finishes; no *.tmp left
func TestMigrateV4WideArchiveLowMemory(t *testing.T) // as TestMigrateV3WideArchiveLowMemory, from v3
```

In `internal/duckstore/ts_test.go` add, beside `TestTsMatchesTime`:

```go
// TestPromotedVcsColumns: rows written through row() hold, per record,
// "vcs.repository.url.full"/"vcs.ref.head.name" = attrIdentitySQL(attr) over the
// same row's attributes (IS NOT DISTINCT FROM), and _env = envSQL, for the r1..r7
// shapes above; checkStored passes on the table and fails ("rows with _env NULL")
// after UPDATE ... SET _env = NULL on one row.
func TestPromotedVcsColumns(t *testing.T)
// TestEnvOfMatchesSQL: for each r1..r7 attribute map, envOf(fields) equals
// SELECT envSQL FROM (SELECT CAST(? AS JSON) AS attributes).
func TestEnvOfMatchesSQL(t *testing.T)
```

In `internal/record/promoted_test.go`: the expected `PromotedColumns` list gains the two vcs names; `PromotedOf` of `{"otel.resource.vcs.ref.head.name":"main","vcs.ref.head.name":"other"}` has `VCSRefHeadName == "main"`.

In `internal/duckstore/model_test.go` `TestModelViews`: the logs/spans column lists include `env_key VARCHAR` after `app_key`; a record with `test.case.name` reads `env_key = 'dev/test'` from `logs`.

- [ ] **Step 2: Run them to verify they fail**

Run: `cd /Users/jim/code/loghorn-focus-env && go test ./internal/duckstore/ ./internal/record/ -run 'TestMigrateV4|TestMigrateV2ToV4|TestPromotedVcsColumns|TestEnvOfMatchesSQL|TestModelViews|TestPromoted' -count=1`
Expected: FAIL (undefined `envOf`, `envSQL`, `attrIdentitySQL`, missing columns).

- [ ] **Step 3: Implement**

- `migrate_v4.go`: `const v3ColumnList` (v2ColumnList + `, _ts`, written out); `func addEnvRows(old string) string` = `SELECT v3ColumnList, attrIdentitySQL(record.AttrRepo) AS "vcs.repository.url.full", attrIdentitySQL(record.AttrBranch) AS "vcs.ref.head.name", envSQL AS _env FROM (old)`; `func addEnvAlter(table string) []string` = three `ADD COLUMN` then **one** `UPDATE table SET "vcs…full" = …, "vcs…name" = …, _env = envSQL` (one pass over the table). Append `{from: 3, rows: addEnvRows, alter: addEnvAlter}` to `steps`.
- `row()`: append `nullStr(pr.VCSRepositoryURLFull), nullStr(pr.VCSRefHeadName), envOf(r.Fields)` after `ts`.
- `checkTs` becomes `func (e *Engine) checkStored(src string) error`: fails on rows with `_ts IS DISTINCT FROM tsExpr`, rows with `_env IS NULL`, and rows whose vcs columns are `IS DISTINCT FROM attrIdentitySQL(...)`; messages `"%d rows with _ts not their _time"`, `"%d rows with _env NULL"`, `"%d rows with %s not its attribute"`. Replace the three callers (`validateRows`, `fillFile`, `alterFile`).
- `modelSelect`: add `"_env AS env_key"` after `"_app_key AS app_key"`; pass `_env` in `relation`'s `extra` (with `promotedIdentity()` and `_ts`).
- `rebuildSQL`'s `test` column uses `testKeysSQL` (same text as today).
- Update comments that say vcs.* live only in attributes (`PromotedOf`, `tables.go`).
- Existing v3 tests: `downgradeV2` must also exclude/drop the three new columns.

- [ ] **Step 4: Run tests to verify they pass, then the whole tree**

Run: `go test ./internal/duckstore/ ./internal/record/ -run 'TestMigrateV|TestPromotedVcsColumns|TestEnvOfMatchesSQL|TestModelViews|TestPromoted|TestTsMatchesTime' -count=1`
Expected: PASS
Run: `go test ./... -count=1`
Expected: PASS (fix the model-columns assertions in `TestTablesListsModel` and `TestStoreSQLOneTablePerSource`; `TestPageQueriesPushTimeDown` must stay green unchanged).

- [ ] **Step 5: Commit**

```bash
git -C /Users/jim/code/loghorn-focus-env add -A internal/
git -C /Users/jim/code/loghorn-focus-env commit -m "feat(duckstore): schema v4 stores _env and the worktree's repo and branch"
```

---

### Task 2: Index `env_key` in every row's key

**Review: full** (index schema, upsert in the write transaction, rebuild). Model: default.

**Files:**
- Modify: `internal/duckstore/instances.go:21-151,184-254,340-382` (DDL, `instanceColumns`, `allInstancesView`, `instRow`, `merge`, `assign`, `row`, `saveInstances`)
- Modify: `internal/duckstore/instances_rebuild.go:23-36,136-234` (`instancesConfig`, `rebuildSQL`)
- Modify: `internal/duckstore/files.go:112-156` (`createTables`: replace `addInstanceColumns`)
- Modify: `internal/duckstore/model.go:121-129` (`instancesView`)
- Modify: `internal/duckstore/runs.go:14-99` (`RunsFields`, `runsSelect`, `runsRelation`)
- Modify: `internal/record/span.go:34` (`RunsJSONSQL`)
- Test: `internal/duckstore/instances_test.go`, `internal/duckstore/runs_test.go`, `internal/duckstore/model_test.go`

**Interfaces:**
- Consumes: `_env` column, `envOf`, `record.EnvDevApp/EnvDevTest` (Task 1).
- Produces:
  - `_instances` column `env_key VARCHAR NOT NULL`, after `app_key`; `PRIMARY KEY (kind, key, env_key)`. `instanceColumns` = `kind, key, app_key, env_key, host, …` (rest unchanged).
  - `instRow.envKey string`; `assign` aggregates by `[3]string{kind, key, envKey}`; `merge` requires equal `envKey` (it is part of the key).
  - `all_instances` groups by `kind, key, env_key`.
  - `loghorn.instances` gains `env_key` right after `app_key`.
  - `loghorn.runs` gains `env_key` right after `app_key`, and groups by it (`GROUP BY run_key, app_key, env_key, service, env, host, repo, branch`); `RunsFields` gains `"env_key", schema.TString` after `"app_key"`; `RunsJSONSQL` adds `'env_key', env_key`.
  - `runsRelation` gains `env_key AS _env` (keep `_test` for now; Task 3 stops reading it).
  - `instancesConfig` starts `"instances 5"`.

- [ ] **Step 1: Write failing tests** (`instances_test.go` unless noted)

```go
// TestInstancesEnvKeySplit: one instance "I1" of app "shop" writes, in two batches,
// a span with "test.case.name" at t0 and a span without at t1 > t0.
// ixRows: two rows kind=instance key=I1: env_key 'dev/test' (first=last=t0, n=1)
// and 'dev/app' (first=last=t1, n=1). Same for a pid session (no instance id).
func TestInstancesEnvKeySplit(t *testing.T)

// TestRebuildMatchesLive: extend its records with the split process above; the
// rebuilt rows (EnsureInstances after unstampInstances) equal the live rows,
// env_key included.

// TestOldInstancesTableReplaced: create a file whose _instances has the old DDL
// (no env_key, PRIMARY KEY (kind, key)) and a row; open the engine: _instances has
// env_key, the stamp is gone, EnsureInstances rebuilds it from the records, and a
// following Add of a record upserts without error.
func TestOldInstancesTableReplaced(t *testing.T)

// runs_test.go TestRunsEnvKey: the split instance gives two loghorn.runs rows with
// the same key, env_key 'dev/app' and 'dev/test'; SELECT env_key FROM loghorn.instances works.
func TestRunsEnvKey(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/duckstore/ -run 'TestInstancesEnvKeySplit|TestRebuildMatchesLive|TestOldInstancesTableReplaced|TestRunsEnvKey' -count=1`
Expected: FAIL

- [ ] **Step 3: Implement**

- `createTables`: before the DDL loop, when `_instances` exists but has no `env_key` column (query `duckdb_columns()` like `missingTable`), `DROP TABLE` it and treat it as `noIndex` (unstamp). Delete `addInstanceColumns` and its comment references.
- `saveInstances`: 20 placeholders, `ON CONFLICT (kind, key, env_key)`; `env_key` is never in the `coalesce` list.
- `rebuildSQL`: carry `_env AS env_key` through `r`/`f`/`k`/`g`/`starts`/`sessions`/`keyed` (pid sessions keep partitioning by `app, host, service, pid` — a session's key does not depend on env); final `SELECT … GROUP BY kind, key, env_key`.
- `loadSession` stays env-agnostic (`ORDER BY last_time DESC` already picks the session's latest row).
- Update `instancesDDL`'s comment ("A new column goes in five places…") and `runsSelect`'s comment.

- [ ] **Step 4: Run tests, then the tree**

Run: `go test ./internal/duckstore/ -count=1` → PASS
Run: `go test ./... -count=1` → PASS (`loghorn.instances`/`loghorn.runs` column assertions in store tests updated).

- [ ] **Step 5: Commit**

```bash
git -C /Users/jim/code/loghorn-focus-env commit -am "feat(duckstore): env_key is part of every index row's key"
```

---

### Task 3: The focus's `env` is the environment; the Tests scope goes

**Review: standard.** Model: opus (threads one meaning change through query, store, web server and CLI; several old-key rules).

**Files:**
- Modify: `internal/query/focus.go` (facet docs, remove `TestsOnly`/`Tests`/`RunsCond(isTest)`, `LaneFacets`, `set`, `UnmarshalJSON`, `Validate`, `FocusFromValues`, `Values`, `ParseFocusFlag`, `Key`, `String`, `MarshalJSON`)
- Modify: `internal/query/resolve.go` (`InstanceRow.EnvKey`, `Facet`, remove `inScope`, `matching`)
- Modify: `internal/query/focus_sql.go` (`focusCols.envKey`, `cond`, instance-id dedupe)
- Modify: `internal/query/sqlrun.go:24-26,70-73`, `internal/query/counts.go:80-92`, `internal/query/tosql.go:100-110,655-665`
- Modify: `internal/store/focus.go` (`focusWhere`, `focusRows`), `internal/store/facets.go` (`DefaultFocus`, `Locate`, `locRow`, `locRows`), `internal/store/store.go:429-461`
- Modify: `internal/web/server.go:636-648,1032-1046`, `internal/web/focus.go:190-207` (`focusURL`)
- Modify: `cmd_query.go:52`, `cmd_here.go:40-50,140-146,220-230`, `help_topics.go:136-150`, `README.md:420-432,580-590`
- Delete/replace test: `internal/store/tests_scope_test.go` → `internal/store/env_scope_test.go`
- Delete/replace tests: `internal/query/tests_scope_test.go` and `internal/web/tests_scope_test.go` (rewrite their cases for env; keep any still-valid run/lane cases)
- Test: `internal/query/focus_test.go`, `internal/query/resolve_test.go`, `internal/query/focus_sql_test.go`, `internal/query/tosql_focus_test.go`, `internal/store/facets_test.go`, `internal/store/pushdown_test.go`, `cmd_query_sql_test.go`

**Interfaces:**
- Consumes: `_instances.env_key`, `all_instances` grouped by env (Task 2); `_env` on records and `env_key` in model views and `loghorn.runs` (Tasks 1–2).
- Produces:
  - `query.FacetEnv` (`"env"`): `Column() == "env_key"`, `Attr() == ""`. `Facets` order unchanged. `LaneFacets = {host, repo, branch, service}`.
  - `func (f Focus) Env() string` — the env constraint's value, `""` when unconstrained (All environments).
  - `func (f Focus) OnlyEnv() Focus` — `Focus{App: f.App, Run: RunAll}` plus `f`'s env constraint when set (what runs and their counts keep of a focus).
  - `func (f *Focus) RunsCond(envCol string) string` — `""` for nil `f` or no env; else `envCol + " = " + quoted literal` (no placeholders).
  - `query.InstanceRow.EnvKey string`; `Facet(FacetEnv)` returns `&r.EnvKey`. `InstanceRow.Env` stays (deployment name; used by the group disjunct).
  - `Resolved.Cond` / `ModelCond`: when `r.Focus.Env() != ""`, the result is `(window AND <envKey> = ? AND (ors))`, with `envKey` `_env` (Cond) / `env_key` (ModelCond); instance ids are deduplicated.
  - `query.runsEnvColumn = "_env"` replaces `runsTestColumn`; `tosql` uses `RunsCond("env_key")`.
  - Old keys: `FocusFromValues` and `UnmarshalJSON` read `tests=only` / `"tests":"only"` as env `record.EnvDevTest` when no env is given, and ignore other `tests` values; `env=` empty or `*` is no constraint; `ParseFocusFlag` refuses `tests=` with `focus: tests= was removed: use env=dev/test (or env=* for every environment)`; `Validate` refuses `env: null` with `focus: env: want an environment such as dev/app`. `Values()`/`MarshalJSON` never write `tests`.
  - `store.DefaultFocus(ctx, app)` sets the env constraint: the row it picks is ordered `env_key IS DISTINCT FROM 'dev/app', last_time DESC NULLS LAST, last_id DESC`, and its `env_key` becomes the focus's env.
  - `store.Locate` sets `Focus`'s env for every step: among the index rows of the matched workspace (app, host, repo, branch; for StepNone the whole app), `dev/app` when present, else the newest row's `env_key`; none when the app has no rows. `locRow` gains `env string`.
  - `/api/focus/facets?facets=env&app=…` (no focus) lists the app's environments newest first (existing `FacetValues`; no new endpoint). Task 4 consumes it.

- [ ] **Step 1: Write failing tests**

`internal/query/focus_test.go`:

```go
func TestFocusOldKeys(t *testing.T) {
	// FocusFromValues(url.Values{"run": {"all"}, "tests": {"only"}}).Env() == "dev/test"
	// FocusFromValues(…"tests":"only","env":"dev/app"…).Env() == "dev/app"
	// FocusFromValues(…"env": {"*"}…).Env() == "" and Constraints has no FacetEnv
	// UnmarshalJSON(`{"run":"all","tests":"only"}`).Env() == "dev/test"
	// ParseFocusFlag("tests=only") error contains "tests= was removed: use env=dev/test"
	// ParseFocusFlag("env=dev/test,branch=main").Env() == "dev/test"
	// Focus{Constraints: {FacetEnv: nil}}.Validate() error contains "env: want an environment"
	// Values() of a focus with env dev/test has "env"="dev/test" and no "tests"
}
func TestRunsCondEnv(t *testing.T) // nil → ""; no env → ""; env "it's" → `env_key = 'it''s'`
```

Resolve / Cond (`internal/query/*_test.go`):

```go
// TestResolveEnv: rows I1/dev/app and I1/dev/test (same key) and I2/dev/test;
// Focus{App:"shop", Constraints:{env:"dev/test"}} keeps I1/dev/test and I2;
// no env keeps all three; From/To are those rows' bounds.
// TestCondEnv: Cond of the dev/test focus contains `_env = ?` bound to "dev/test"
// and one "service.instance.id" IN list with I1 once; ModelCond contains
// `env_key = 'dev/test'`.
```

`internal/store/env_scope_test.go` (replaces `tests_scope_test.go`, same setup style):

```go
// TestQueryFocusEnvSplitProcess: app "shop", instance I1 writes span A (test.case.name)
// and span B (no test key). Query with env dev/test returns only A; dev/app only B;
// no env constraint returns both.
// TestRunsEnvScope: a runs query (record.SourceRuns) with focus env dev/test lists
// only env_key='dev/test' runs; with no env every run.
```

`internal/store/facets_test.go`:

```go
// TestDefaultFocusPrefersDevApp: app with a newer dev/test row and an older dev/app
// row → DefaultFocus env "dev/app", workspace of the dev/app row; app with only
// dev/test rows → env "dev/test".
// TestLocateEnv: Locate of a repo+branch with both envs → Focus.Env() == "dev/app";
// one with only dev/test → "dev/test"; StepNone for an app with no rows → Env() == "".
// TestFacetValuesEnv: FacetValues(Focus{App:"shop"}, {FacetEnv}) lists "dev/test" and
// "dev/app" newest first; FacetPairs(env dev/app, {host,repo,branch}) lists only
// workspaces seen in dev/app.
```

`internal/store/pushdown_test.go`: add case
`{"focus env", record.SourceLog, query.Query{Range: rng, Focus: &query.Focus{App: "shop", Run: query.RunAll, Constraints: map[query.Facet]*string{query.FacetEnv: ptr("dev/app")}}, Limit: 20}}`.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/query/ ./internal/store/ -run 'TestFocusOldKeys|TestRunsCondEnv|TestResolveEnv|TestCondEnv|TestQueryFocusEnvSplitProcess|TestRunsEnvScope|TestDefaultFocusPrefersDevApp|TestLocateEnv|TestFacetValuesEnv|TestPageQueriesPushTimeDown' -count=1`
Expected: FAIL

- [ ] **Step 3: Implement**

- `focusWhere`: drop the test-row scope; the env constraint becomes `env_key = ?` through the facet loop (never `IS NULL`). `focusRows` scans `env_key` into `EnvKey`.
- `store.Query`/`Counts` and `web/server.go` runs branches: `q.Focus = &f` where `f := q.Focus.OnlyEnv()` (with `App` set), group key `"env="+f.Env()` in the favorites counts.
- `cmd_here.go`: drop `hereRun.Env` and its text; the focus line already prints `env=` via `String()`.
- `focusURL`: keys are `query.Facets` then `run`, `at` (no `tests`).
- Docs: `cmd_query.go` `-focus` usage example becomes `env=dev/test,branch=main,run=this`; replace the `tests=only` sentences in `help_topics.go` (runs topic) and `README.md` (App | Tests paragraph) with the environment (`env=dev/test` in the URL and `-focus`, the environment box). Keep `query`'s help ≤ 30 lines; `TestReadmeUsageMatchesHelp` and `TestQueryUsageExamplesRun` must pass.

- [ ] **Step 4: Run tests, then the tree**

Run: `go test ./internal/query/ ./internal/store/ ./internal/web/ -count=1` → PASS
Run: `go test ./... -count=1` → PASS
Run: `golangci-lint run --no-config --default=none -E unused --tests=false ./internal/...` → no output (no leftover `inScope`, `TestsOnly`, `runsTestColumn`).

- [ ] **Step 5: Commit**

```bash
git -C /Users/jim/code/loghorn-focus-env add -A
git -C /Users/jim/code/loghorn-focus-env commit -m "feat(query): the focus's env is the record's environment; the Tests scope is gone"
```

---

### Task 4: The page's focus group and environment box

**Review: standard.** Model: opus (loader sequencing in `loadLists`, adoption rules).

**Files:**
- Create: `internal/web/static/envs.js` (pure, no DOM, no `localStorage`)
- Create: `internal/web/jstest/envs.test.mjs`
- Modify: `internal/web/static/focus.js` (env state, `loadEnvs`, `renderEnvs`, `pickEnv` wiring; remove `TESTS_ONLY`, `focus.tests`, `renderScope`, `pickScope`; `focusRun` reads `env_key`; `adoptDefault`; module comment)
- Modify: `internal/web/static/index.html:17-22` (`#ctx-path`: add `#ctx-env`, remove `#ctx-scope`)
- Modify: `internal/web/static/app.css` (box the focus group; `#env` and `#env-filter` styles)
- Modify: `internal/web/static/app.js:12,49,1165-1200` (imports, `PICK_FIELDS` adds `env_key`, `loadLists`)

**Interfaces:**
- Consumes: `GET /api/focus/facets?app=<app>&facets=env` → `{"facets":{"env":[{"value":"dev/app","n":…,"first":…,"last":…,"active":…}]}}`; focus JSON key `env` (absent = All); runs rows' `env_key` (Tasks 2–3).
- Produces (`envs.js` exports):
  - `ALL_ENVS = "*"`, `DEV_APP = "dev/app"`, `DEV_TEST = "dev/test"`, `ENV_FILTER_MIN = 6` (filter shown when the list has at least this many).
  - `envList(values)` → env strings newest `last` first, nulls dropped, ties by text.
  - `filterEnvs(list, text)` → case-insensitive substring match; `""` keeps all.
  - `defaultEnv(list)` → `DEV_APP` when listed, else `list[0]`, else `""`.
  - `pickEnv(current, list)` → `current` when it is `ALL_ENVS` or listed; else `defaultEnv(list)`.
  - `envFromParams(p)` (a `URLSearchParams`) → `p.get("env")` when present and non-empty; else `DEV_TEST` when `p.get("tests") === "only"`; else `null` (not chosen).

- [ ] **Step 1: Write the failing JS tests** (`envs.test.mjs`)

```js
test("envList orders newest first", () => {
  assert.deepEqual(envList([{ value: "dev/app", last: "2026-12-08T10:00:00Z" }, { value: "dev/test", last: "2026-12-08T11:00:00Z" }, { value: null, last: "2026-12-08T12:00:00Z" }]), ["dev/test", "dev/app"]);
});
test("defaultEnv prefers dev/app, else newest, else none", () => {
  assert.equal(defaultEnv(["dev/test", "dev/app"]), "dev/app");
  assert.equal(defaultEnv(["dev/test"]), "dev/test");
  assert.equal(defaultEnv([]), "");
});
test("pickEnv keeps a listed env or All, drops an unknown one", () => {
  assert.equal(pickEnv("dev/test", ["dev/app", "dev/test"]), "dev/test");
  assert.equal(pickEnv("*", ["dev/app"]), "*");
  assert.equal(pickEnv("production", ["dev/test", "dev/app"]), "dev/app"); // retired deployment value
  assert.equal(pickEnv("dev/test", ["dev/app"]), "dev/app"); // old tests=only, app has no tests
});
test("envFromParams maps the old tests=only", () => {
  assert.equal(envFromParams(new URLSearchParams("run=all&tests=only")), "dev/test");
  assert.equal(envFromParams(new URLSearchParams("run=all&env=dev/app&tests=only")), "dev/app");
  assert.equal(envFromParams(new URLSearchParams("run=all")), null);
});
test("filterEnvs matches case-insensitively", () => {
  assert.deepEqual(filterEnvs(["dev/app", "dev/test", "gcp/app"], "TEST"), ["dev/test"]);
});
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/web/ -run TestColumnsJS -count=1`
Expected: FAIL (cannot find `../static/envs.js`)

- [ ] **Step 3: Implement**

- `envs.js` per the Interfaces block.
- `focus.js`:
  - `focus.constraints.env` holds the env; `"*"` (All) is kept in the page's URL params and `localStorage` but `focusJSON()` omits `env` when it is `"*"`. `focusFromParams` reads env with `envFromParams` (dropping `tests`); `focusParams` never writes `tests`.
  - `loadEnvs(app, mine)`: fetches the list (sequence-number guarded as `loadWorkspaces`; returns `null` when superseded, `[]` under All apps or on failure).
  - `adoptEnv(app, list)`: sets `focus.constraints.env = pickEnv(current ?? null, list)` (`current` = the focus's env, or the remembered one); creates the focus when absent (constraints `{env}`, run all); remembers it; returns whether the env changed from what the last request sent.
  - `renderEnvs(app, list)`: `#env` options "All environments" (`*`) then the list (`filterEnvs` by `#env-filter`'s text); `#env-filter` hidden when `list.length < ENV_FILTER_MIN`; under All apps disabled with "—".
  - Picking an env keeps workspace constraints, resets run to all and deletes `commit` (as `pickScope` did); picking All deletes workspace constraints and disables `#workspace` and `#run` (`renderWorkspaces`/`renderRuns` show "—" and `disabled` when env is `*`, like under All apps).
  - `adoptDefault(app, pairs)` keeps the env already adopted and sets the workspace from `pairs[0]` (the pairs were loaded with the env).
  - `focusRun(row)` sets env from `row.env_key` when present.
- `app.js` `loadLists`: first `const e = await loadEnvs(app, mine)`; bail if superseded; `const envChanged = adoptEnv(app, e)`; then the existing `Promise.all` (apps, favorites, workspaces, runs) so they carry the env; `renderEnvs(app, e)` with the others; when `envChanged` and a result was already drawn for another focus key, call `focusChanged()` (rewrites the URL and reruns the query). `PICK_FIELDS` gains `"env_key"`.
- `index.html`: `#ctx-path` children: `#ctx-app`, `#ctx-env` (`<span class="ctx-sep">›</span><select id="env" aria-label="environment"></select><input id="env-filter" type="search" placeholder="filter" aria-label="filter environments" hidden>`), `#ctx-workspace`, `#ctx-run`. Remove `#ctx-scope` and its CSS.
- `app.css`: `#ctx-path` gets a 1px border, radius and padding so the group reads as one box apart from the query controls; `#env` an explicit `width` fitting `All environments` (CLAUDE.md select-width rule if it is a base-select).

- [ ] **Step 4: Run tests**

Run: `go test ./internal/web/ -count=1` → PASS (incl. `TestColumnsJS`)
Run: `go test ./... -count=1` → PASS

- [ ] **Step 5: Check it in a browser**

Write two span lines to `/private/tmp/claude-501/s/989694277786/scratchpad/env-spans.jsonl` (app `shop`, one with `"test.case.name"`, one without; same `service.instance.id`). Kill anything on the port (`lsof -nP -iTCP:8790 -sTCP:LISTEN`), then:
`HOME=$(mktemp -d) go run ./internal/web/demo -port 8790 -spans /private/tmp/claude-501/s/989694277786/scratchpad/env-spans.jsonl`
With Playwright at `http://127.0.0.1:8790/?app=shop`: the header shows one boxed group `shop › dev/app › <workspace> › <run>`; the table shows only the unmarked span; choosing `dev/test` shows only the marked one and writes `env=dev/test` to the URL; choosing All environments shows both and disables the workspace and run selects; `/?app=shop&run=all&tests=only` opens on `dev/test`; `/?app=shop&run=all&env=production` opens on `dev/app`. Screenshot the header for the report.

- [ ] **Step 6: Commit**

```bash
git -C /Users/jim/code/loghorn-focus-env add -A internal/web/
git -C /Users/jim/code/loghorn-focus-env commit -m "feat(web): the focus group app › environment › workspace, the environment box"
```

---

## Self-review notes

- Spec coverage (plan 1 scope): v4 columns and migration (T1); writers and `validateRows` (T1); `_env` rule equal to `isTestRecord`/`rebuildSQL` via one `testKeysSQL` (T1); index `env_key` in every key, `merge`, `allInstancesView`, `rebuildSQL` (T2); `Locate`/`DefaultFocus` (T3); focus `env` in URL, `-focus`, `focusJSON`, `query.Focus`, `tests=` removal and mapping, `_env = ?` narrowing (T3–T4); facet pickers narrowed by env (T3 `focusWhere`, T4 workspace load carries env); the page group, env box, default rule, remembered per app (T4). Out of scope as stated: runs removal, plain-column focus SQL, `-to-sql` without data query, checkout start range, Copy link, host/service/commit facet removal, help topic rewrite (T3 only corrects `tests=` sentences).
- Task sizes (non-test): T1 ~200, T2 ~150, T3 ~350, T4 ~300 lines.
