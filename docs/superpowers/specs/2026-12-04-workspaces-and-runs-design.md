# Workspaces and runs — design

Date: 2026-12-04 (revised 2026-12-05: focus as constraints, as-of time,
focus as a value, identity-less records selectable, faceted picker API;
then: "scope" renamed "focus" (favorites already use "scope"), focus rules
for favorites, fit with the favorites of schema v2)
Status: approved 2026-12-05

## Intent

"This run" today means "the latest `loghorn run` invocation": `run` stamps
`loghorn.run.id` on everything its child sends, and the page's default range
(`this-run`), the built-in favorites and the SQL macros
`loghorn.this_run_id()` / `loghorn.this_run_start()` all key on it. That is
the wrong unit:

- It only exists when loghorn launches the process. The expected use is an
  app that exports OTLP to serve on its own, with no `run` wrapper.
- A dev server under a file watcher restarts many times inside one `run`.
  In real data, one run id covered 3 days, 21 backend processes and about 19
  commits, so "this run" meant "everything".
- One machine may run many versions of the same app at once, one per git
  worktree, and `import` brings in records from other machines. The app
  (`service.namespace`, `_app_key`) is too coarse to tell them apart.

This design removes the run id as a user-facing concept and **infers** what
"this run" is from attributes the data already carries. It is also the
foundation for a later project, the performance views (self-time ranking,
run/commit comparison, trends), which compare runs and commits and need
exactly these units.

**A coming UI change shapes it.** Users will want to move between things of
interest and compare them: the same service and commit on dev vs staging,
one commit against another, main now against main a week ago. Which
attributes it takes to pin down a variant "enough" depends on where the user
starts: pick a machine first and every other choice narrows to what that
machine ran. That UI is not designed here, but nothing here may make it
hard. So the focus is a set of optional attribute constraints, not a fixed
key; "workspace" is only the default set; the focus is a value a request
carries (so a comparison carries two); and every record, including ones with
no process identity, can be selected by its attributes.

## Concepts

- **App**: unchanged. `service.namespace`, else `service.name`
  (`record.AppKey`). Favorites, pins and field settings belong to it.
- **Facets**: the attributes a focus can constrain, each a column of the
  index (§1): `host` (`host.name`), `repo` (`vcs.repository.url.full`,
  the origin URL), `branch` (`vcs.ref.head.name`), `env`
  (`deployment.environment.name`), `service` (`service.name`), `commit`
  (`vcs.ref.head.revision`). The set is open: adding one later is a new
  index column and a rebuild, not a redesign.
- **Focus**: a value `{app, constraints, run, at}`. `constraints` maps any
  subset of facets to a value (NULL is a value: "(no branch)"); an absent
  facet is unconstrained (any value). `run` is `this`, a run key, or `all`.
  `at` is an as-of time, default now. A focus fully describes what a
  request selects; the server keeps no "current focus". ("Focus", not
  "scope": a favorite's `scope` already means app vs global.)
- **Focus rule**: how something derived from the page's focus changes it,
  per facet: `follow` (keep the page's value), `any` (drop the
  constraint), or a fixed value; and for `run` and the range: `follow` or
  its own. `rule.Apply(pageFocus)` gives the **effective focus**. Only
  effective focuses reach record queries. This release has no rule-bearing
  objects; the next design (favorites, see §7) gives favorites a rule, e.g.
  "Spans slowed this week": app/service/env follow, repo, branch and host any,
  run all, range 7d.
- **Workspace**: the default constraint set, `{host, repo, branch}`: one
  checkout (the main one or a worktree) on one machine. Git never checks
  one branch out in two worktrees of a repo; two separate clones of one
  repo on the same branch share a workspace (rare, accepted). It is a
  preset of the focus, not a key. Facets a record lacks are NULL, and a
  workspace may have NULL `repo` (app sends only the branch) or NULL
  `branch` ("(no branch)").
- **Instance**: one process. Key: `service.instance.id` (a per-start UUID by
  OTel convention; it does not wrap). Fallbacks, in order, when absent:
  1. `host.name` + `service.name` + `process.pid`. The same pid starts a new
     instance only when it reappears after more than 30 minutes of silence,
     so a reused pid weeks later is a new instance, while concurrent workers
     of a pre-fork server or pool, whose pids interleave, stay one instance
     each.
  2. `run`'s launch id (`loghorn.run.id`, §8), for records with neither an
     instance id nor a pid.
  Records with none of these are identity-less: they are selectable by
  facets but belong to no run (§1).
- **Run**: by default one instance. An app may name a *run attribute* (a
  resource attribute) whose value groups instances into one run: e.g. a
  test suite that starts a fresh SDK per test file or worker sets
  `acme.run.id` once per suite invocation, and all its instances form one
  run.
- **Lane**: among the instances a focus's constraints match, the runs that
  replace one another over time: the same values of every facet except
  `commit` (host, repo, branch, env, service). Under the workspace preset that
  is "same service and env in this checkout": a backend, a worker and an
  integration test tier are three lanes. Under `{commit=abc}` alone, each
  host × repo × branch × env × service that ran that commit is a lane.
- **This run**: for a focus, the latest run (by start, at or before `at`) of
  each lane whose latest run ended (`last_time`) no more than **1 hour**
  before the newest record of the matching instances at or before `at`. A
  lane that has gone quiet (say, a test tier last run three days ago) drops
  out of This run but stays in the Run picker. Resolved on the server per
  request, so with `at` = now it follows a watcher's restarts; with `at` a
  week ago it is "what was running then". (The user accepted 1 hour "for
  now"; keep it one constant.)

**Where identity comes from.** Most SDKs send neither `vcs.ref.head.name`
nor, without a resource detector, `host.name`. So:

- serve fills `host.name` with its own host on OTLP that arrives without
  it. It arrives over loopback, so serve's host is the sender's. `import`
  keeps whatever host the imported records name.
- `run` adds `host.name`, `vcs.repository.url.full` (when the repo has an
  `origin` remote), `vcs.ref.head.name` and `vcs.ref.head.revision`
  (of its working directory, when in git) to the child's
  `OTEL_RESOURCE_ATTRIBUTES`, beside the launch id, unless the user's
  environment already sets them; it stamps the same on its captured
  stdout/stderr lines, so one launch is one workspace.
- An app that exports directly, without `run`, and sends no branch, lands
  in a workspace with a NULL branch, labelled "<host> (no branch)". Its
  worktrees mix there. The fix is documented, not inferred (user's choice):
  the README shows
  `OTEL_RESOURCE_ATTRIBUTES=vcs.repository.url.full=$(git remote get-url origin),vcs.ref.head.name=$(git branch --show-current)`.
  An app that sends only the branch still works: matching falls back to
  what it has (§4, "Opening from a repo").
  loghorn does not guess worktrees from process attributes.

## Goals

- **The simplest case is the main one:** the user runs `loghorn ui` in a
  repo, in its main checkout or in any worktree, and a new web page opens
  in exactly the right place: that repo's app, this machine, this
  worktree, This run (§4, "Opening from a repo").
- The page and CLI open on the right thing for someone working in one
  worktree: the current processes of that worktree, nothing from the others.
- The user can choose another workspace, a past run, a commit, or all.
- A later UI can start from any facet and narrow the others, and compare
  two focuses, with no change to the index, the focus model or the API.
- Works for apps that send OTLP directly, with no `run` wrapper.
- Picking and filtering stay inside the 500 ms target at millions of records.
- The index is the comparison unit the performance views will use.

## Non-goals

- The facet-first selection UI and comparison views themselves (later).
  This design only keeps them easy.
- The performance views (next project).
- Pulling a shared service's spans into a workspace through the traces that
  call it. Rule for later, when a shared service sends its own spans: a
  workspace's view includes spans of traces whose root is in the workspace.
  Not built now: in the motivating setup the shared services (a database, a
  cache) send no OTel and appear only as the app's client spans.
- Editing the workspace or run attribute from the page.
- Multi-user separation (loghorn targets single-user dev machines).

## Anti-goals

- **Switching context automatically.** Once a focus is chosen (by the user,
  or by the first-open default), nothing but the user changes it. Running
  `loghorn ui` in a repo is the user choosing: it opens a page with that
  repo's focus and leaves pages already open alone.
- Mixing worktrees in the default view.
- Requiring `loghorn run` for any of this.
- Changing the `records` schema.
- A focus that only the page can hold: hidden server state, or a key that
  bakes in one facet order.

## Constraints

- Schema v2 `records` has columns `"service.name"`, `"service.namespace"`,
  `"service.instance.id"`, `"deployment.environment.name"`,
  `"process.pid"`, `_time`, `_app_key`. `host.name`, `vcs.ref.head.name`,
  `vcs.ref.head.revision` and any app-named attribute live only in the
  `attributes` JSON (resource attributes under `otel.resource.`). Reading
  JSON per row at query time is too slow for the picker.
- Records age from DuckDB into Parquet (`duckstore/archive.go`); queries
  read both through `all_records`. The index must cover both.
- serve's startup ordering (CLAUDE.md): lock, open the store (imports and
  migrations), bind, serve.
- loghorn is public: no names of private apps in code, docs or tests.

## Approaches considered

- **A. Derive `_workspace` and `_run` columns at ingest.** Fast filters, but
  a schema migration, and a change to an app's workspace or run attribute
  leaves every stored row wrong until a rewrite.
- **B. Compute at query time** from resource attributes. Simplest; the
  picker would parse every row's JSON on each load. Too slow.
- **C. A small index (chosen).** One row per instance (and per
  identity-less group), maintained at ingest; the picker reads it directly,
  record queries filter by the keys it yields, and a config change rebuilds
  only the index. Costs: another table to keep in step with archiving, and
  a rebuild after a config edit.

The user chose C.

## Design

### 1. The index table

A table `_instances` in the database file (beside `_fields`). One row per
instance, and one per **group** of identity-less records:

| Column | Meaning |
|---|---|
| `kind` | `instance` (real `service.instance.id`), `pid`, `launch` or `group` |
| `key` | the instance id; `pid:<host>:<service>:<pid>:<first _id>`; `launch:<loghorn.run.id>`, then the app and service each after a \x1f (a launch has a row per app and service its records land in); or, for a group, a hash of its facet values and day |
| `app_key` | `_app_key` |
| `host` | `host.name` (resource first) |
| `repo` | `vcs.repository.url.full` |
| `branch` | `vcs.ref.head.name` |
| `env` | `"deployment.environment.name"` |
| `service` | `"service.name"` |
| `commit` | `vcs.ref.head.revision` (of an instance's first record; a group's own value) |
| `pid` | `"process.pid"` (pid rows are filtered by it) |
| `run_value` | the run attribute's value, else NULL (the run is the instance); always NULL for a group |
| `day` | groups only: the UTC day the group covers |
| `first_time`, `last_time` | `_time` bounds |
| `first_id`, `last_id` | `_id` bounds |
| `n` | record count |

Every facet is a plain column, so any facet can be constrained or listed
with an ordinary `WHERE` / `GROUP BY` on this small table. Run key =
`run_value` or `key`, derived in SQL, not stored. Groups never form runs: a
focus with `run=this` or a run key selects instances only, plus the groups
"this run" pulls in by time (§4); `run=all` selects instances and groups.

**Groups.** Identity-less records (no instance id, no pid, no launch id:
imported logs, for example) are grouped by app × host × repo × branch × env ×
service × commit × UTC day. Facets they lack are NULL. Splitting by day
keeps a group's time bounds tight, so filtering by it stays cheap. This
replaces the earlier per-day `_unattributed` tally: such records are now
selectable by any facet, so "staging" logs imported without process ids
can be compared against dev.

Maintained on the writer: each batch upserts its rows (extend bounds, add
counts), in the same transaction as the batch's records. A `_meta` row
records the config fingerprint (§3) the index was built with.

**Build and rebuild.** On serve start, if `_instances` is missing (first
start after upgrade) or its fingerprint differs from the current config,
rebuild it with one pass over `all_records` (DuckDB and Parquet), inside
`store.Open` with progress on serve's log, like a migration. *Builder:
measure on a few million rows; if it misses a few seconds, build it in the
background after serve binds instead, with the picker showing "indexing"
until done.*

**Archiving.** Index rows describe records wherever they live; moving rows
to Parquet changes nothing. If records are ever deleted for good, delete
the index rows whose `last_id` is below the cut.

### 2. Filtering records

A request's focus (§4) resolves on the server, through `_instances`, to a
set of index rows, then filters records by kind:

- `instance`: `"service.instance.id" IN (…)` (a semi-join against a temp
  list when long);
- `pid`: `"process.pid" = ? AND "service.name" = ? AND _app_key = ? AND _id
  BETWEEN first_id AND last_id`, plus a host match on JSON (cheap after the
  other cuts);
- `launch`: the launch id on JSON, after the app and time cuts;
- `group`: `_app_key` and `_id BETWEEN first_id AND last_id`, plus the
  group's facet values on columns and JSON (cheap after the id cut), and
  "no instance id, no pid".

A focus with no constraints and `run=all` adds no filter (today's
behaviour).

**Time window.** A resolved focus always carries an overall window: the
earliest `first_time` to the latest `last_time` of its rows. It is applied
as a `_time` cut beside the key filters, intersected with the query's
range, so DuckDB skips Parquet files and row groups outside it. This is
what keeps the new default (range `all`, run This run) and the favorite
counts (§4) inside 500 ms: without it, both would scan everything.

### 3. Configuration

Per app, in the app's config folder (`svcconf.Dir(base, app)`), a new file
`runs.toml`:

```toml
run_attribute = ""   # default: a run is one process
```

The attribute name is as sent (a resource attribute without the
`otel.resource.` prefix; loghorn looks in the resource first). The
fingerprint stored with the index covers every app's value. Changing the
file takes effect at the next serve start (no hot reload). The workspace
facets are fixed to the standard `vcs.*` attributes and are not
configurable: `loghorn ui` must compute them from git in the current
directory, and it can't compute an arbitrary attribute.

### 4. Choosing the focus

**The focus is a value.** `query.Focus{App, Constraints map[facet]*string,
Run, At}` with a JSON form inside `q` (`"focus": {"host": "laptop",
"repo": "git@github.com:me/shop.git", "branch": "fix-bids", "run": "this"}`), validated like the rest of a
query. Every endpoint that selects records takes it as a parameter; the
server keeps no current focus. A later comparison view sends two.
`query.FocusRule` and its `Apply` live in Go beside it, so the server can
apply a rule (for counts, §5) and the CLI and page get the same answer.

In `query.Query` it is `Focus *Focus` with `json:"focus,omitempty"
toml:"-"`, as `Cell` is: it travels with a request, but a favorite never
saves it. The favorites API also drops `focus` from a saved query's JSON,
and the `url` column of `loghorn.favorites` leaves it out.

**This release's page** sets the focus through the workspace preset. The
sidebar gains two `.sb-field` rows under App:

```
App        [ myapp                    ▾ ]
Workspace  [ fix-bids @ laptop        ▾ ]  2 others active
Run        [ This run                 ▾ ]
From       [ all ▾ ]  To [ now ▾ ]
```

- **Workspace**: lists the app's `{host, repo, branch}` values, latest activity
  first, each with branch, host and last activity; then *All workspaces*
  (no host/repo/branch constraint). Choosing one sets those constraints.
  "N others active" counts other workspaces with records in the last 5
  minutes. It is only a marker.
- **Default workspace**: on the first open of an app (nothing in the URL,
  nothing remembered), the workspace that most recently sent data. The
  choice is then in the URL (as constraints: `host=…&repo=…&branch=…`) and
  remembered per app in `localStorage`. Nothing changes it except the user.
- **Run**:
  - *This run* (default): the latest run of each non-quiet lane (see
    Concepts), resolved per request, so a restart moves it forward. Groups
    and launch rows in the focus are included from the start of the
    earliest of those runs.
  - a specific past run (listed per lane with start time, commit, and
    count): stays put;
  - a commit: adds the `commit` constraint, with `run=all`;
  - *All runs*: `run=all`.

  In the URL as `run=this|<run key>|all`, plus `commit=<sha>`.
- `at` is not exposed in this release's page (always now); the API and URL
  (`at=`) accept it so "main a week ago" needs no API change.
- **From/To**: `this-run` leaves the From presets (focus now does that job);
  the default range is `all`, narrowed by the focus. A saved query or
  favorite whose From is `this-run` is read as From `all` and **leaves the
  focus alone**: opening a favorite never changes the focus in this
  release. (This run is the default, so the result is the same in the usual
  case.) The built-ins (`favorites/builtins.go`) and the v1 conversion
  (`favorites/convert.go`) write `all` instead of `this-run`.
- Favorites do not store the focus. Favorite counts are taken in the page's
  effective focus.
- **Rows show the effective focus.** Each focus row shows what the view is
  actually looking at. Where the effective focus leaves a facet
  unconstrained and the data has more than one value for it, the row reads
  `<Many> · 4 worktrees, 2 hosts`, and its menu lists the values (from
  `/api/focus/facets`). With exactly one value it shows that value. A row
  changed by a rule (next design) carries a marker naming the rule's owner,
  and leaving it restores the user's rows. In this release only the
  user changes rows, so `<Many>` appears only under All workspaces.

  ```
  Workspace  [ <Many> · 4 worktrees, 2 hosts ▾ ]  ⓕ set by "Spans slowed this week"
  Run        [ All runs                    ▾ ]  ⓕ
  ```
- The "since …" note in the header (`session.runStart`) shows the start of
  the focus's This run instead.

**Opening from a repo.** `loghorn ui` (and `ui -print`) run inside a git
repo opens the page with an explicit focus in the URL, so the page never
falls back to its remembered or most-recently-active default:

1. **From git, in the current directory** (the main checkout or a
   worktree; `.git` may be a file): `repo` = `git remote get-url origin`
   (absent when there is no `origin`), `branch` = `git branch
   --show-current`. These are the commands `run` and the README line use,
   so the values match. A detached HEAD has no branch: use `commit` = `git
   rev-parse HEAD` instead, keeping `repo` and `host`.
2. **Host**: the host serve fills in (`/api/session` gains `host`, serve's
   own `host.name`), not the CLI's own guess: an app's resource detector
   may spell the host differently, so step 3 prefers it but matches on the
   index.
3. **Match on what the data has.** `ui` asks serve to locate `{repo,
   branch, preferred host}` (`GET /api/focus/locate`). serve tries, in
   order, and stops at the first step with a match:
   1. rows with the same `repo` **and** `branch`;
   2. rows with the same `branch` and a NULL `repo` (an app that sends
      only the branch, or `ui` found no `origin`): a developer rarely
      builds more than one service at once, so the branch alone is
      usually enough (user's call);
   3. a "(no branch)" workspace (NULL branch) on the preferred host: the
      app sends no git identity at all. Open it with a one-line banner
      giving the README fix.

   Within a step: prefer the preferred host, then the most recently
   active app. The focus carries the constraints that matched (NULL
   `repo` included, so a repo-less app's view isn't widened to every
   repo's `main`). The page's pickers list the other candidates.
4. **Nothing matches yet** (the app hasn't sent anything from here): open
   the app named after the repo (`filepath.Base(repoRoot)`, the prefix of
   `run`'s `<repo>-<cmd>` service names; or the default app) with `host`,
   `repo` and `branch` set and an empty view that says "Nothing from
   `<branch>` on `<host>` yet". The focus resolves per request, so the
   first records appear on the next refresh, with no reload of the page.
5. The URL is `/?app=…&host=…&repo=…&branch=…&run=this` (or `commit=…`). A
   URL focus wins over `localStorage`, and becomes the remembered choice
   for that app.

**`loghorn here` shows it as text.** A new Read command prints what `ui`
and `query` would use in the current directory, through the same
`/api/focus/locate` call (one path, nothing to keep equal):

```
$ loghorn here
git      repo   git@github.com:me/shop.git
         branch fix-bids
         commit 9c01e2f (HEAD)
host     laptop (serve's)
match    repo + branch  →  app shop, host laptop
focus    host=laptop repo=git@github.com:me/shop.git branch=fix-bids run=this
this run shop-api · dev       since 18:02  9c01e2f  1,204 records
         shop-worker · dev    since 17:40  9c01e2f    310 records
others   shop-api · main @ laptop (active 2m ago)
url      http://127.0.0.1:4380/?app=shop&host=laptop&repo=…&branch=fix-bids&run=this
```

With no match it names the step it reached and what is missing ("app
sends no repo", "nothing from fix-bids yet"); outside a repo it says so
and shows the default focus. `-json` prints the same as a stable object
for scripts and agents. Exits 1 when serve isn't running, as `ui` does.
`ui -print` stays URL-only. `here` joins `topHelp` (Read) and the README
copy.

**`query` in a repo does the same.** The cwd-to-focus steps above are
shared code: `loghorn query <url>` run inside a repo uses the repo's focus
when the URL carries none and no `-focus` is given; a URL focus or
`-focus` wins. `query -sql` is raw SQL and takes no focus.

Outside a repo, `ui` opens the page with no focus, as today, and the page
uses its default. A new browser tab opens each time; existing tabs keep
their focus.

**Under All apps** (`*`) the Workspace and Run rows are disabled and no
focus filter applies (today's All). **Under All workspaces** the Run row
offers *All runs* and commits, and *This run* (latest run of every lane in
the app); the default stays the workspace preset.

The aggregate view takes the same focus as the table: `/api/aggregate`
filters its **roots** by it. The trace view always shows the **whole**
trace, spans of every instance, workspace and app included; the focus only
decides which traces the table and aggregate lead to. `/api/trace` does not
change.

### 5. API

- `GET /api/focus/facets?q=` (or `focus=` JSON) → for the focus's
  constraints, each **unconstrained** facet's values among matching index
  rows, with record count, first/last time, and an active flag (records in
  the last 5 minutes). The workspace picker asks for `host` × `repo` ×
  `branch` combinations (a `pairs=host,repo,branch` parameter returns combinations instead of
  separate lists); a later facet-first UI asks for single facets. One
  `GROUP BY` on `_instances`.
- `GET /api/focus/runs?focus=` → the focus's runs grouped by lane: run key,
  lane facet values, commit, first/last time, count, instance count, and
  whether it is in This run.
- Query JSON (`q`) gains `focus`; `query.Query` gains `Focus`. A request
  with no focus means the workspace preset of the most recently active
  workspace with `run=this`. The page always sends a focus, and `ui` and
  `query` in a repo send the repo's (§4), so this default serves only
  clients outside a repo.
- `GET /api/focus/locate?repo=&branch=&commit=&host=` → the match of
  §4 "Opening from a repo": the matched step, the focus, and the other
  candidates.
- `/api/aggregate` takes the focus the same way.
- **Favorite counts** (`query.Counts`, the batched one-scan count behind
  the favorites list) take the resolved effective focus: its key filters
  and its time window (§2) join the range in the scan's `WHERE`, and each
  favorite's `FILTER (WHERE …)` stays as it is. When favorites gain rules
  (next design), a favorite whose rule changes the focus is counted in its
  own effective focus, in a separate scan grouped by distinct effective
  focus.
- `/api/session` drops `runStart` and the run id.

### 6. SQL and CLI

- `query -sql` gains a readable `loghorn.instances` view over `_instances`
  with the derived run key, documented in `query -h` with an example that
  lists a worktree's runs, and one that narrows a favorite view
  (`favorites."<id>"`, which has no range and no focus) to a worktree's
  latest run by joining `loghorn.instances` on `"service.instance.id"`.
  That join covers `instance` rows only; the help says so and points to
  `query -focus … -to-sql` for the exact filter.
- `loghorn.this_run_id()` and `loghorn.this_run_start()` are removed; `query
  -h`, README and `topHelp` stop mentioning `loghorn.run.id`.
- `query` (URL form) gains `-focus 'host=laptop,branch=main,run=this'`
  (facet=value pairs plus `run` and `at`), setting the same value.
- Generated SQL (`query -to-sql`, `internal/query/tosql.go`) holds the
  **resolved** focus: literal index keys and bounds per kind, with a comment
  naming the focus it came from. Resolution lives once, in Go; there is no
  SQL version of "latest run per lane" to keep equal. `tosql_duckdb_test`
  checks the SQL with the focus resolved first.

### 7. What this leaves for the favorites design

The next design redefines a favorite as a saved analysis: what it **needs**
(attributes, derived from its filters, grouping, plot and columns; a
favorite whose needs the app's data lacks is greyed with the reason), what
it **produces** (view and output columns), and **where it looks** (a focus
rule, above; range follow or own). "This app / All apps" then decides only
where it is kept, not where it shows. This design provides what that needs
and nothing more: `FocusRule` and `Apply`, effective focuses in counts, the
`<Many>` row display, and value counts from `/api/focus/facets`.

### 8. `loghorn run` and the run id

- The **user-facing** run concept goes: no `this-run` range, no SQL macros,
  no "run" in the page.
- **Internal correlation stays.** serve's router uses the id to dedupe a
  child's JSON stdout lines once its OTLP arrives, and `adopt.go` uses it
  to adopt lines recorded while serve was down. The id keeps doing that job
  on the wire; it is no longer the meaning of "this run". *Call: keep the
  attribute name `loghorn.run.id` for compatibility with stored records
  and older clients; rename to `loghorn.launch.id` only if the user asks.*
- `run` stamps host and git identity on both its child's OTLP and its
  captured lines (see "Where identity comes from").
- **The captured lines join the child's app and service.** `run` takes
  `service.namespace` and `service.name` from the child's environment
  (`OTEL_RESOURCE_ATTRIBUTES`, `OTEL_SERVICE_NAME`) when set there. When
  the child names itself in code, serve learns it: the router already
  links the child's OTLP to the launch id, so from the child's first OTLP
  onward it records the launch's captured lines under that OTLP's app
  (`_app_key`) and `service.name`. Lines before the first OTLP keep `run`'s
  own name (`runService`). The captured lines'
  instance is the launch (`launch:<id>`), in the same lane as the child's
  OTLP instances; because a launch under a watcher outlives the child's
  instances, "this run" includes the lane's latest run **and** a launch
  instance still active in that lane.

#### `LOGHORN_RUN_ID` (removed, 2026-12-05)

`run` used to set `LOGHORN_RUN_ID=<id>` in its child's environment "for
scripts and test harnesses" (`2026-11-19-otel-receiver-design.md`). Commit
`696401d` removed it, ahead of the rest of this design:

- **Why.** Nothing in loghorn read it; only the e2e test child did. Keeping
  it would advertise the run id as something a user's own scripts should
  key on, which is the user-facing concept this design removes, and it
  would bind scripts to a value that will no longer mean "this run".
- **What replaced it.** A process that really needs the launch id (today
  only loghorn's own e2e child) reads the `loghorn.run.id` entry of
  `OTEL_RESOURCE_ATTRIBUTES`, which `run` still sets. A script that wants to
  find "its" records should select them by focus (§4, `query -focus`,
  `loghorn here -json`), not by the launch id.
- **What remains of the run id.** The id itself (`otlp.NewRunID`,
  `<UTC start>-<4 hex>`), stamped as `loghorn.run.id` on the child's OTLP
  resource and on `run`'s captured lines; serve's dedupe of JSON stdout
  once OTLP arrives; adoption of lines recorded while serve was down
  (`incoming/<id>/`, `adopt.go`); linking the launch's captured lines to
  the child's OTLP app and service (above); and the instance fallback
  `launch:<id>`. Until the rest of this design lands, the user-facing
  pieces also remain: the `this-run` range, the
  `loghorn.this_run_id()` / `loghorn.this_run_start()` macros and
  `runStart` in `/api/session` (§4–§6 remove them).

## Calls made (correct any)

1. Facets are host, repo (`vcs.repository.url.full`), branch
   (`vcs.ref.head.name`), env, service, commit; the workspace preset is
   `{host, repo, branch}`; the workspace facets are not configurable.
2. Lane = every facet but commit, among the focus's matching instances;
   "this run" is plural (one run per lane).
3. Workspace remembered per app in `localStorage` and the URL (as
   constraints); first-open default is the most recently active one.
4. "Active" means records in the last 5 minutes.
5. `this-run` becomes a Run choice, not a From preset; a saved `this-run`
   range reads as From `all` and leaves the focus alone.
6. Favorites don't carry the focus (`toml:"-"`, as `Cell`; dropped on
   save; not in `loghorn.favorites.url`); their counts use the page's
   effective focus.
7. Config in `runs.toml` per app (`run_attribute` only), read at serve
   start; no hot reload.
8. Identity-less records form per-day groups in the index: selectable by
   facets, never a run, pulled into This run by time.
9. `loghorn.run.id` kept as an internal wire attribute under its current
   name.
10. A request with no focus uses the most recently active workspace with
    This run; `ui` and `query` in a repo always send the repo's focus.
11. serve fills a missing `host.name` on OTLP with its own host.
12. `run` adds host and git identity to its child's resource attributes.
13. Instance fallbacks: host+service+pid (new instance after 30 min of
    silence), then the launch id.
14. Under All apps the focus rows are disabled.
15. Generated SQL carries the resolved index keys, not a symbolic focus.
16. The trace view shows whole traces; the focus picks which traces.
17. A launch instance still active stays in This run beside its lane's
    latest OTLP run.
18. `at` (as-of time) is in the focus, the API and the URL now, but not in
    this release's page.
19. One faceted endpoint (`/api/focus/facets`) serves the workspace picker
    now and facet-first selection later.
20. "Focus", not "scope", to avoid the favorite's `scope` (app/global).
23. `loghorn ui` in a repo: repo and branch from git (detached HEAD →
    commit, keeping repo and host), host preferred from serve, matched in
    serve's index; repo-named app as the last fallback; explicit focus in
    the URL; outside a repo, today's behaviour.
24. `query` in a repo uses the repo's focus unless its URL or `-focus`
    gives one; `-sql` takes none.
25. `run`'s captured lines take the child's namespace and service name,
    from its environment or from its first OTLP.
26. On a detached HEAD `run` stamps the commit and repo and no branch.
27. `loghorn here` (with `-json`) prints the repo focus, the match step,
    This run's runs, the other candidates and the URL.

Decided by the user: a checkout is identified by repo + branch; when the
data lacks the repo, matching falls back to the branch alone (a developer
rarely builds several services at once). Worktrees of an app that sends
no branch mix in a
"(no branch)" workspace, fixed by a README line; a lane drops out of This
run after 1 hour quiet (both "for now"). The focus is a set of optional
attribute constraints carried by each request, so a later UI can start
from any facet and compare two focuses.

## Left to the builder

- Index maintenance code path (writer batch upsert vs. a separate pass),
  as long as it is transactional with the rows.
- Whether the first build runs in `store.Open` or in the background (§1).
- How the long key list is passed to DuckDB.
- Exact JSON paths for resource attributes on records from each ingest
  path (OTLP, `run` lines, `import`).
- The group key's hash, and how `GROUP BY` on NULL facets is labelled.
- Page layout details within the `.sb-field` row shape.

## Related

- `2026-12-03-schema-v2-favorites-design.md` (records columns, favorites)
- `2026-11-21-trace-aggregate-design.md` (aggregate view, self time)
- Next: favorites as saved analyses (needs, outputs, focus rule; §7),
  then the performance views design (self-time ranking, comparison by run or
  commit, trends), built on `_instances` and two-focus requests.
