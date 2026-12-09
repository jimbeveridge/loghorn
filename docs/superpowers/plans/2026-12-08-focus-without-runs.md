# Focus without runs — Implementation Plan (plan 2 of 2)

> **For agentic workers:** executed with the `orchestrating-plans` skill: one task runner per task, each with its own fresh reviewer. Steps use checkbox (`- [ ]`) syntax.

**Goal:** Runs leave loghorn, and the focus becomes app › environment › worktree (repo + branch), each part a plain column comparison in the page's queries and in generated SQL; `-to-sql` stops running the data query.

**Architecture:** `query.Focus` shrinks to `App` plus constraints on three facets (`env`, `repo`, `branch`) and writes its own condition: bound parameters over `all_records` (`Focus.Bound`) or literals over the model views (`Focus.ModelCond`). The index (`all_instances`) stays for pickers, `Locate`, `DefaultFocus` and the checkout start, but no record query reads it. Everything that existed to pick or show runs is deleted: `Resolve`/`Resolved`, lanes, `pickThis`, `/api/focus/runs`, `loghorn.runs` and the runs source, the page's Runs mode and run segment, `here`'s This-run section. The SQL export resolves only range and bucket/band edges (`query.Edges`).

**Tech Stack:** Go (cgo, DuckDB), vanilla ES modules, `node --test` via `TestColumnsJS`, Playwright browser checks against `go run ./internal/web/demo`.

**Spec:** `docs/superpowers/specs/2026-12-08-focus-env-design.md` (sections "The focus", "Removed with runs", "The page", "`loghorn query`, `here`, `ui`", "Generated SQL", Delivery item 2). Read it and `CLAUDE.md` before your task; both are binding.

## Builds on plan 1

Plan 1 (`docs/superpowers/plans/2026-12-08-env-column.md`) lands first. This plan uses its names:

- Records: stored `_env` (`record.EnvDevApp` = `dev/app`, `record.EnvDevTest` = `dev/test`), `"vcs.repository.url.full"`, `"vcs.ref.head.name"` (both in `record.PromotedColumns`). Model views: `env_key` after `app_key`; the vcs columns read from storage.
- Index: `_instances.env_key` in the key `(kind, key, env_key)`; `all_instances` and `loghorn.instances` carry `env_key`; `loghorn.runs` groups by it.
- `query.FacetEnv` (`"env"`): `Column() == "env_key"`; never NULL (`""`/`*` = no constraint; `Validate` refuses `env: null`). `Focus.Env()`, `Focus.OnlyEnv()`, `Focus.RunsCond(envCol)`, `runsEnvColumn = "_env"`. `tests=only` → `env=dev/test` in `FocusFromValues`/`UnmarshalJSON`; `ParseFocusFlag` refuses `tests=`. `Resolved.Cond`/`ModelCond` add `_env = ?` / `env_key = '…'`.
- `DefaultFocus` and `Locate` set the focus's env (`dev/app` first, else newest); `locRow.env`.
- Page: pure module `internal/web/static/envs.js` (`ALL_ENVS = "*"`, `DEV_APP`, `DEV_TEST`, `envList`, `filterEnvs`, `defaultEnv`, `pickEnv`, `envFromParams`; tests in `internal/web/jstest/envs.test.mjs`); `focus.js` `loadEnvs`, `adoptEnv`, `renderEnvs`; `focus.constraints.env` holds the env, `"*"` for All (kept in the URL and `localStorage`, omitted by `focusJSON()`); header `#ctx-path` = `#ctx-app`, `#ctx-env` (`#env`, `#env-filter`), `#ctx-workspace`, `#ctx-run`; no `#ctx-scope`. `PICK_FIELDS` includes `env_key`.

If plan 1 shipped something under another name, use the shipped name.

## Decisions this plan makes (spec left them open)

- **"Since this checkout began"** is a From choice the page resolves at once to the worktree's first record time (`FacetPairs`' `first` for app + env + repo + branch, already loaded for the worktree box) and writes as an absolute `from`: no new range token, endpoint or server change.
- **No worktree:** an index pair with repo and branch both NULL is not a worktree: never listed, never constrained by `DefaultFocus`/`Locate`. A pair with only one NULL is listed (`(no branch)`).
- **Locate** still prefers serve's host and still matches a detached checkout by commit internally, but the focus it returns is env + repo + branch (a commit match takes that row's repo and branch); `Candidate.Host` goes.
- **Legacy facets in requests** (`host`, `service`, `commit`, `run`, `at`) are ignored for one release in focus JSON, URL parameters and `/api/focus/facets` lists; `-focus` refuses them with a message.
- **Runs favorites** (`source = "runs"`) already saved are skipped silently, not migrated.
- **SQL export samples** take `q.Columns` (no columns: `SELECT *`); an adaptive fill isn't reproduced.
- **"Nothing in this focus yet"** is shown when a focus is set and `streamTotal` is 0 (the relation, focus included, holds nothing at any time), replacing `result.focus.empty`.

## Global Constraints

- loghorn is public: no private app names in code, docs, tests or commit messages; use `shop`, `shop-api`.
- A focus is `app`, `env`, `repo`, `branch`, nothing else. Record conditions: `_env`, `"vcs.repository.url.full"`, `"vcs.ref.head.name"`; model-view conditions: `env_key`, `"vcs.repository.url.full"`, `"vcs.ref.head.name"`. A NULL constraint is `IS NULL`. No focus condition may read `attributes` or `_raw`, or `all_instances`.
- Old keys are read for one release and ignored: `run`, `at`, `host`, `service`, `commit` in focus JSON, URL parameters and remembered `localStorage` focus; `source: "runs"` in a `q`. (`tests=only` keeps plan 1's mapping to `env=dev/test`.) `-focus` naming them fails with a message saying what to use. The page's `"service"` alias of `app` (`appParam`) is unrelated and stays.
- Every page query that selects records by time keeps a case in `TestPageQueriesPushTimeDown` (`internal/store/pushdown_test.go`); the focus conditions must not stop the time filter reaching the scan.
- `query`'s help stays ≤ 30 lines; every `loghorn query -sql` example in help runs (`TestQueryUsageExamplesRun`); `topHelp` and README's `<!-- loghorn help -->` block stay equal (`TestReadmeUsageMatchesHelp`).
- Tests never reach a real serve or data folder (`LOGHORN_SOCKET`, `LOGHORN_DATA_DIR`, `HOME` at temp dirs; sockets under `os.MkdirTemp("/tmp", …)`).
- Page work follows CLAUDE.md's Web view rules: superseded loaders dropped (sequence numbers, nonzero guard), `navState`/`syncNav` for history, `[hidden]` rule kept, `preventDefault` on `mousedown` for buttons in redrawing controls. Rebuild before a browser check; demo on port 8797 with `HOME=$(mktemp -d)` (check `lsof -nP -iTCP:8797 -sTCP:LISTEN` first; kill only a demo you started).
- Every task ends with `go build ./... && go vet ./...` clean and its listed tests passing, then a commit of explicit paths.

## Review Focus

1. **Old links and remembered state** (`?run=this`, `?at=…`, `?host=…&service=…&commit=…`, `q` with `source:"runs"`, a remembered `loghorn.focus.<app>` holding those keys, a stored favorite with `source = "runs"`) open the page or answer the API without an error banner or 400, the dropped keys gone from the rewritten URL. Tests: Task 1 (`TestFocusJSONIgnoresLegacyKeys`), Task 4 (`legacy keys` node test + browser check), Task 6 (`TestRunsFavoriteSkipped`).
2. **NULL and awkward worktree values**: a branch or repo that is NULL (`IS NULL`, never `= NULL`), or holds `'`, `"`, or a newline, must give the same rows in RunSQL (bound) and in the generated SQL (literals). Test: Task 2 `TestFocusCondParity`.
3. **Pushdown and cost**: with a focus, every page statement still filters `_time` at each scan and no statement reads `attributes` for the focus. Tests: Task 2 pushdown cases and `TestFocusCondReadsNoJSON`.
4. **SQL export edges** equal the run's: graph with `auto` bucket over `from: all`, heatmap bands with no positive duration, an empty result (no rows: no starts). Test: Task 3 `TestEdgesMatchRunSQL`.
5. **The ordered focus group**: choosing All environments clears and disables the worktree box; switching environment drops a worktree the new environment doesn't list; an environment with no worktrees leaves the box empty and disabled; "since this checkout began" is disabled until a listed worktree is chosen. Tests: Task 5 node tests (`nextFocus`), Task 7 browser check.

---

### Task 1: Runs leave the focus (Go)

Delete This run, run keys, lanes and as-of; the focus still resolves through the index (id lists) until Task 2.

**Files:**
- Modify: `internal/query/focus.go`, `internal/query/resolve.go`, `internal/query/tosql.go` (focusNote only), `internal/store/focus.go`, `internal/store/facets.go`, `internal/web/focus.go`, `internal/web/server.go` (route, `FocusRule` use), `cmd_here.go`, `cmd_query.go` (flag text, stderr note)
- Delete tests: `internal/query/runs_parity_test.go`; the run/lane cases of `internal/query/resolve_test.go`, `internal/query/focus_test.go` (`TestFocusRuleApply`), `internal/web/focus_test.go` (`TestRunsEndpoint`), `cmd_here_test.go`
- Test: `internal/query/focus_test.go`, `internal/web/focus_test.go`, `cmd_here_test.go`

**Interfaces:**
- Consumes: plan 1's `query.Focus` (App, Constraints, Run, At).
- Produces:
  - `query.Focus` has no `Run` or `At`; `RunThis`, `RunAll`, `QuietAfter`, `LaneFacets`, `Run`, `Lane`, `Lanes`, `pickThis`, `laneRuns`, `InstanceRow.RunKey`, `Resolved.Since`, `FocusInfo.Since`, `query.FocusRule` and `Store.Runs` no longer exist. `query.ActiveWithin` stays.
  - `var LegacyFocusKeys = []string{"run", "at", "host", "service", "commit"}` in `internal/query/focus.go` (Task 2 retires the last three facets into it; list them now so the JSON reader is final). `UnmarshalJSON` and `FocusFromValues` skip a key in it that is not a current facet; `FocusFromValues` returns nil when only legacy keys (or only `service`, the app alias) are present.
  - `ParseFocusFlag` refuses `run=`/`at=` with `focus: run= was removed: filter on loghorn.run.id or service.instance.id, or set the range` (`at=` likewise, naming the range).
  - `GET /api/focus/runs` is gone (404).
  - `loghorn here -json` has no `thisRun` key.

- [ ] **Step 1: Write failing tests**
  - `TestFocusJSONIgnoresLegacyKeys` (`internal/query/focus_test.go`): `{"run":"this","at":"2026-01-01T00:00:00Z","branch":"main"}` unmarshals with no error to constraints `{branch: "main"}`; `MarshalJSON` of that focus is `{"branch":"main"}` (no `run`); `FocusFromValues(url.Values{"run": {"this"}})` is nil, nil.
  - `TestFocusFlagRefusesRun`: `ParseFocusFlag("run=this")` and `("at=2026-01-01T00:00:00Z")` fail; the error text contains `was removed`.
  - `TestRunsEndpointGone` (`internal/web/focus_test.go`, `httptest.NewServer`): `GET /api/focus/runs?app=shop` → 404.
  - `TestQueryIgnoresRun` (`internal/web/focus_test.go`): a `/api/query` whose focus carries `"run":"this"` answers 200 with the same `matched` as without it.
- [ ] **Step 2: Run** `go test ./internal/query/ ./internal/web/ -run 'Legacy|RefusesRun|RunsEndpointGone|IgnoresRun'` → FAIL.
- [ ] **Step 3: Implement.** In `Resolve` keep only the run-all path (every matching row). `focusWhere` drops the `first_time <= at` condition and `asOf` goes. `focusURL` writes `app` then the facets only. Counts' grouping in `server.go` uses the page focus directly (no `FocusRule`). `cmd_here.go`: delete `hereRun`, `thisRuns` and the `this run` lines; the usage drops "This run's runs". `cmd_query.go`: `-focus` usage example `env=dev/test,branch=main`; the stderr note becomes `loghorn: focus <focus> (this checkout)`. Delete every test of deleted code; fix the rest.
- [ ] **Step 4: Verify** `go build ./... && go vet ./... && go test ./internal/query/ ./internal/store/ ./internal/web/ && go test . -run 'Here|Query|Focus'` → PASS.
- [ ] **Step 5: Commit** `refactor(focus): remove This run, run keys and lanes`.

### Task 2: The focus is column conditions

**Review: full · Model: opus**

**Files:**
- Modify: `internal/query/focus.go`, `internal/query/sqlrun.go`, `internal/query/counts.go`, `internal/query/run.go` (`Result`), `internal/query/tosql.go` (`where`, `focusNote`, `SQLHeader`'s identity-column lines if they mention the focus), `internal/store/store.go` (`Query`, `Counts`, `aggregateWhere`), `internal/store/focus.go`, `internal/store/facets.go` (`DefaultFocus`, `Locate`, `Candidate`), `internal/web/focus.go` (`facetList`), `internal/duckstore/read.go` (Relation's comment), `cmd_here.go` (candidates print without host), `CLAUDE.md`
- Delete: `internal/query/focus_sql.go`, `internal/query/focus_sql_test.go`, `internal/query/resolve.go`, `internal/query/resolve_test.go`, `internal/query/tosql_focus_test.go` (rewrite as below)
- Test: `internal/query/focus_test.go`, `internal/query/tosql_focus_test.go` (new content), `internal/store/focus_test.go`, `internal/store/pushdown_test.go`, `internal/store/facets_test.go`, `internal/web/focus_test.go`

**Interfaces:**
- Consumes: Task 1's `query.Focus` (App, Constraints), `LegacyFocusKeys`.
- Produces:
  - `FacetEnv`, `FacetRepo`, `FacetBranch` only; `var Facets = []Facet{FacetEnv, FacetRepo, FacetBranch}` (the focus's order: environment, then worktree). `FacetHost`, `FacetService`, `FacetCommit`, `WorkspaceFacets` gone.
  - `func (f Facet) RecordColumn() string` — `_env`, `"vcs.repository.url.full"`, `"vcs.ref.head.name"`.
  - `func (f Facet) ModelColumn() string` — `env_key`, `"vcs.repository.url.full"`, `"vcs.ref.head.name"`.
  - `Facet.Column()` stays the `all_instances` column (`env_key`, `repo`, `branch`).
  - `func (f *Focus) Bound() (string, []any)` — `"" , nil` for nil `f` or no constraints; else the constraints in `Facets` order, `col = ?` / `col IS NULL`, joined by ` AND `.
  - `func (f *Focus) ModelCond() (string, error)` — same over `ModelColumn`, values as `quoteString` literals.
  - `func WorktreeFocus(app string, env, repo, branch *string) Focus` replaces `WorkspaceFocus`; repo and branch both nil → neither constrained (no worktree).
  - `func RunSQL(ctx context.Context, b Backend, s schema.Schema, q Query, now time.Time) (Result, error)` (no `rf`); the focus is `q.Focus` when `q.App` is one app (store sets `q.Focus.App`).
  - `func Counts(ctx context.Context, b Backend, s schema.Schema, source string, specs []CountSpec, from, to time.Time, f *Focus) ([]CountResult, error)`.
  - `Result.Focus`, `Result.Resolved`, `FocusInfo`, `Resolved`, `Resolve`, `InstanceRow`, `Store.ResolveFocus`, `resolveFocus`, `focusRows` gone. `ToSQL(q, s, r)` keeps its signature and takes the focus from `q`.
  - `focusNote(f Focus) string` → `-- focus: app=shop env=dev/test branch=main` (control characters replaced, as now; no counts, no time).
  - `store.Candidate` has no `Host`; `LocateResult.Focus` is a `WorktreeFocus` (commit steps: the matched row's repo and branch).
  - `facetList` silently skips `host`, `service`, `commit` (legacy, one release) instead of a 400.

- [ ] **Step 1: Write failing tests**
  - `TestFocusBound` (`internal/query/focus_test.go`): `{env:"dev/test", branch:nil}` → `_env = ? AND "vcs.ref.head.name" IS NULL`, args `["dev/test"]`; nil focus and empty constraints → `""`.
  - `TestFocusModelCond`: `{env:"dev/app", repo:"https://x/shop.git", branch:"it's"}` → `env_key = 'dev/app' AND "vcs.repository.url.full" = 'https://x/shop.git' AND "vcs.ref.head.name" = 'it''s'`.
  - `TestToSQLFocus` (`tosql_focus_test.go`, rewritten): a samples query for app `shop` with that focus prints `app_key = 'shop'`, the three conditions, and the note line `-- focus: app=shop env=dev/app repo=https://x/shop.git branch=it's`; no `IN (`, no `service.instance.id`.
  - `TestFocusCondParity` (`tosql_focus_test.go`, real DuckDB as `tosql_duckdb_test.go` does; unset `AI_AGENT`): records across two branches, one with no branch, one branch named `a'b"c` and one `x\ny`, envs `dev/app` and `dev/test`; for each focus (each branch, `branch: null`, env only, repo + branch) RunSQL's matched ids equal the ids of the generated SQL.
  - `TestFocusCondReadsNoJSON`: `Focus.Bound()` and `ModelCond()` text contain neither `attributes` nor `_raw`.
  - `pushdown_test.go`: replace the `focus` and `focus and range` cases' focus with `&query.Focus{App: "shop", Constraints: map[query.Facet]*string{query.FacetEnv: ptr("dev/app"), query.FacetBranch: ptr("main")}}`.
  - `internal/store/focus_test.go`: rewrite `TestQueryFocusWorkspace`/`Groups`/`ManyInstances` into `TestQueryFocusColumns` (records with no instance id, a pid only, a launch only and an instance id all match by their columns alone) and keep `TestCountsFocus`, `TestAggregateFocus` on the new focus.
  - `internal/store/facets_test.go`: `TestLocateFocusIsWorktree` (a detached checkout matched by commit focuses on that row's repo and branch; the focus has no host or commit key).
  - `internal/web/focus_test.go`: `TestFacetsSkipLegacy` — `pairs=host,repo,branch` answers 200 with pairs keyed by `repo`, `branch` only.
- [ ] **Step 2: Run** `go test ./internal/query/ ./internal/store/ ./internal/web/` → FAIL (undefined names).
- [ ] **Step 3: Implement.** In `RunSQL` and `Counts`, `q.Focus.Bound()` (or `f.Bound()`) is the relation's `cond` (it goes in the innermost `WHERE`, as `Relation` already places `cond`); `Counts` keeps the focus's app on the relation as now. `aggregateWhere` appends `f.Bound()` to the candidates' condition. `ToSQL.where` appends `ModelCond()` and the note when `q.Focus` is set and `q.App` is one app. Plan 1's `_env = ?` inside `Resolved.Cond`/`ModelCond` goes with them. The runs source keeps its own branch (`q.Focus.RunsCond(runsEnvColumn)` / `RunsCond("env_key")`, never `Bound`) until Task 6. `DefaultFocus` keeps plan 1's row order and returns `WorktreeFocus(app, &row.env_key, repo, branch)`; `Locate` keeps plan 1's env choice. `cmd_here.go`'s `others` line prints `<branch> · <repo name> (active 5m ago)`. Update `CLAUDE.md`: the `resolveFocus`/`query.Resolve` bullet becomes "a request's focus is `Focus.Bound` (records) / `Focus.ModelCond` (generated SQL); a new record query puts `q.Focus.Bound()` in its relation's cond"; the "Generated SQL holds a **resolved** focus" bullet becomes "generated SQL holds the focus as literal column comparisons over the model views".
- [ ] **Step 4: Verify** `go build ./... && go vet ./... && go test ./internal/query/ ./internal/store/ ./internal/web/ ./internal/duckstore/ && go test . -run 'Here|Query|Focus|UI'` → PASS, including `TestPageQueriesPushTimeDown`.
- [ ] **Step 5: Commit** `feat(focus): environment and worktree as column conditions, no id lists`.

### Task 3: The SQL export resolves only its edges

**Review: full**

**Files:**
- Modify: `internal/query/sqlrun.go` (share the graph/heatmap bounds statements), `internal/query/tosql.go` (doc of `r`), `internal/store/store.go`, `internal/web/server.go` (`runQuery`)
- Create: `internal/query/edges.go`
- Test: `internal/query/edges_test.go`, `internal/store/pushdown_test.go`, `internal/web/sql_test.go` (or the file holding `/api/query` format tests)

**Interfaces:**
- Consumes: Task 2's `RunSQL` signature and `Focus.Bound`.
- Produces:
  - `func Edges(ctx context.Context, b Backend, s schema.Schema, q Query, now time.Time) (Result, error)` in `internal/query/edges.go`: validates `q`; resolves the range (`From`, `To`, `To` = now when open, as RunSQL); `View`; for samples `Columns` = `q.Columns` as `Column{Path}` (none → ToSQL's `*`); for graph `Graph{Bucket, BucketSeconds, Starts}` from the same `timeBounds` statement RunSQL's graph sends, then `axis`; for heatmap `Heatmap{Bucket, BucketSeconds, Starts, Bands}` from the same bounds statement RunSQL's heatmap sends (factor it into `func (x *sqlRun) heatBounds() (skipped int64, lo, hi float64, first, last time.Time, n int64, err error)` used by both). Table and samples send no statement; graph and heatmap send exactly one. No count statement.
  - `func (s *Store) Edges(ctx context.Context, sch schema.Schema, q query.Query, now time.Time) (query.Result, error)` — same read lock, read-only transaction and `focusOf` as `Store.Query`.
  - `/api/query` with `format: "sql"` calls `Store.Edges`, never `Store.Query`.

- [ ] **Step 1: Write failing tests**
  - `TestEdgesMatchRunSQL` (`edges_test.go`, real backend as the graph/heatmap tests use): for graph `Bucket: "auto"` with `From: "all"`, graph `1h` over a relative range, heatmap over all, heatmap whose spans all have duration 0, and a range that matches nothing: Edges' `Graph.Bucket`/`Starts` and `Heatmap.Bucket`/`Starts`/`Bands` equal RunSQL's; `ToSQL(q, s, &edges) == ToSQL(q, s, &run)` for those queries and for table and a samples query with `Columns` set.
  - `TestEdgesStatements` (recording `Backend` wrapper): samples and table → 0 statements; graph and heatmap → 1, and it contains no `GROUP BY`.
  - `pushdown_test.go`: cases `edges graph` and `edges heatmap` run `s.Edges` instead of `s.Query` (add a `edges bool` field to the case struct) and check every statement as the others.
  - `TestQuerySQLFormatSkipsRun` (web): `/api/query` with `format:"sql"` on a graph answers 200 with `WITH matched AS`; with `store`'s `queryBackend` recording, no statement contains `count(*) FROM r`.
- [ ] **Step 2: Run** `go test ./internal/query/ -run Edges` → FAIL.
- [ ] **Step 3: Implement** as in Interfaces; `writeSQL` takes the Edges result.
- [ ] **Step 4: Verify** `go build ./... && go vet ./... && go test ./internal/query/ ./internal/store/ ./internal/web/ && go test . -run 'ToSQL|SQL|Query'` → PASS.
- [ ] **Step 5: Commit** `feat(sql): -to-sql resolves only range and bucket edges, not the data query`.

### Task 4: The page has no runs

**Files:**
- Modify: `internal/web/static/app.js`, `internal/web/static/focus.js`, `internal/web/static/nav.js`, `internal/web/static/index.html`, `internal/web/static/app.css`, `internal/web/static/columns.js` (`stateKey` / anything naming runs), `CLAUDE.md` (Web view bullets naming Runs mode, `runsCrumb`, "never for Runs", "A push in Runs mode")
- Modify also: `internal/web/static/envs.js`
- Test: `internal/web/jstest/envs.test.mjs`

**Interfaces:**
- Consumes: Task 1 (server ignores `run`, `at`; no `/api/focus/runs`; no `result.focus`).
- Produces:
  - No Runs mode button, `SOURCES = ["otel", "log"]`; no run segment (`#ctx-run`, `#run`, `#run-clear`), no `loadRuns`, `renderRuns`, `noteSince`, `focusRun`, `pickRunRow`, `syncFilterWorkspace` / `#filter-ws`, `runsCrumb`, `RUNS_*`, `runsColumns`, `withPick`/`takePick`, `focusInfo`.
  - `export function dropLegacyFocus(params: URLSearchParams): boolean` in `envs.js` (pure): deletes `run` and `at` (after `envFromParams` has read `tests`, which it also deletes), and reports whether it deleted anything. `focus.js` calls it on URL parameters and on a remembered `loghorn.focus.<app>` value before reading them; the page rewrites the URL (`replaceState`) when the URL had any.
  - A `q` with `source: "runs"` opens Spans with that query's range (its runs-only columns and filters dropped).
  - `focusFromParams(p)` no longer requires `run=` to see a focus: any facet parameter makes one.

- [ ] **Step 1: Write failing node tests** in `envs.test.mjs`: `dropLegacyFocus(new URLSearchParams("app=shop&run=this&at=2026-01-01T00:00:00Z&branch=main"))` returns true and leaves `app=shop&branch=main`; with `app=shop&branch=main` it returns false and changes nothing.
- [ ] **Step 2: Run** `go test ./internal/web/ -run TestColumnsJS` → FAIL.
- [ ] **Step 3: Implement** the deletions and `dropLegacyFocus`; the header's path becomes the focus group without the run segment; `restoreState` and `saveURL` lose their Runs branches; `nav.js` keeps the trace and aggregate crumbs only.
- [ ] **Step 4: Verify** `go test ./internal/web/` → PASS; `grep -n -E 'Runs mode|source === "runs"|runsCrumb|data-source="runs"|ctx-run' internal/web/static/*.js internal/web/static/index.html internal/web/static/app.css` prints nothing.
- [ ] **Step 5: Browser check** (demo on 8797, Playwright): no Runs button or run segment; open `/?app=shop&run=this&at=2026-01-01T00:00:00Z` → no banner, URL rewritten without `run`/`at`; open `/?q={"app":"shop","source":"runs"}` → Spans, no banner; Back/Forward between a trace and the list still work. Screenshot the header.
- [ ] **Step 6: Commit** `feat(web): the page has no runs`.

### Task 5: The worktree box

**Files:**
- Modify: `internal/web/static/focus.js`, `internal/web/static/envs.js`, `internal/web/static/app.js` (focus wiring, empty-result note), `internal/web/static/index.html`, `internal/web/static/app.css`, `CLAUDE.md` (the "page's focus is not in `q`" bullet: parameters `app`, `env`, `repo`, `branch`)
- Test: `internal/web/jstest/envs.test.mjs`

**Interfaces:**
- Consumes: Task 2 (`/api/focus/facets?pairs=repo,branch&app=&focus={"env":…}` returns `{pairs: [{values: {repo, branch}, n, first, last, active}]}`), Task 4 (`dropLegacyFocus`), plan 1's `loadEnvs`/`adoptEnv`/`renderEnvs`/`pickEnv`.
- Produces (pure, in `envs.js`, DOM-free):
  - `export const FOCUS_FACETS = ["env", "repo", "branch"]`.
  - `export function nextFocus(focus, part, value, worktrees): {env?, repo?, branch?}` — the ordered rule: `part` is `"env"` or `"worktree"`; `value` is `ALL_ENVS` (env) or null (All worktrees). All environments clears repo and branch; a new env keeps the worktree only when `worktrees` (the new env's pairs) lists it; a worktree sets both repo and branch (NULL kept as null).
  - `export function worktreeLabels(pairs): string[]` — branch, `(no branch)` for null; `· <repo name>` added when two listed pairs share a branch; a pair with both null is not a worktree and is filtered out before (`isWorktree(values)`).
  - `dropLegacyFocus` also deletes `host`, `service` (only when it is not the sole app alias, i.e. `app` is present), `commit`.
- In `focus.js`: `export function currentWorktree(): {values, first, last} | null` — the listed pair the focus names, else null (Task 7 reads `first`).
- Header: `app › env › worktree` in one boxed group (`#ctx-path`); the worktree select `#worktree` in `#ctx-worktree` (replaces plan 1's `#ctx-workspace`, `#workspace` and `#workspace-others`) lists the env's worktrees newest first, then All worktrees; disabled and empty under All apps, All environments, or an env with none. The no-branch banner shows when the env is `dev/*` and the app has no worktree in it.
- The empty-result note uses `emptyText()` when a focus is set and `result.streamTotal === 0` ("Nothing from <branch> in <env> yet"), as `focusInfo.empty` did.

- [ ] **Step 1: Write failing node tests**: `nextFocus({env:"dev/app", repo:"r", branch:"main"}, "env", "*", [])` → `{env:"*"}`; `… "env", "dev/test", [{values:{repo:"r", branch:"main"}}]` keeps repo and branch; with `[]` drops them; `"worktree", {repo:null, branch:"x"}` → `{env:"dev/app", repo:null, branch:"x"}`; `"worktree", null` → `{env:"dev/app"}`. `worktreeLabels` for `main`/r1, `main`/r2, `null`/r1 → `["main · r1", "main · r2", "(no branch)"]`. `dropLegacyFocus("app=shop&host=h&service=s&commit=c&branch=main")` → `app=shop&branch=main`; `"service=shop"` alone unchanged.
- [ ] **Step 2: Run** `go test ./internal/web/ -run TestColumnsJS` → FAIL.
- [ ] **Step 3: Implement**; `focus.js` keeps `loadWorkspaces`' sequence-number pattern (rename to `loadWorktrees(app, mine)`), and an env change reloads the worktrees before applying `nextFocus`.
- [ ] **Step 4: Verify** `go test ./internal/web/` → PASS.
- [ ] **Step 5: Browser check** (demo on 8797 with spans of app `shop` over two branches in `dev/app` and one in `dev/test`, plus records with no branch): worktree box lists two worktrees in `dev/app`; picking `dev/test` keeps a shared worktree, drops one it lacks; All environments empties and disables the worktree box; `/?app=shop&host=h&commit=c&branch=main` loads without a banner and the URL loses `host` and `commit`. Screenshot the focus group in each state.
- [ ] **Step 6: Commit** `feat(web): focus group app › environment › worktree`.

### Task 6: Runs leave the server and the SQL surface

**Files:**
- Delete: `internal/duckstore/runs.go`, `internal/duckstore/runs_test.go`, `internal/query/runs_sqlrun_test.go`, `internal/store/runs_test.go`, `internal/web/runs_test.go`
- Modify: `internal/duckstore/model.go` (no `runsView`), `internal/duckstore/read.go`, `internal/record/span.go` (`SourceRuns`, `RunsJSONSQL`), `internal/query/query.go` (`ParseQuerySource`), `internal/query/sqlrun.go`, `internal/query/counts.go`, `internal/query/tosql.go` (runs branches, `runsTie`, `runsOrder`, `SQLHeader`'s `loghorn.runs` lines), `internal/schema/saved.go`, `internal/store/sql.go`, `internal/store/store.go` (`Schema`), `internal/web/server.go` (`noRuns`, schema and count branches), `help_topics.go` (`runs` topic → `focus`), `README.md` (mentions of `loghorn.runs`), tests that name runs (`cli_query_e2e_test.go`, `cmd_query_sql_test.go`, `internal/store/sql_test.go`, `internal/store/sql_favorites_test.go`, `internal/duckstore/model_test.go`)
- Test: `internal/store/sql_favorites_test.go`, `internal/web/favorites_test.go`, `cmd_query_sql_test.go`

**Interfaces:**
- Consumes: Task 4 (the page never asks for `source=runs`).
- Produces:
  - `record.SourceRuns`, `RunsJSONSQL`, `duckstore.RunsFields`, `runsRelation`, `loghorn.runs`, `Focus.RunsCond`, `runsEnvColumn`, `Focus.OnlyEnv` (once unused), `sqlRun.runs`, `sqlBuilder.runs` gone; `ParseQuerySource("runs")` is false, so `/api/query` answers `unknown source "runs"` (400).
  - A stored favorite with `source = "runs"`: not listed by `/api/favorites`, no row in `loghorn.favorites`, no view; never an error.
  - Help topic `focus` (summary: `the focus: app, environment, worktree; one process or one run as a filter`) replaces `runs`: what a focus is and how `ui`/`query`/`here` fill it from the checkout; `-focus env=…,repo=…,branch=…`; environments (`dev/app`, `dev/test`; `env_key` in the views, `loghorn.instances` per environment); a worktree's records in SQL (`WHERE app_key = 'shop' AND env_key = 'dev/app' AND "vcs.ref.head.name" = 'main'`); one process (`"service.instance.id" = '…'`) or one `loghorn run` (`"loghorn.run.id" = '…'`, its ids from `SELECT DISTINCT "loghorn.run.id" … ORDER BY …`) as filters; `-focus` no longer takes `run=`, `at=`, `host=`, `service=`, `commit=`. The `incident` topic's step 6 uses an env + branch condition instead of the `run_key` join. Every `-sql` example runs against the e2e fixture.

- [ ] **Step 1: Write failing tests**: `TestRunsFavoriteSkipped` (`sql_favorites_test.go` and `favorites_test.go`): a book holding a global favorite with `source = "runs"` and saved columns → `/api/sql` `SELECT count(*) FROM loghorn.favorites` counts the others only, no view for it, and `/api/favorites?source=otel` answers 200 without it. `TestRunsSourceRefused` (web): `/api/query` with `source:"runs"` → 400 `unknown source "runs"`. Update `TestQueryUsageExamplesRun`'s topic list (`focus` instead of `runs`).
- [ ] **Step 2: Run** `go test ./internal/store/ ./internal/web/ -run 'RunsFavorite|RunsSource'` → FAIL.
- [ ] **Step 3: Implement** the deletions and the new topic; `loghorn help runs` prints `unknown topic` with the topic list (as any unknown topic does).
- [ ] **Step 4: Verify** `go build ./... && go vet ./... && go test ./... ` → PASS (includes `TestQueryUsageExamplesRun`, the 30-line cap, `TestReadmeUsageMatchesHelp`); `grep -rn 'loghorn\.runs\|SourceRuns' --include='*.go' --include='*.md' . | grep -v docs/superpowers` prints nothing.
- [ ] **Step 5: Commit** `refactor: remove loghorn.runs and the runs source; help topic focus`.

### Task 7: Since this checkout began, and Copy link

**Files:**
- Modify: `internal/web/static/app.js` (From control, header, Save dialog's `setDialogRange`), `internal/web/static/columns.js`, `internal/web/static/index.html`, `internal/web/static/app.css`
- Test: `internal/web/jstest/columns.test.mjs`

**Interfaces:**
- Consumes: Task 5's `currentWorktree()` (`first`), `copyText` from `copy.js`.
- Produces (pure, `columns.js`):
  - `export function exactRange(range, result, nowISO): {from, to}` — the Save dialog's Absolute conversion moved out of `setDialogRange` (which now calls it): `from` = "" for `all`, else the result's resolved `from`; `to` = the result's resolved `to`, else `nowISO`; a `0001-…` time counts as unresolved.
  - `export function linkWithRange(href, range): string` — `href` with `q`'s `range` replaced, every other parameter kept.
- From control: an option "since this checkout began" (value `checkout`, never stored) enabled when `currentWorktree()` is non-null with a non-zero `first`; choosing it sets `state.range.from` to that RFC 3339 time and marks the change pending like any range edit. The option's title names the worktree and time.
- Copy link: a header button `#copy-link` beside the breadcrumb. With a relative range a small menu: `Copy link (last 1h)` (the URL as is) and `Copy link (exact times 14:02–15:02)` (`linkWithRange(location.href, exactRange(state.range, lastResult, now))`, disabled until a result for the current query arrived); with an absolute range one action. Copies through `copyText`; the button shows "Copied" briefly.

- [ ] **Step 1: Write failing node tests**: `exactRange({from:"1h",to:"now"}, {from:"2026-12-08T14:02:00Z", to:"2026-12-08T15:02:00Z"}, "X")` → those two; `{from:"all"}` → `from: ""`; result `to` `0001-01-01T00:00:00Z` → `to: "X"`. `linkWithRange("http://h/?app=shop&q=%7B%22range%22%3A%7B%22from%22%3A%221h%22%7D%7D&env=dev%2Fapp", {from:"a", to:"b"})` keeps `app` and `env` and its `q` parses to `range {from:"a", to:"b"}`.
- [ ] **Step 2: Run** `go test ./internal/web/ -run TestColumnsJS` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Verify** `go test ./internal/web/` → PASS.
- [ ] **Step 5: Browser check** (Task 5's demo): with a worktree picked, "since this checkout began" sets From to its first record's time and Apply turns green; under All worktrees it is disabled; Copy link (exact times) pasted into a new tab opens the same rows with an absolute range; the relative entry keeps `1h`. Screenshot the menu.
- [ ] **Step 6: Commit** `feat(web): since this checkout began, and Copy link`.

### Task 8: `here`, `query`, `ui` and README speak the new focus; dead code

**Files:**
- Modify: `cmd_here.go`, `cmd_query.go`, `cmd_ui.go`, `dispatch.go` (`topHelp`, `migrations` if `-focus` keys belong there), `README.md`, `CLAUDE.md` (any remaining run/This-run/lane wording), files `golangci-lint … unused` names
- Test: `cmd_here_test.go`, `cmd_query_test.go`, `dispatch_test.go`

**Interfaces:**
- Consumes: Task 2's `LocateResult` (`WorktreeFocus`, `Candidate` without host), Task 6's `focus` topic.
- Produces:
  - `loghorn here` text: `git` lines (repo, branch, commit) as now; `app`; `env <env_key>`; `worktree <branch> · <repo>` or `(no worktree)`; `match <step words>`; `others` (other worktrees of the app in that env); `url`. `-json`: `{"app", "env", "focus", "others", "url", "git"…}` with no `thisRun` and no host.
  - `query -focus` usage and the `query` help text: "Inside a git checkout, a URL with no focus reads the checkout's worktree in its environment" (≤ 30 lines); `ui` help: "its app, its environment, this worktree" (no "this machine", no "all runs").
  - `query` with `-focus env=x` and no `repo`/`branch` inside a checkout keeps only what `-focus` names (the URL's or flag's focus wins, as now).

- [ ] **Step 1: Write failing tests**: `TestHereTextShowsEnvAndWorktree` (a located focus `{env:"dev/app", repo, branch:"main"}` prints lines starting `env      dev/app` and `worktree main · shop`, and no `host` or `this run` line); `TestHereJSONNoRunsOrHost`; `TestQueryFocusFlagHelp` (`loghorn query -h` mentions `env=` and not `run=`); update `TestUIHelp` wording.
- [ ] **Step 2: Run** `go test . -run 'Here|FocusFlagHelp|UIHelp'` → FAIL.
- [ ] **Step 3: Implement**; edit `topHelp` and README's block together.
- [ ] **Step 4: Dead code:** run `golangci-lint run --no-config --default=none -E unused --tests=false ./internal/...` and delete what it lists until it prints nothing; grep comments for the deleted names (`Resolve`, `Resolved`, `pickThis`, `Lanes`, `RunKey`, `run_key` where it described runs, `This run`, `Runs mode`, `loghorn.runs`) in `*.go`, `*.js`, `CLAUDE.md`, `README.md` and fix them (`docs/superpowers/` history stays).
- [ ] **Step 5: Verify** `go build ./... && go vet ./... && go test ./...` → PASS; the lint prints nothing.
- [ ] **Step 6: Commit** `feat(cli): here, query and ui show the environment and worktree`.
