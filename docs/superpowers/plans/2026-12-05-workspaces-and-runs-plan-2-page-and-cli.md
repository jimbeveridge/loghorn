# Workspaces and runs, plan 2: the focus in the page and the CLI; `this-run` retired — Implementation Plan

> **For agentic workers:** executed with the orchestrating-plans skill; one runner per task. Steps use checkbox (`- [ ]`) syntax.

**Goal:** The page and CLI open on the right thing for someone working in one worktree. A request without a focus means the most recently active workspace's This run. The page gains Workspace and Run rows. `loghorn ui` and `query` inside a repo send that repo's focus, and `loghorn here` prints it. The `this-run` range, the `this_run_*` SQL macros and `runStart` are gone.

**Architecture:** Plan 1 built the index (`all_instances`), `query.Focus`/`Resolve`/`Lanes` and `Store.ResolveFocus`, and made queries, counts and the aggregate view take a focus. This plan adds the focus endpoints (`/api/focus/facets`, `/runs`, `/locate`) over the index and serve's host in `/api/session`. The server fills in the default focus when a request has none. The page keeps its focus outside `q`: as URL parameters, remembered per app, and sent with every request. A shared Go helper turns the current directory into a focus through `/api/focus/locate`, for `ui`, `query` and `here`.

**Tech Stack:** Go, vanilla JS modules (`internal/web/static/`), git CLI.

**Spec:** `docs/superpowers/specs/2026-12-04-workspaces-and-runs-design.md` — §4 (page, "Opening from a repo", `loghorn here`, `query` in a repo, All apps, aggregate), §5, §6 (removals), §8 (the user-facing run concept goes). Plan 1 (`docs/superpowers/plans/2026-12-05-workspaces-and-runs-plan-1-index-and-focus.md`) must be done.

## Global Constraints

- Everything in plan 1's Global Constraints holds here too: straight to main, staged files only, public repo, test isolation, `httptest.NewServer`, `json.Number`, the constants `QuietAfter`, `ActiveWithin`, `PidGap`.
- `topHelp` and README's `<!-- loghorn help -->` copy change together (`TestReadmeUsageMatchesHelp`).
- Page (CLAUDE.md, Web view): every new async loader takes a sequence number and drops a superseded answer, and its callers bail out. New controls are `.sb-field` rows (`.sb-l` label, `.sb-body`). A button inside a control that redraws on blur `preventDefault`s on `mousedown`. Keep `[hidden]{display:none!important}`. Per-app state (the remembered focus) is read and written for `state.app` only; under All (`*`) it is not written.
- Page checks: rebuild or re-run the demo after editing static files, make sure the server you start is the one listening (`lsof -nP -iTCP:<port> -sTCP:LISTEN`), and point `HOME` at a temp dir. If the shared Playwright browser is locked, use standalone headless Playwright in the scratchpad.
- Never assume ports 4380/4318 in a client: find serve through its socket and `/api/session`.
- `cmd_run.go` startup ordering is unchanged. `ui`, `query` and `here` never start serve.

## Calls made in this plan (Jim may correct)

1. **The page's focus lives outside `q`**: as the URL parameters `host`, `repo`, `branch`, `env`, `service`, `commit`, `run` and `at` (an empty value is NULL), remembered per app in `localStorage` under `loghorn.focus.<app>` as that parameter string, and sent as `q.focus` / `?focus=`. A URL "has a focus" when it has `run=`. The page always writes `run`.
2. **All workspaces** is the URL focus with `run` and no host/repo/branch. The workspace picker's choices are `host × repo × branch` pairs from `/api/focus/facets?pairs=host,repo,branch`, with the focus's other constraints kept.
3. **Workspace labels**: `<branch> @ <host>`, or `<host> (no branch)`. When two listed workspaces share branch and host, the repo's last path element is added: `main @ laptop · shop`. The full repo is in the title.
4. **`<Many>` text**: `<Many> · <w> worktrees, <h> hosts`, where `w` counts distinct `(repo, branch)` and `h` distinct hosts among the pairs. A count of 1 is left out (`<Many> · 3 worktrees`).
5. **The "(no branch)" banner** shows whenever the selected workspace has a NULL branch, not only when `ui` opened it. It reads: `This app sends no git branch, so its worktrees mix here. To tell them apart, start it with OTEL_RESOURCE_ATTRIBUTES=vcs.repository.url.full=$(git remote get-url origin),vcs.ref.head.name=$(git branch --show-current)`.
6. **Detached HEAD** locates by `repo + commit`, then `commit` with a NULL repo, then "(no branch)" on the host. It opens with `commit=<sha>&run=all`.
7. **`ui` outside serve's host spelling**: `ui` sends the host serve reports (`/api/session`'s `host`), never its own guess (spec §4 step 2).
8. **Old saved `this-run`** decodes as `all` everywhere: `Range.Resolve`, ToSQL, the page's `applyQuery`, `decodeQ`. Saved files are not rewritten.
9. **The empty-focus message** (`Nothing from <branch> on <host> yet`) shows whenever a result's `focus.empty` is true and the focus has a branch and a host. With a host but no branch it reads `Nothing from <host> (no branch) yet`. Otherwise it is the usual "No records found".

## Review Focus

1. **Old links, saved queries and favorites with `this-run`**, old clients reading `/api/session` without `runStart`, and v1 favorites converted after this change. They open as From `all` with the focus untouched, and nothing errors. Tests: task 2 `TestRangeThisRunIsAll`, `TestToSQLThisRunIsAll`, `TestBuiltinsRangeAll`, `TestConvertWritesAll`; the page check in task 2.
2. **Switching app** while a focus for another app is remembered or in the URL, and a slow facets or runs answer for the previous app. The new app gets its own remembered focus or the default, and a superseded answer never redraws the rows. Tests: task 3's loader sequence check and its page check.
3. **Under All apps** the focus rows are disabled. `/api/query`, `/api/favorites` and `/api/aggregate` with app `*` and any focus apply no filter and no default. Tests: task 1 `TestDefaultFocusNotUnderAll`; the page check in task 4.
4. **`ui` / `here` / `query` in unusual checkouts**: no `origin` remote, a detached HEAD, a worktree (`.git` file), a subdirectory of the repo, outside git, git not installed, and serve not running (exit 1 with `downMessage`). Tests: task 5 `TestRepoFocus*`, task 6 `TestHere*`.
5. **A focus that matches nothing yet** (a new branch, an app that hasn't sent anything). The page shows "Nothing from `<branch>` on `<host>` yet", and the first records appear on the next refresh with no reload. Tests: task 1 `TestLocateNothing`; the page check in task 4.

---

### Task 1: Focus endpoints, serve's host, and the default focus

**Review: full** (changes what every request without a focus selects).

**Files:**
- Create: `internal/store/facets.go`, `internal/web/focus.go`
- Modify: `internal/store/focus.go`, `internal/web/server.go` (session `host`, routes, default focus in `query`, `listFavorites` and `aggregate`), `internal/serve/serve.go` (`web.Options.Host`), `internal/sock/sock.go` (`Session.Host`), `internal/web/demo/main.go` (`Host: "demo"`)
- Test: `internal/store/facets_test.go`, `internal/web/focus_test.go`, `internal/web/server_test.go`, `internal/web/favorites_test.go`

**Interfaces:**
- Consumes: plan 1's `query.Focus`, `FocusFromValues`, `WorkspaceFocus`, `Lanes`, `FocusRule.Apply`, `Focus.Key`, `ActiveWithin`; `Store.ResolveFocus`; `Store.Query`/`Counts`/`AggregateRecords` taking a focus.
- Produces:
  - `web.Options.Host string`. `/api/session` gains `"host"`. `sock.Session.Host string` `json:"host,omitempty"`.
  - Store:
    - `type FacetValue struct { Value *string; N int64; First, Last time.Time; Active bool }`.
    - `type FacetPair struct { Values map[query.Facet]*string; N int64; First, Last time.Time; Active bool }`.
    - `func (s *Store) FacetValues(ctx context.Context, f query.Focus, facets []query.Facet) (map[query.Facet][]FacetValue, error)` and `func (s *Store) FacetPairs(ctx context.Context, f query.Focus, facets []query.Facet) ([]FacetPair, error)`: one `GROUP BY` on `all_instances` under `f`'s app and constraints. Latest `Last` first; `Active` when `Last ≥ now − ActiveWithin`.
    - `func (s *Store) Runs(ctx context.Context, f query.Focus) ([]query.Lane, error)` (`query.Lanes` over the candidate rows).
    - `func (s *Store) DefaultFocus(ctx context.Context, app string) (*query.Focus, error)`: the `{host, repo, branch}` of the most recent `last_time` row of `app`, as `WorkspaceFocus`; nil when the app has no rows.
    - `type LocateRequest struct { Repo, Branch, Commit, Host, App string }`.
    - `type LocateResult struct { Step string; App string; Focus query.Focus; Candidates []Candidate }`, with `Step` one of `"repo+branch"`, `"branch"`, `"repo+commit"`, `"commit"`, `"no-branch"`, `"none"`.
    - `type Candidate struct { App string; Host, Repo, Branch *string; Last time.Time; Active bool }`.
    - `func (s *Store) Locate(ctx context.Context, r LocateRequest) (LocateResult, error)`: the steps of spec §4.3, or call 6 when `Branch == ""`. Within a step it prefers `Host`, then the latest `Last`. The focus carries the matched row's host, repo (NULL included) and branch, with `run: this`; the commit steps carry `{host, repo, commit}` with `run: all`. `"none"` gives `App = r.App` (else `"default"`) and `{host: r.Host, repo: r.Repo or absent, branch: r.Branch}`. `Candidates` are the other workspace rows of the matched app (or of every app for `"none"`): up to 10, latest first.
  - Endpoints. Each takes `app=` and an optional `focus=<JSON>`. A bad app or focus → 400.
    - `GET /api/focus/facets?app=&focus=&facets=host,env` → `{"facets":{"host":[{"value":"laptop","n":12,"first":"…","last":"…","active":true}],…}}`, where `value` may be `null`. Without `facets=` it lists every facet the focus leaves unconstrained. With `pairs=host,repo,branch` it answers `{"pairs":[{"values":{"host":"laptop","repo":null,"branch":"main"},"n":…,"first":…,"last":…,"active":…}]}` instead.
    - `GET /api/focus/runs?app=&focus=` → `{"lanes":[{"facets":{"host":…,"repo":…,"branch":…,"env":…,"service":…},"runs":[{"key":"…","commit":"9c01e2f…","first":…,"last":…,"n":…,"instances":2,"thisRun":true}]}]}`.
    - `GET /api/focus/locate?repo=&branch=&commit=&host=&app=` → `{"step":"repo+branch","app":"shop","focus":{…},"candidates":[{"app":…,"host":…,"repo":…,"branch":…,"last":…,"active":…}],"url":"/?app=shop&host=…&repo=…&branch=…&run=this"}`, where `url` is the app plus `Focus.Values()`, host-less.
  - Default focus: `func (s *server) focusFor(ctx context.Context, app string, f *query.Focus) (*query.Focus, error)`. A nil `f` with a single app (not `""`, not `*`) gives `DefaultFocus(app)`; `*` gives nil whatever `f` is; otherwise `f`. `/api/query`, `/api/favorites` and `/api/aggregate` use it.
  - Favorite counts: `listFavorites` computes each counted favorite's effective focus `query.FocusRule{}.Apply(page)` (the page's focus after `focusFor`), groups the specs by `Focus.Key()`, and makes one `Store.Counts` call per group. There is one group in this release; the grouping is there for the next design's rules.

- [ ] **Step 1: Write failing tests** (records with resource identity through `Store.Add`; handler tests on `httptest.NewServer`)
  - `TestFacetPairs`: workspaces `main@laptop` (active), `fix-bids@laptop` (last record 10 minutes ago) and `main@ci` (NULL repo) → three pairs, latest first, active flags right, repo `null` kept.
  - `TestFacetValuesUnconstrained`: focus `{host: laptop}` → facets lists `repo`, `branch`, `env`, `service` and `commit`, not `host`.
  - `TestRunsEndpoint`: two lanes, `thisRun` marks one run per non-quiet lane.
  - `TestLocateRepoBranch`, `TestLocateBranchOnly` (the data has a NULL repo → focus carries `"repo": null`), `TestLocateNoBranch` (only a NULL-branch workspace on the host), `TestLocateDetached` (commit), `TestLocatePrefersHost` (the same repo and branch on `ci` and `laptop` → `laptop` when the request names it).
  - `TestLocateNothing`: no match, `app=shop` → step `none`, app `shop`, focus `{host, repo, branch, run: this}`, and the URL encodes them.
  - `TestDefaultFocus`: a query without a focus for app `shop` → only the most recently active workspace's This run. `TestDefaultFocusNotUnderAll`: app `*` → every record.
  - `TestSessionHost`: `/api/session` has `host`.
  - `TestFavoritesCountedInFocus`: counts with no `focus=` use the default focus; with `focus=` they use it.

- [ ] **Step 2: Run** `go test ./internal/store/ ./internal/web/ -run 'Facet|RunsEndpoint|Locate|DefaultFocus|SessionHost|CountedInFocus' -count=1` → FAIL.

- [ ] **Step 3: Implement** as in Interfaces.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` → PASS.

- [ ] **Step 5: Commit** `feat(web): focus endpoints (facets, runs, locate), serve's host, and the workspace as the default focus`

---

### Task 2: Retire `this-run`, the run macros and `runStart`

**Files:**
- Modify: `internal/query/query.go` (`Range.Resolve(now time.Time)`), `internal/query/sqlrun.go` (`RunSQL` drops `runStart`), `internal/query/tosql.go` (`thisRunNote`, the `this-run` case, the macros line in `SQLHeader`), `internal/duckstore/model.go` (`ModelDDL(tables)`, drop `LatestRun`), `internal/store/store.go`, `internal/store/open.go`, `internal/store/sql.go` (drop `runStart`, `RunStart`, `Info.RunStart`), `internal/serve/serve.go`, `internal/web/server.go` (`sessionJSON.RunStart` gone), `internal/favorites/builtins.go`, `internal/favorites/convert.go`, `cmd_query.go` (`decodeQ`, help), `internal/web/static/app.js` (`DEFAULT_FROM = "all"`, `FROM_PRESETS`, `applyQuery`, `relativeRange`, `renderHeader`), `internal/web/static/index.html` (drop the `this-run` option), `README.md` (stop mentioning `loghorn.run.id` and the macros)
- Test: the existing tests of the removed behaviour are deleted or rewritten (`runid_test.go`, the `TestModelMacros`-style tests, `this-run` cases in `query_test`, `tosql_test`, `cmd_query_test`, `favorites` tests)

**Interfaces:**
- Produces:
  - `func (r Range) Resolve(now time.Time) (from, to time.Time, err error)`: `this-run` is read as `all`. The error text drops `this-run`: `want all, a relative time such as 1d or 3.7h, or RFC 3339`.
  - `RunSQL(ctx, b, s, q, now time.Time, rf *Resolved)`. `ModelDDL(tables []ModelTable) []string` keeps the `loghorn` schema, `loghorn.tables` and plan 1's `loghorn.instances`, without the macros. `Store.New(mode)` and `NewWithInput(mode, in)` drop `runStart`.
  - Built-ins and the v1 conversion write `Range{From: "all", To: "now"}`.
  - `queryUsage` loses the `loghorn.run.id` paragraph and its example, and its quoting examples become `"http.route", "time"`.
  - Page: `DEFAULT_FROM = "all"`. `FROM_PRESETS = ["15m", "1h", "24h", "all"]`. `applyQuery` maps `from: "this-run"` to `"all"`. The header shows no "since" (task 4 brings it back from the result).

- [ ] **Step 1: Write failing tests**
  - `TestRangeThisRunIsAll`: `Range{From: "this-run"}.Resolve(now)` → zero from, no error.
  - `TestToSQLThisRunIsAll`: no `this_run` text in the SQL; `SQLHeader` has no "Macros" line.
  - `TestModelNoMacros`: `SELECT loghorn.this_run_id()` through `Store.SQL` fails as an unknown function.
  - `TestBuiltinsRangeAll`, `TestConvertWritesAll`.
  - `TestDecodeQDefaultAll` (`cmd_query_test`): a URL without a range sends From `all`.
  - `TestSessionNoRunStart`: `/api/session` has no `runStart` key.

- [ ] **Step 2: Run** `go test ./... -run 'ThisRunIsAll|NoMacros|RangeAll|WritesAll|DefaultAll|NoRunStart' -count=1` → FAIL.

- [ ] **Step 3: Implement**, then `grep -rn -a 'this-run\|this_run\|runStart\|RunStart\|LatestRun' --include='*.go' --include='*.js' --include='*.html' --include='README.md' .`: nothing is left outside `docs/` except the decode-as-`all` compatibility lines, each with a comment that says why.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` → PASS. Page check (demo, `HOME` at a temp dir): `go run ./internal/web/demo -spans testdata/web/services.jsonl testdata/web/app.jsonl`. The From list has no "this run". Opening `/?q={"range":{"from":"this-run","to":"now"}}` shows From "all", and the address bar is rewritten to `all`.

- [ ] **Step 5: Commit** `refactor: retire the this-run range, the this_run macros and runStart; a saved this-run reads as all`

---

### Task 3: The page's focus: Workspace row, URL, memory and requests

**Model: opus** (page state design).

**Files:**
- Create: `internal/web/static/focus.js`, `testdata/web/workspaces.jsonl`
- Modify: `internal/web/static/app.js` (`loadURL`, `saveURL`, `setApp`, `chooseApp`, `loadLists`, `runQuery`/`request`, the aggregate `init`), `internal/web/static/agg.js` (sends `focus`), `internal/web/static/index.html` (the `#sb-workspace` row under App), `internal/web/static/app.css`, `CLAUDE.md`
- Test: `internal/web/server_test.go` (the static page serves `focus.js`), the page check below

**Interfaces:**
- Consumes: task 1's `/api/focus/facets?pairs=host,repo,branch` and the default focus; plan 1's focus JSON and URL form.
- Produces (`focus.js`, an ES module like `agg.js`):
  - `export const focus = { constraints: {}, run: "this", at: "" }`: the page's focus. `constraints` maps a facet to a string, or `null` for NULL.
  - `export function focusFromParams(p: URLSearchParams): object|null` and `export function focusParams(): string`: `&host=…&repo=…&branch=…&run=…`, with `encodeURIComponent` and an empty value for NULL.
  - `export function focusJSON(): object` (for `q.focus` and `?focus=`).
  - `export function rememberFocus(app)` / `export function recalledFocus(app): object|null`, using `localStorage` `loghorn.focus.<app>`. Never called for `*`.
  - `export async function loadWorkspaces(app, mine)`: fetches the pairs and returns `null` when `mine` is no longer the latest call (the `listsSeq` pattern).
  - Focus at page open: the URL focus (which then becomes the remembered one for that app), else the recalled one, else none, so the server's default applies. In the "none" case the page adopts the default as soon as the pairs load: it selects the most recently active pair and writes it to the URL and to memory.
  - The `#sb-workspace` row (`.sb-field`, label "Workspace"): a `<select>` of the pairs (call 3 labels, latest activity first), then "All workspaces". Beside it a `.sb-note` reads `<N> others active` when other pairs are active (none: hidden). Choosing an option sets host/repo/branch (or removes them for All workspaces), keeps the other constraints, sets `run: "this"`, then saves the URL, remembers the focus and refreshes. Under All apps the row is disabled and shows "—".
  - Every request that selects records sends the focus: `/api/query` (`q.focus`), `/api/favorites` (`&focus=`), `/api/aggregate` (`&focus=`), `/api/apps` no. `saveURL` appends `focusParams()` after `q`. `resultKey()` includes `focusParams()`.

- [ ] **Step 1: Write the fixture** `testdata/web/workspaces.jsonl`: spans as serve's `loghorn.traces.jsonl` holds them. App `shop` (`otel.resource.service.namespace`). Host `laptop` with branches `main` and `fix-bids` (repo `git@github.com:me/shop.git`), and host `ci` with branch `main` and no repo. On `laptop`/`fix-bids` two instances of `shop-api` an hour apart, plus one `shop-worker`. The timestamps are fixed, so give `fix-bids` the newest records to make the default deterministic. No workspace is "active" in this fixture, which is fine.

- [ ] **Step 2: Write failing test** `TestStaticFocusModule` (server_test): `GET /static/focus.js` is 200 with a JavaScript content type.

- [ ] **Step 3: Run** `go test ./internal/web/ -run StaticFocusModule -count=1` → FAIL.

- [ ] **Step 4: Implement** as in Interfaces. Rows are `.sb-field`, and the loader follows the sequence-number rule.

- [ ] **Step 5: Run** `go test ./... && go vet ./...` → PASS. Page check: `go run ./internal/web/demo -spans testdata/web/workspaces.jsonl`, with `HOME` at a temp dir.
  - First open: Workspace shows `fix-bids @ laptop`, and the URL has `&host=laptop&repo=…&branch=fix-bids&run=this`.
  - Choosing `main @ ci`: the table shows only `ci` spans, the URL changes, and a reload keeps it.
  - Opening the bare `/` again restores `main @ ci` (remembered).
  - Choosing All workspaces removes host/repo/branch from the URL.
  - Switching to app `*` disables the row.
  - In the devtools network panel, `/api/query` bodies carry `focus`.

- [ ] **Step 6: Add to CLAUDE.md** (Web view): "The page's focus is not in `q`: it is URL parameters (`host`, `repo`, `branch`, `env`, `service`, `commit`, `run`, `at`; empty = NULL), remembered per app (`loghorn.focus.<app>`), and sent with each record request (`focus.js`). A new request that selects records must send `focusJSON()`."

- [ ] **Step 7: Commit** `feat(web): the Workspace row; the page's focus in the URL, remembered per app, sent with every query`

---

### Task 4: The page's Run row and what the focus rows show

**Files:**
- Modify: `internal/web/static/focus.js`, `internal/web/static/app.js` (`renderHeader`, `syncNoRecords`, the banner), `internal/web/static/index.html` (the `#sb-run` row, the banner element), `internal/web/static/app.css`
- Test: the page check below; `internal/web/server_test.go` `TestQueryResultFocusInfo`

**Interfaces:**
- Consumes: task 1's `/api/focus/runs` and facets; plan 1's `Result.focus` (`since`, `empty`).
- Produces:
  - `export async function loadRuns(app, mine)` (sequence-numbered).
  - The `#sb-run` row (`.sb-field`, label "Run", under Workspace). It offers, in order:
    - "This run".
    - Each lane's runs as `<service> · <env> — <start local time> · <commit 7> · <n> records`, grouped under a lane `<optgroup>`.
    - "Commit <7>" for each distinct commit.
    - "All runs".
    
    A run sets `run=<key>`. A commit sets `commit=<sha>` and `run=all`. Choosing anything else clears a `commit` the Run row had set. Under All apps it is disabled; under All workspaces it offers This run, the commits and All runs.
  - The Workspace row under All workspaces, when the pairs number more than one: the select's text is `<Many> · …` (call 4) and its options list the pairs, as before. With exactly one pair it shows that pair.
  - The header: `live · since <local time of result.focus.since>` when the last result has one. Otherwise as task 2 left it.
  - The empty result (call 9): `#no-records` reads `Nothing from <branch> on <host> yet` (or `Nothing from <host> (no branch) yet`) when `result.focus.empty`, with no switch-mode link. The next refresh queries again, and the records appear without a reload.
  - The banner (call 5) above the results when the selected workspace's branch is NULL. It is not a `showError` banner, so `clearError` doesn't remove it.

- [ ] **Step 1: Write failing test** `TestQueryResultFocusInfo` (server_test): a focused query's JSON has `focus.since`, and a focus matching nothing has `focus.empty: true`.

- [ ] **Step 2: Run** `go test ./internal/web/ -run QueryResultFocusInfo -count=1` → FAIL if plan 1 left it out, else PASS. Keep it either way as the page's contract.

- [ ] **Step 3: Implement** as in Interfaces.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` → PASS. Page check with the task 3 fixture:
  - Run lists two `shop-api` runs and one `shop-worker` run under their lanes. "This run" shows the newer `shop-api` run and the worker, and the header reads "since <time>".
  - Picking the older run keeps it across a reload.
  - "Commit …" adds `commit=` with `run=all`.
  - All workspaces shows `<Many> · 3 worktrees, 2 hosts`.
  - Choosing `main @ ci` (NULL repo but a branch: no banner). Then edit the URL to `&host=laptop&branch=&run=this` → the banner shows, and the table says `Nothing from laptop (no branch) yet`.
  - Edit the URL to `&host=laptop&branch=new-thing&run=this` → `Nothing from new-thing on laptop yet`.

- [ ] **Step 5: Commit** `feat(web): the Run row, This run's start in the header, <Many>, and the empty-focus and no-branch notes`

---

### Task 5: `ui` and `query` in a repo

**Files:**
- Modify: `workspace.go` (from plan 1 task 1), `cmd_ui.go`, `cmd_query.go`
- Test: `workspace_test.go`, `cmd_ui_test.go` (create if missing), `cmd_query_test.go`

**Interfaces:**
- Consumes: plan 1's `readGit`, `gitInfo`; task 1's `/api/session` `host` and `/api/focus/locate`.
- Produces (package main):
  - `type located struct { Step string `json:"step"`; App string `json:"app"`; Focus query.Focus `json:"focus"`; Candidates []json.RawMessage `json:"candidates"`; URL string `json:"url"` }`, decoded from locate's answer (`Focus.App` = `App`).
  - `func repoFocus(client *http.Client, base string, sess sock.Session, cwd string) (located, gitInfo, bool, error)`. It calls `readGit(cwd)`, and returns false when cwd is not in git. Otherwise it asks `GET <base>/api/focus/locate?repo=&branch=&commit=&host=<sess.Host>&app=<filepath.Base(g.Root)>`, sending `commit` only when the branch is empty.
  - `ui`: inside a repo it opens `sess.WebURL()` + `located.URL` without its leading `/`, so the URL is `http://127.0.0.1:PORT/?app=…&host=…&run=this`. Outside a repo it opens today's URL. `ui -print` prints the same URL. A locate failure (an older serve: 404) falls back to the plain URL with a one-line note on stderr.
  - `query <url>`: when neither the URL (`q.focus` or the focus parameters) nor `-focus` gives a focus and cwd is in a repo, `q.Focus` = `located.Focus`. A TCP URL asks `/api/focus/locate` on that host; a host-less one asks over the socket. `-sql` never locates.

- [ ] **Step 1: Write failing tests** (temp git repos, fake serve on a `/tmp` socket answering `/api/session` and `/api/focus/locate`, recording the requests)
  - `TestRepoFocusBranch`: repo with `origin` on branch `fix-bids` → locate gets `repo`, `branch` and serve's `host`.
  - `TestRepoFocusNoOrigin`: no `repo` parameter.
  - `TestRepoFocusDetached`: `commit` sent, `branch` empty.
  - `TestRepoFocusWorktree`: from a `git worktree add` directory → that worktree's branch, and `app` = the worktree directory's base name. That is the `run` service prefix rule (`repoRoot`) and `--show-toplevel` of the worktree. Assert they agree.
  - `TestRepoFocusSubdir`: from `repo/sub/dir` → the same as from the root.
  - `TestRepoFocusOutsideGit`: false, no locate request.
  - `TestUIPrintInRepo`: `ui -print` prints `http://127.0.0.1:<port>/?app=shop&host=laptop&repo=…&branch=fix-bids&run=this`. `TestUIPrintOutsideRepo` prints today's URL. `TestUIServeDown` exits 1 with `downMessage`.
  - `TestQueryUsesRepoFocus`: no focus in the URL → the body carries the located focus. With `&run=all` in the URL, or with `-focus`, there is no locate request.

- [ ] **Step 2: Run** `go test . -run 'RepoFocus|UIPrint|UIServeDown|QueryUsesRepoFocus' -count=1` → FAIL.

- [ ] **Step 3: Implement** as in Interfaces. `ui`'s usage text gains: `Inside a git repo it opens the page on that checkout: its app, this machine, this worktree, This run.`

- [ ] **Step 4: Run** `go test ./... && go vet ./...` → PASS.

- [ ] **Step 5: Commit** `feat: ui and query inside a git repo open that checkout's focus`

---

### Task 6: `loghorn here`, help and README

**Files:**
- Create: `cmd_here.go`, `cmd_here_test.go`
- Modify: `dispatch.go` (`commands`, `topHelp`), `README.md` (the help copy; a "Workspaces and runs" section with the `OTEL_RESOURCE_ATTRIBUTES` line; `runs.toml`), `CLAUDE.md`
- Test: `cmd_here_test.go`, `dispatch_test.go` (`TestReadmeUsageMatchesHelp` passes)

**Interfaces:**
- Consumes: task 5's `repoFocus`, `located`; task 1's `/api/focus/runs`.
- Produces:
  - `func cmdHere(args []string, env cliEnv) int` with `-json`. It exits 1 when serve isn't running (`downMessage`, as `ui` does), and 2 on a usage error.
  - Text output (aligned as in spec §4):
    ```
    git      repo   <repo or "(no origin)">
             branch <branch or "(detached)">
             commit <7 chars> (HEAD)
    host     <host> (serve's)
    match    <step words>  →  app <app>, host <host>
    focus    <Focus.String()>
    this run <service> · <env>  since <HH:MM>  <commit 7>  <n> records     (one line per This-run run)
    others   <branch> @ <host> (active <ago> ago)                          (candidates)
    url      <full URL>
    ```
    Step words: `repo + branch`, `branch (app sends no repo)`, `repo + commit`, `commit (app sends no repo)`, `no branch (app sends no git identity)`, `nothing from <branch> yet`. Outside a repo, the `git` line reads `not in a git repo` and the focus is the server's default (`/api/focus/locate` is not called; `focus` shows `default: most recently active workspace, This run`).
  - `-json`: `{"git":{"root":…,"repo":…,"branch":…,"commit":…}|null,"host":…,"match":{"step":…,"app":…},"focus":{…},"thisRun":[{"key":…,"service":…,"env":…,"since":…,"commit":…,"n":…}],"others":[…candidates…],"url":…}`. Keys are always present (null when unknown).
  - `topHelp`, Read section: `here             show the focus ui and query use in this directory`. The README copy matches.
  - README, a new section "Workspaces and runs": what the focus is, the Workspace and Run rows, `loghorn here`, the line `OTEL_RESOURCE_ATTRIBUTES=vcs.repository.url.full=$(git remote get-url origin),vcs.ref.head.name=$(git branch --show-current)` for apps that export without `run`, and `runs.toml` (`run_attribute = "acme.run.id"`, read at serve start). README no longer mentions `loghorn.run.id` or `this-run`.

- [ ] **Step 1: Write failing tests** (fake serve as in task 5)
  - `TestHereText`: in a repo on `fix-bids` → the lines `git`, `host`, `match    repo + branch  →  app shop, host laptop`, `focus`, two `this run` lines, `others` and `url`, in that order.
  - `TestHereJSON`: `-json` decodes to the documented keys; `thisRun` has two entries.
  - `TestHereNothingYet`: step `none` → `match    nothing from fix-bids yet  →  app shop, host laptop`.
  - `TestHereOutsideRepo`: `not in a git repo`, and no locate request.
  - `TestHereServeDown`: exit 1, `downMessage` on stderr.

- [ ] **Step 2: Run** `go test . -run 'Here|ReadmeUsage' -count=1` → FAIL.

- [ ] **Step 3: Implement** as in Interfaces.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` → PASS. Hand check (scratch exported `LOGHORN_SOCKET`, `LOGHORN_DATA_DIR`, `HOME`, `LOGHORN_ALLOW_AGENT=1`; serve started; a short `loghorn run -- <cmd that prints JSON lines>` in a temp git repo on branch `try-it`). `loghorn here` in that repo shows `match    repo + branch`, and `loghorn ui -print` prints a URL whose page opens on `try-it`.

- [ ] **Step 5: Add to CLAUDE.md** (Commands and serve): "`ui`, `query` and `here` share `repoFocus` (`workspace.go`): git in cwd, serve's host from `/api/session`, the match from `/api/focus/locate`. Never compute a focus another way in a client."

- [ ] **Step 6: Commit** `feat: loghorn here prints the focus ui and query use; README on workspaces and runs`
