# Focus without runs, and the environment column

Status: draft for approval (2026-12-08)

## Why

`loghorn query -to-sql` (and the page's SQL) prints a focus as literal
`"service.instance.id" IN (…)` lists: every instance, pid session, launch
and day group the focus resolved to. A focus of one branch over all time
with `tests=only` produced thousands of ids. The page's own queries carry
the same lists as bound parameters (`Resolved.Cond`, called from
`internal/store/store.go`), so the cost grows with the data, unseen.
Listing ids is the problem: it can't scale.

The ids exist because the focus is defined on the instance index, mostly
to serve **runs** (`run=this`, lanes, quiet detection) and the **tests
scope** (a process is a test when any of its records has a `test.*` key).
Neither earns its cost:

- Server restarts are automated (air locally; production runs for days),
  so a restart is not an event the user cares about. The common local
  question is "what happened in the last 15 minutes", which the time
  range answers. To see one run, the user builds a filter.
- Test vs. app is better seen as part of a generic **environment**: dev
  app, dev testing, CI/CD testing, GCP app. Looking at more than one
  environment at once is rarely useful.

## Goals

- A focus is app + environment + worktree (repo + branch), and each
  part is a plain column comparison on the records. No id lists anywhere:
  not in the page's queries, not in generated SQL.
- `-to-sql` / the page's SQL prints that short condition and does not run
  the data query to produce it.
- A derived, stored environment per record (`_env`), chosen in the page
  like the app: one environment, or all of them.
- A checkout's natural start ("since this checkout began") is a range the
  user can pick.

## Non-goals

- The **doctor** view (processes whose records disagree on test markers,
  host, branch; missing resource attributes; other OTel mistakes). It is
  the next project; this design leaves such mismatches visible rather
  than hiding them.
- `import` / `open` phase 2 setting CI/CD and GCP environments. This
  design defines where those values go; the importer comes later.
- Multi-environment selection, and hiding environments from the list.
- Recognizing cloud attributes (`cloud.provider`, `cloud.platform`,
  `k8s.*`, …). Deriving *where* from `cloud.provider` belongs with
  `import`; slicing a cloud environment is done with filters.

## Anti-goals

- A focus condition whose size grows with the data.
- An environment list that scans records to build.
- Mixing environments in one view without the user choosing "All
  environments".

## Approaches considered

1. **Focus and environment together (chosen).** `_env` replaces the tests
   scope, so once runs leave the focus nothing needs the index at query
   time. Delivered as two plans under this design.
2. *Simpler focus first, tests scope as a stopgap subquery on
   `loghorn.instances`.* Removes the ids sooner, but the stopgap covers
   instance rows only (pid and launch records fall out of the test view)
   and is thrown away when `_env` lands.
3. *Index-based facets* (`branch` = the process's branch, via a subquery
   on `loghorn.instances`). Dropped: it brings back the subqueries, and
   mismatched records are the doctor's job, not something the focus
   papers over.

## Design

### The focus

A focus is:

| Part | Condition | Notes |
|---|---|---|
| app | `_app_key = ?` | unchanged; All apps (`*`) adds none |
| environment | `_env = ?` | one, or none for All environments |
| worktree | `"vcs.repository.url.full" = ?`, `"vcs.ref.head.name" = ?` | each only when set; NULL as `IS NULL`; read from the record's own columns |

Repo and branch are the **worktree**: `ui`, `query` and `here` fill
them from the git checkout they run in, so they are a dev notion. In any
other environment (a GCP service on many hosts) the focus is app + env, and slicing further (service, region,
revision, instance) is done with ordinary filters; this design builds no cloud facets.

Each facet compares the record's **own** identity column (read resource
first, as the model views do today). A record that lacks the attribute
does not match a facet that names a value. That is intended; the doctor
will report it.

**Focus vs. filters.** Both end up as column comparisons. The focus is
the user's context: set from the app and environment picked and the
checkout `ui`/`query` run in, kept in URL parameters (remembered per
app), applied to every query and list, and never saved in a favorite, so
a favorite works in any worktree and environment. Everything that is
part of the question (service, host, commit, one process's
`service.instance.id`) is a filter. Time is part of the query, as today:
the Save dialog already keeps a range Relative (browsing) or freezes it
to Absolute (an investigation).

Removed from the focus: `run` (all, this, a run key), `tests`, `at`, and
the `env` facet as `deployment.environment.name`, the `service` facet
(`service.name` is a stored column, so a filter costs the same), and the
`commit` facet
(it existed so a restart on a new commit could replace a run; without
runs a worktree is repo + branch), and the `host` facet: live data
reaches serve only over loopback from this machine, so every `dev/*`
record has the same host, and other machines' data arrives by `import`
in its own environment. `host.name` stays a field to filter on. `env=` now names `_env`.
`deployment.environment.name` stays a field like any other.

**The focus is ordered: app › environment › worktree.** The user may set
just the app, the app and environment, or all three; a later part is
only offered once the one before it is set. "All environments" (no
`_env` condition) is a choice, and so is All apps (`*`), which leaves the
environment and worktree unset. The worktree list is the worktrees seen
in the chosen environment, so for an environment with none (a cloud one)
the worktree box stays empty and disabled.

### Removed with runs

Everything that exists to pick or show runs:

- `query.Resolve`, `Resolved`, `pickThis`, lanes, `QuietAfter`, `Since`,
  `Resolved.Cond`/`ModelCond` and `focus_sql.go`'s id lists;
  `store.resolveFocus`/`focusRows` as a step of every query.
- Runs mode in the page, `/api/focus/runs`, `loghorn.runs`, the header's
  run crumb (`app › workspace › run` becomes the focus group, below),
  This-run labels (`thisSince`).
- `loghorn here`'s This-run section; `ui`'s "all runs" wording; the
  `runs` help topic, rewritten as a `focus` topic (worktrees,
  environments, and how to filter to one process with
  `service.instance.id` or `loghorn.run.id`).
- `-focus run=…` / `tests=…` / `at=…` in `loghorn query`.

Kept: `loghorn.instances` and the `_instances` index (pickers, `Locate`,
`DefaultFocus`, checkout start), and `loghorn run` stamping
`loghorn.run.id` on its child (now just an attribute to filter on).

**Old URLs and remembered state.** For one release (as with `service`
→ `app`): `run=` and `at=` are ignored; `tests=only` maps to the app's
newest test environment (`dev/test` when present); `localStorage` focus
entries drop those keys when read. A `-focus` flag naming them gets a
message saying they were removed and what to use.

### The environment column

`_env VARCHAR`, a builtin derived column (like `_app_key`), stored on
every record and shown in the model views as **`env_key`** (as `_app_key`
is `app_key`). `env` is taken: `loghorn.instances.env` is
`deployment.environment.name`.

Value: `<where>/<what>`.

- *where*: `dev` for everything serve receives live (OTLP, `run`'s
  spool, any other intake path). `import` will set `ci` or `gcp`
  (names to be fixed by that project); nothing else sets it.
- *what*: `test` when the **record itself** carries a key in OTel's
  `test.*` namespace, as a record or resource attribute
  (`isTestRecord`, `internal/duckstore/instances.go`), else `app`.

So the values today are `dev/app` and `dev/test`; the list in the page is
built from data, never hard-coded.

Per record, not per process: a span of a test process with no `test.*`
key of its own (and none on its resource) is `dev/app`. Apps that put
their test markers on the resource get every record right. The doctor
will report processes whose records split.

`deployment.environment.name` is never read or written for `_env`.

### Index and the environment list

`_instances` gains a column for `_env`, shown in `loghorn.instances` as
`env_key`; its existing `env` stays `deployment.environment.name`.
**`env_key` is part of every index row's key**, for every kind (instance,
pid, launch, group): a test process whose records split between
`dev/app` and `dev/test` has one row per environment, each with its own
bounds and count. So the environment list, its times, the facet pickers
and "since this checkout began" are exact per environment. This touches
the `(kind, key)` primary key, `instRow.merge`, the `allInstancesView`
merge, `rebuildSQL`, and `Locate`/`DefaultFocus` (which should prefer
the app environment's rows). *(My call; the alternative, a first-value
`env_key` per row, makes `dev/test` vanish for processes whose first
record is not marked.)*

The page's environment box lists
`SELECT env_key, max(last_time) FROM loghorn.instances WHERE app_key = ?
GROUP BY env_key ORDER BY max(last_time) DESC`: always complete (the
writer upserts in the batch's transaction, as now), never a record scan.
Facet pickers (`FacetValues`, `FacetPairs`) narrow by the selected
environment the same way.

### The page

- **The focus is one visual group** in the header: app › environment ›
  worktree, boxed together and apart from the query controls, e.g.

  ```
  ┌ focus ────────────────────────────────────────────┐
  │ [ shop ▾ ] › [ dev/test ▾ ] › [ feature-x ▾ ]      │
  └───────────────────────────────────────────────────┘
  ```

  Each box has an "All" choice; setting one to All clears and disables
  the boxes after it. The environment box is a single select with a
  filter field, newest first; the worktree box lists repo + branch
  pairs (branch shown, repo when two repos share a branch name).
- Default environment: the one remembered for the app
  (`loghorn.focus.<app>`), else `dev/app` when the app has it, else the
  app's newest.
- URL parameter `env` (the `_env` value). `run`, `tests`, `at` are gone
  (read once for migration, above).
- Every record request already sends `focusJSON()`; it now carries `env`
  and the facets only.
- Range picker: a **"since this checkout began"** choice, enabled when
  repo and branch are set. It resolves to the earliest
  `first_time` of the index rows matching app + env + repo +
  branch: one timestamp, frozen into the query's `from` like any other
  relative range. The default range is unchanged. On `main` this is the
  branch's first record, which may be long ago; that is expected.

- **Copy link** (new; the page has none today): puts the page's URL,
  query and focus included, on the clipboard. When the range is
  relative it offers two entries, e.g. "Copy link (last 1h)", which
  keeps the range relative, and "Copy link (exact times 14:02–15:02)",
  which freezes it to the last result's resolved from/to, as the Save
  dialog's Absolute does (reuse that conversion). When the range is
  already absolute there is one entry. Lives in the header beside the
  breadcrumb; placement is the builder's call. Goes in plan 2.

### `loghorn query`, `here`, `ui`

- `repoFocus` (`workspace.go`) still locates the checkout; the focus it
  returns has no run. `-focus` accepts `repo, branch, env`.
- `query` with no `-focus` inside a checkout picks the checkout's
  environment as the page would (remembered isn't available on the CLI:
  `dev/app` when present, else newest).
- `here` shows app, environment, workspace, the other workspaces and the
  URL.

### Generated SQL (`-to-sql`, the page's SQL)

`ToSQL` writes the focus as the plain conditions above, with literals,
over the model views: e.g.

```sql
WHERE app_key = 'shop' AND env_key = 'dev/test'
  AND "vcs.ref.head.name" = 'main'
  AND "time" BETWEEN … AND …
```

The `-- focus:` note names the focus without instance counts.

`/api/query` with the SQL format no longer calls `Store.Query`. ToSQL
needs from a run only what it freezes: the resolved range (relative and
"all" bounds, "since this checkout began") and, for graph and heatmap,
the bucket and band edges. Compute those without reading records where
possible; where an edge depends on the data (`auto` buckets over `all`),
a cheap bounds query is acceptable, a full data query is not. Samples
take their columns from the query (or the favorite's saved columns), not
from a result. *How to split range/bucket resolution out of `Store.Query`
is the builder's call.*

### Storage and migration

`SchemaVersion` 4, a column step like version 3
(`internal/duckstore/migrate_v3.go`) that adds three stored columns.

**Promoted identity columns.** `vcs.repository.url.full` and
`vcs.ref.head.name` (OTel semantic-convention names) are today read per row
from `attributes` JSON (`identityColumn`, `internal/duckstore/model.go`):
only `service.name` (and the instance id, pid and
`deployment.environment.name`) are stored. A focus on them would parse
JSON for every record, against the 500 ms target. v4 stores them as
columns, filled with the same expression `identityColumn` uses
(resource first, strings only, "" as NULL), and the model views read the
columns. *(My call. It may also bear on issue #18, whose queries read
these columns over 4M rows; check after the migration.)*

**`_env`.** Added as v3 added `_ts`: the records table gains `_env`
(DuckDB file by `ALTER TABLE … ADD COLUMN` + `UPDATE`; each Parquet
archive copied through `exportParquet`), computed in SQL from the stored
row: `'dev/' || CASE WHEN <has a test.* or otel.resource.test.* key>
THEN 'test' ELSE 'app' END`. The SQL test rule must equal
`isTestRecord` (`rebuildSQL` already has the same rule; reuse it). Every
existing record came in live, so *where* is `dev`.

The index is rebuilt with `env_key` (the existing rebuild path).

Writers set `_env` and the promoted columns on every new row (`row()`),
and `validateRows` checks `_env` is non-NULL and the promoted columns
equal their `identityColumn` value.

## Constraints

- loghorn is public: no private app names in code, docs or tests.
- Pushdown: every page query that selects by time keeps a case in
  `TestPageQueriesPushTimeDown`; `_env` and facet conditions must not
  stop the `_ts` filter from reaching the scan.
- Performance target: 500 ms for page results on the user's store
  (~4M records). The focus conditions are column comparisons; they must
  not read `attributes` or `_raw` per row.
- Migration: resumable on failure (`SchemaFailure`), progress on serve's
  log, bounded memory (`exportParquet`).
- Old URL keys read for one release, as `service` was.

## Delivery

Two plans under this design:

1. **Environment replaces the tests scope:** schema v4 (`_env` and the
   promoted identity columns), writer, index `env_key` in every key, the
   environment box, `env` in URLs and `-focus`. In this plan `env` stops
   meaning `deployment.environment.name` (that facet is retired; an old
   `env=` value that isn't an `_env` value is dropped with the focus's
   other unknowns), the environment narrows record queries with
   `_env = ?`, and `tests=` is gone: `tests=only` maps to the app's
   newest `dev/test`. Runs still work, over the remaining id lists.
2. **Focus without runs:** remove runs, focus as
   column conditions in queries and SQL, `-to-sql` without the data
   query, "since this checkout began", help/README, old-URL handling
   for `run=` and `at=`.

## Left to the builder

- Names of internal Go types and functions after the removal.
- How range and bucket resolution split out of `Store.Query` for ToSQL.
- The index's internal column name for `_env`.
- Whether All apps should also take an environment (default: no).
