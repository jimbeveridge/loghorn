# Runs view — design

Date: 2026-12-06. Status: approved in conversation (decisions below are the
user's or accepted recommendations).

## Problem

The sidebar's Run row (`renderRuns`, `internal/web/static/focus.js`) is one
native `<select>` holding every run of every lane plus one "Commit …" option
per distinct commit. With `air` restarting a service on every rebuild a
workspace collects hundreds of runs, and the menu becomes unusable. Agents
have no direct way to list runs either: `query -sql`'s help teaches a
hand-written `GROUP BY run_key` over `loghorn.instances`.

## Decisions

1. **Runs are a third page mode** beside Spans and Logs: one row per run,
   newest activity first. The page's normal machinery (search, filters,
   Samples/Table/Graph, sort, group-by, favorites, copy/export) works on it,
   so finding a run hundreds of rows down is a filter, not a new UI.
2. **One definition, in SQL, discoverable by agents.** `loghorn.runs` is a
   view of the `query -sql` table model (listed by `loghorn.tables`, named
   in `query -sql`'s help and README). The page's Runs mode reads the same
   rows. A parity test keeps it equal to `query.Lanes` (the Go grouping).
   This run is **not** in SQL (CLAUDE.md: no SQL form of This run); the view
   has no `this` column.
3. **Runs mode shows everything; the filters are the only narrowing.** It
   ignores the focus entirely (workspace, run, commit, at). The Workspace
   and Run sidebar rows are hidden in Runs mode, so there are never two
   conflicting filter mechanisms.
4. **The app selector still applies** (it is the page's scope: field
   settings and favorites belong to an app). Under All (`*`) every app's
   runs show, with the `app_key` column.
5. **From/To apply as overlap:** a run is in the range when
   `last_time >= from AND first_time <= to` (a run with no times is in a
   range only when it has no from, like an untimed record). A long-running
   serve started before From still shows under "last hour".
6. **Getting back to "my workspace" is a filter, not focus:** in Runs mode a
   "Filter to workspace" button (labelled with the focus's values, e.g.
   `laptop · shop · fix-bids`) adds ordinary filter rows `host`, `repo`,
   `branch` from the page's current focus (a NULL value becomes an
   `empty` filter). Hidden when the focus has no workspace.
7. **Picking a run:** clicking a row in Runs mode (Samples) sets the focus
   to that run — constraints `host`, `repo`, `branch` from the row (NULL
   kept as NULL), `run=<key>`, at cleared — and returns to the mode the
   user came from (Spans when none). Runs mode is a crumb in the nav stack
   (`nav.js`), so Back returns to the list with its filters intact.
8. **The Run select becomes short:** This run, Previous run, the newest 5
   runs, the newest 3 commits, All runs, and "Browse runs…" (opens Runs
   mode). A selected run or commit missing from the short list is shown as
   today ("an old link"). The full list is the Runs mode.
9. **Restart collapsing needs no special code:** Table view grouped by
   `commit` (or `service, commit`) collapses `air` rebuilds.
10. Error counts per run are **out of scope** (would join records); a later
    column.

## The `runs` relation

Built from `memory.loghorn.instances` (which already has `run_key`),
instance rows only (`kind IN ('instance','pid','launch')`; group rows are
not runs — `query.instancesOf`).

One row per **(app, run, lane)**. A lane is the values of
`query.LaneFacets` (host, repo, branch, env, service); NULL is a value. A
run key normally lies in one lane; a launch (`run:<id>`) whose rows carry
different services lies in several, and `query.Lanes` lists it under each,
so the view does too. Columns (SQL names = page field paths):

| column | type | value |
|---|---|---|
| key | VARCHAR | `run_key` — exactly what `run=` takes |
| app_key | VARCHAR | |
| service, env, host, repo, branch | VARCHAR | the lane's values |
| commit | VARCHAR | the run's commit: of the run's rows (all lanes) with a commit, the one with the lowest `first_id` (as `pickThis`) |
| pid | BIGINT | the pid when every row of the run in this lane that has one agrees, else NULL |
| first_time, last_time | TIMESTAMPTZ | min / max over the run's rows in this lane |
| duration_ms | DOUBLE | `last_time - first_time` in ms; NULL when either is NULL |
| records | BIGINT | sum of `n` in this lane |
| instances | BIGINT | index rows of the run in this lane |

Parity with `query.Lanes` (test): for index rows covering instance, pid,
launch, group, a multi-lane launch, NULL facets and a run with no commit, the
set of (lane, key) pairs equals the view's, and for every run in a single
lane first/last/records/instances/commit equal `Run`'s.

Order for the page and the help's examples: `last_time DESC NULLS LAST,
key`.

### SQL surface (`internal/duckstore/model.go`)

`CREATE VIEW memory.loghorn.runs AS …` in `ModelDDL`'s core, after
`instancesView`. `loghorn.tables` lists it automatically. `SQLHeader`
(`internal/query/tosql.go`), `query -sql`'s help (`cmd_query.go`) and
README gain a sentence and an example; the help's hand-written
`GROUP BY run_key` example is replaced by one over `loghorn.runs`, and an
example shows going from a run's `key` to its spans with
`loghorn query -focus run=<key> …` (verify the CLI resolves a run key with
no workspace constraint; fix if not).

## Runs as a query source

- `record.SourceRuns = "runs"`. `record.ParseSource` stays log/otel only
  (records never have source runs). A new `query.ParseSource` (or
  equivalent) accepts runs and is used only where a *query* source is parsed:
  `Query.Validate`, `/api/query`, `GET /api/schema`, favorites' query
  source, ToSQL. Every other endpoint that takes a source (`/api/record`,
  `/api/context`, `/api/aggregate`, counts, `PUT /api/schema`) refuses
  runs with 400.
- **Schema:** fixed, not inferred: `Store.Schema(app, runs)` returns the
  columns above as fields (`key`, `app_key` … as string; `pid`,
  `records`, `instances` int; `first_time`, `last_time` time;
  `duration_ms` float). No tallies. Saved field settings are not read or
  written for runs (the page's schema panel is read-only in Runs mode).
- **Relation** (`Engine.Relation(SourceRuns, …)`): the same column shape
  RunSQL expects of every relation — `_id` (row number in the view's
  order, stable within one statement), `_time` = `last_time` (so the
  default sort, newest first, is latest activity), `_time_inherited`
  false, `_app_key`, `_source` 'runs', `_raw`/`_text` = the row's JSON
  object as text (search matches it), `attributes` = that object — and
  then the requested fields read from `attributes` as for any record. An
  extra `_first` column carries `first_time` for the range.
- **Range:** RunSQL's `rangeConds` uses the overlap test for runs
  (decision 5). Graph buckets by `_time` (last activity).
- **Rebuild:** a runs row rebuilds from its JSON into a record whose Fields
  are the columns (times as time values, numbers as `json.Number`).
- **Focus:** a runs query never resolves a focus (`rf` nil), whatever the
  request carries.
- **Views:** Samples, Table, Graph. Heatmap is refused (as for logs).
- **ToSQL / Copy as SQL:** FROM `loghorn.runs`, range as overlap on
  `first_time`/`last_time`, search as `contains(lower(CAST(to_json(r) AS
  VARCHAR)), …)` or an equivalent that matches what RunSQL's `_text`
  matches; the test checks ToSQL and RunSQL select the same rows.
- **Favorites:** a favorite can save a Runs query. In `loghorn.favorites`
  its source is `runs` and its where_sql is written over `loghorn.runs`.
  It gets no `favorites."<id>"` view (those views select record columns
  such as `seq` and `time`); its where_sql pasted after
  `FROM loghorn.runs WHERE` serves the same purpose.

## Page (`internal/web/static`)

- Mode buttons: Spans, Logs, Runs (`state.source = "runs"`, URL
  `"source":"runs"`).
- In Runs mode: Workspace and Run rows hidden; heatmap tab hidden; schema
  panel read-only; no focus sent (or sent and ignored — the server ignores
  it either way); the "Filter to workspace" button (decision 6) in the
  filters section.
- Samples default columns: `service`, `env`, `branch`, `commit`,
  `first_time`, `duration_ms`, `records`, `key` (the time column is
  `last_time`; `key` last, as it is what an agent or a URL needs).
- Row click → decision 7 (instead of opening the record panel).
- Run select → decision 8, "Browse runs…" switches to Runs mode with
  `navState`/`syncNav`.

## Not changing

`/api/focus/runs` keeps its shape (the short select still uses it; it may
take a `limit` later). This run's rules, the index, and storage are
untouched.

## Addendum (2026-12-07): `is_test`

Runs carry only index facets, so a run can't be filtered by a record
attribute. `is_test` flags test runs so the user can filter them out.

- A record is a test record when any of its flat attribute keys starts with
  `test.` or `otel.resource.test.` (the OTel semantic-convention `test.*`
  namespace: `test.suite.name`, `test.case.name`, …). Nothing else counts:
  app-namespaced keys such as `<app>.test.file` are deliberately not matched,
  and no per-app setting is added.
- `_instances` gains a column `test BOOLEAN`: true when any record of the
  row is a test record (OR over its records), set by the live indexer and by
  the rebuild (`rebuildSQL`). `all_instances` ORs it across parts;
  `loghorn.instances` exposes it as `test`.
- `loghorn.runs` gains `is_test BOOLEAN` (after `instances`): true when
  any row of the run in that lane is a test row. `RunsFields` gains
  `is_test` (bool), so the page filters it like any field.
- Existing data: bumping the index meaning (`instancesConfig`'s
  "instances 2" → "instances 3") makes every file rebuild its `_instances`
  once at open, which fills the column from the stored records. The column
  itself must exist before that rebuild in a file written by an older
  loghorn.

## Addendum (2026-12-07): header context path, All runs default, Tests scope

Decisions (user-approved):

1. **Header context path.** App, Workspace and Run leave the sidebar and
   become a path in the header after the title:
   `loghorn  <app> ▾ › <host · repo · branch> ▾ › <run> ▾   [ App | Tests ]`.
   The run segment is muted when it reads "all runs" and prominent when a
   run, This run or a commit is picked (with ✕ to go back to all runs). In
   Runs mode the workspace and run segments are hidden (as the rows were).
   Long labels truncate with the full text in `title`. The path is locked
   with the sidebar while a trace or aggregate view is on top (`nav.js`).
2. **Sidebar order:** Mode first, then Favorites, From, To, search,
   filters, then the view-specific rows. The Samples/Table/Graph(/Heatmap)
   tabs move to the results header, before the summary.
3. **Title:** "live run" and the store-wide record count go. The session
   mode is shown only when it is not `live` (e.g. viewing a file). This
   run's "since <time>" moves into the run segment ("This run · since 18:39").
4. **Default run is All runs**, not This run: a page with no `run=` (and
   `loghorn ui`'s located focus, and `DefaultFocus`) reads all runs of
   the workspace, and the time range does the narrowing. This run stays a
   pick in the run segment. Remembered per-app focus keeps what the user
   picked.
5. **Tests scope.** A switch `App | Tests` in the header, default App.
   App excludes test instances (`_instances.test`, from `test.*`
   attributes) from every mode; Tests shows only them. It is a focus
   setting: URL parameter `tests` (absent = App, `only` = Tests),
   remembered per app with the rest of the focus, sent in `focusJSON()`,
   resolved on the server with the focus through the index (`resolveFocus`
   / `query.Resolve`, `/api/focus/*`, `DefaultFocus`, Runs mode).
   Group rows (no process identity) count as app rows. Runs mode ignores
   the rest of the focus but honours this switch.
6. **Test run identity.** A test instance's run is its test run when it has
   one: the first non-empty of `cicd.pipeline.run.id`,
   `test.run.id`, `test.run_id`, `loghorn.run.id` (each read resource
   first, strings only, as the identity attributes are). `_instances`
   gains `test_run VARCHAR` (first non-NULL in `first_id` order, like the
   other facets). The run key is `run:<run_value>` when the app's
   run_attribute gives one, else `test:<test_run>` when the row is a test
   row with a test run, else the row's key — in `InstanceRow.RunKey` and
   in `loghorn.instances.run_key` alike, so This run, `run=<key>`,
   `query.Lanes` and `loghorn.runs` agree. Non-test instances under
   `loghorn run air` keep one run per process. `loghorn.runs` gains
   `test_run` and `test_run_key`: on every row, test or not, `test:<id>`
   from the same attribute order, else the row's `key` (never NULL), so
   grouping by it collapses one test invocation, or one `loghorn run`, to a
   row. For a test row with a test run, `test_run_key` equals `key`.

Revision (user, 2026-12-07): decision 2 is changed. The Samples/Table/Graph
tabs stay in the sidebar (the results header must not take rows). The
sidebar regains its Query | Favorites tabs (as in a842a65, removed in
7184a0d): the Favorites pane is a full pane (descriptions, counts, an
always-visible search, scrolling), never a dropdown; the Query pane holds
Mode, the view tabs, From, To, search, filters and the view-specific rows.
Decision 3: a non-live session shows the opened file's name, never the word
"historical"; serve shows no mode. Selects in the header and Schema panel
use the sidebar's font size.
