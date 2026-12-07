# Schema v2: versioned migrations, OTel columns, favorites instead of streams — design

Date: 2026-12-03
Status: approved 2026-12-03 (`docs/DECISIONS.md` D-034) and built in plans 1–3

## Intent

loghorn's storage and its sidebar are built around **streams**: a value
computed at ingest (`_stream`) that names a record's "kind". For logs it is
`labels.schema` (or the OTel scope, or `http-request`); for spans it is a
category from `record.spanRules` (`gen_ai`, `messaging`, `rpc`, `db`,
`http.server`, `http.client`) or, for an unclassified span, its name. The
concept happens to suit the small app loghorn was developed against, but it
doesn't generalize: other apps don't set `labels.schema`, and a hard-coded
span taxonomy is loghorn's opinion, not the user's.

This change:

1. Adds **schema versioning and migrations** so `loghorn.duckdb` and every
   Parquet archive always share one schema, and future schema changes have
   a safe path.
2. **Removes `_stream`** (and the code that computes it). The sidebar list
   that showed streams becomes a list of **favorites**: saved filters. Day 1
   gets useful built-ins (the five OTel span kinds, "Server · HTTP",
   "Client · DB", …); after day 1, users build filters on their own
   attributes and save them there.
3. **Promotes common OTel attributes to real columns**, named exactly as in
   OTel, so they filter and group fast in Parquet.
4. Renames `_service` to **`_app_key`**, to make plain that it is a value
   loghorn calculates and the key the UI and per-app settings hang off.
5. Makes favorites **discoverable by an LLM** through SQL, so an LLM can
   investigate an incident the way people use Scuba at Facebook: pick a
   window, chart a rate, break it down by column after column, compare with
   a baseline, pull samples, follow a trace.

## Goals

- One schema version across the DuckDB file and every Parquet file, checked
  at startup; migrations run in Go, resume after a crash, and never leave a
  mix of versions visible to queries.
- No stored, loghorn-invented classification of records. Anything that
  groups records is a filter the user can see and edit.
- Day-1 UX: with no configuration, a user can see HTTP requests served,
  database calls made, and each span kind, in one click.
- Favorites can be global or per app, can save their columns, and can save a
  relative or absolute time range. Existing favorites can be updated.
- An LLM with `loghorn query -sql` can list every favorite, reuse any
  favorite's filter inside its own query, and query well-known favorites as
  first-class views.
- Common attributes are typed columns, so group-bys and filters on them
  don't parse JSON per row.

## Non-goals

- An LLM creating or editing favorites. The LLM reads only; `-sql` stays
  read-only.
- Multi-line joining of plain-text lines (its own project; this design
  only stores plain-text lines as records).
- Down migrations. A binary never converts data back to an older version.
- Changing the text files (`loghorn.log`, `loghorn.traces.jsonl`) or their
  retention.
- A "split by attribute" control that lists an attribute's top values for
  pinning. It is the natural day-2 tool and should come next, but it is not
  in this design.

## Anti-goals

- A migration that can lose records, or leaves the DuckDB file and Parquet
  on different versions where a query can see both.
- Column names that an LLM has to learn: a promoted column is named exactly
  as its OTel attribute.
- Built-ins that hide how they work. Every built-in is a filter the user can
  open, read and change.
- Breaking a user's saved favorites or settings on upgrade without telling
  them.

## Constraints

- Startup ordering (`CLAUDE.md`): serve takes the data folder's lock, then
  opens the store (which may import text first), then binds. Migration runs
  after the lock and before the store opens; serve is unreachable while it
  runs. A failure undoes what came before so a supervisor can restart serve.
- `_raw` holds every record as captured, and `Engine.rebuild`
  (`internal/duckstore/writer.go:146`) rebuilds a record from it with the
  current normalizer.
- Parquet archives are read with `union_by_name` (`archiveSelect`), one
  file per closed day, kept `KeepDays` (3) days. Archive publishing already
  validates count, ids and hashes of `_raw` and `attributes` (`validate`).
- The engine's DuckDB config is locked in `harden()`; any setting the
  migration needs is applied before that or inside it.
- Performance target: 500 ms for results (memory: DuckDB perf target).
- loghorn is public: examples use generic app names.

## Approaches considered (migrations)

- **A. Rebuild from text on a version change.** Stamp versions; on mismatch
  move the old files aside and re-import the retained text. No migration
  code, but it ties every schema change to the text files staying complete
  (D-007 calls them the source of truth "for now").
- **B. Versioned migrations written in Go. (Chosen.)** Numbered steps,
  each transforming rows in Go or SQL, applied to the DuckDB file and to
  each Parquet file, stamped per file. The usual step re-normalizes rows
  from `_raw`, so a schema change needs no hand-written extraction SQL and
  doesn't depend on the text files.
- **C. Map old archives at read time.** Per-version SELECT adapters, no
  rewrite. Rejected: the files would hold different schemas, which breaks
  the core requirement.

Jim chose B, noting the migration needn't be pure SQL.

## Design

### 1. Schema versioning and migrations

**Version stamps.**
- The DuckDB file gets a table `_meta (key VARCHAR PRIMARY KEY, value
  VARCHAR)` with `schema_version`. A file with no `_meta` is version 1
  (today's schema).
- Each Parquet archive carries `loghorn.schema_version` in its key-value
  metadata (`COPY … (FORMAT parquet, KV_METADATA {…})`). A file without it
  is version 1.
- The current version is a Go constant in `internal/duckstore`.

**Startup.** After the lock, before the store opens (and so before the text
import):
1. Read the DuckDB file's version and every archive's version.
2. Any version above current: refuse to start with a message naming the
   file and both versions ("written by a newer loghorn"). Nothing changes.
3. Everything current: carry on.
4. Otherwise print one line ("loghorn: upgrading stored records to schema
   N…"), migrate, then carry on.

**Before the child starts.** `run -serve` starts serve inside run
(`startOneShot`) before it launches the command, and `serve.Start` opens the
store, so the migration finishes before the child process exists, and its
output is never lost or raced. That order is a requirement: the migration
must stay inside `serve.Start`'s open step, and nothing in `run` may launch
the child before `startOneShot` returns. The migration can fail with an
exit, which `CLAUDE.md`'s startup-ordering rule already requires to come
before the launch.

**Telling the user.** The number of files to migrate is known up front
(the DuckDB file plus each archive below current), so progress is a
counter, printed to stderr by serve (and so by `run -serve`):

```
loghorn: upgrading stored records to schema 2 (one time)
loghorn:   1/4 loghorn.duckdb (182,340 records)… done in 6.1s
loghorn:   2/4 records-2026-12-01.parquet… done in 2.3s
…
loghorn: upgrade done in 14.8s
```

On a terminal the current line also shows records done, updated once per
100,000 records (never per record: redrawing per row would slow the
migration); without a terminal, only the per-file lines print. The record
total in the per-file line comes from table and Parquet metadata, not from
a count of the rows. serve also writes the same progress to
`loghorn.migrating` in the data folder (removed when done). A client that
finds no socket reads it, so `loghorn status`, `run` and `query` say
"serve is upgrading stored records (2 of 4)" instead of "serve isn't
running". `run` in that state records to the incoming folder as it does
for a stopped serve (serve adopts it afterwards), and says so.

**Migration steps.** A step is a Go value: `{From int; Apply func(…)}`,
taking version `From` to `From+1`, applied to a row batch. Steps run in
order. A step may be:
- **Re-normalize**: rebuild each row from `_raw` with the current
  normalizer and write it in the new column layout. This is the usual step.
- **SQL**: a SELECT that maps the old columns to the new (a rename, a
  dropped column).

Re-normalize must **carry over** values that `_raw` can't reproduce:
`_id`; `_time` and `_time_inherited` (an inherited time came from a
neighbouring line); `_app_key` (it may have come from the run's service or
the `default` fallback); `_source`. Everything else is recomputed. (Today
`rowsToRecords` already rebuilds from `_raw` and keeps `_id`, `_time`,
`_time_inherited`, `_service`, `_source` and `_stream` from the row; the
migration does the same minus `_stream`.)

**Per file, resumable.**
- *Parquet:* for each archive below current: read it, apply the steps,
  write a temporary file beside it with the new version stamp, validate it
  (row count, ids, hash of `_raw`; `attributes` is expected to change under
  re-normalize, so it is not compared), fsync, rename over the original.
  This reuses `archiveDay`'s temp-validate-publish code path.
- *DuckDB file:* in one transaction, create the new `records` table (and
  any other changed table), fill it from the old one through the steps,
  validate as above, drop the old, rename the new, set `_meta`. The field
  tallies (`_fields`) are rebuilt from the migrated rows, since their key
  changes (see §2).
- Each file carries its own stamp, so a crash midway leaves every file
  either old or new; the next start migrates only what's left. Queries
  never run during migration (serve isn't bound yet).

**Disk space.** A Parquet rewrite needs one extra file's space at a time;
the DuckDB rewrite needs room for a second copy of the hot table. On a
write failure, the step stops, the partial file is removed, and serve exits
with the error.

**Tests.** A fixture data folder at version 1 (DuckDB file + two archives,
including an inherited-time row, a row whose app came from a run, and a row
with no app) migrates to version 2 with the expected columns and values; a
crash injected after the first archive resumes correctly; a version-3 file
refuses to start.

### 2. The version-2 records schema

Fixed columns, in table order. Loghorn's own calculated columns keep the
`_` prefix; every other column is named exactly as its OTel attribute and
must be double-quoted in SQL.

| Column | Type | Source |
|---|---|---|
| `_id` | BIGINT | unchanged |
| `_time` | TIMESTAMP_NS | unchanged |
| `_time_inherited` | BOOLEAN | unchanged |
| `_source` | VARCHAR | unchanged (`log` or `otel`) |
| `_app_key` | VARCHAR | renamed from `_service`; same calculation (`record.ServiceKey`, then run's service, then `default`) |
| `"service.name"` | VARCHAR | resource attribute, else record attribute |
| `"service.namespace"` | VARCHAR | as above |
| `"service.instance.id"` | VARCHAR | as above |
| `"deployment.environment.name"` | VARCHAR | as above |
| `"process.pid"` | BIGINT | as above |
| `"otel.scope.name"` | VARCHAR | scope name |
| `trace_id` | VARCHAR | unchanged |
| `span_id` | VARCHAR | unchanged |
| `parent_span_id` | VARCHAR | unchanged |
| `"span.kind"` | VARCHAR | spans: `kind` lower-cased (`client`, `server`, `internal`, `producer`, `consumer`); NULL for logs |
| `severity` | VARCHAR | unchanged |
| `message` | VARCHAR | unchanged |
| `duration_ms` | DOUBLE | unchanged |
| `attributes` | JSON | unchanged: every normalized field, flat, dotted keys |
| `_raw` | BLOB | unchanged |

Removed: `_stream`.

Notes:
- `trace_id`, `span_id`, `parent_span_id` keep their names: they are the
  OTLP field names already. `severity`, `message` and `duration_ms` are
  loghorn's normalized fields and keep theirs.
- "Resource first": OTLP resource attributes are stored under
  `otel.resource.` in `attributes`; the column takes the resource value,
  else the same key at the record's top level. `attributes` keeps both.
- `"span.kind"` uses the OTel attribute name for span kind. The UI shows
  the values in upper case (CLIENT, SERVER, …).
- `_time` stays `_time`: the record's own `timestamp` is still in
  `attributes`, and `_time` is the parsed, possibly inherited time.

**Removing `_stream` and its calculation.** Delete `spanRules`,
`SpanStream`, the `Stream*` constants that only they use, the `span.type`
field the spans carry (it is the same classification, stored in
`attributes`), `otlpStream`, `HTTPRequestStream`, and `Record.Stream`.
`record.Normalize` no longer rejects a log line for having no stream label:
any JSON object (or YAML document) becomes a record. **A plain-text line
becomes a record too** (today it never reaches DuckDB): `_source = log`,
`message` = the line, `severity` from the adapter's detection, `_app_key`
from the run or the fallback, `attributes` holding only what loghorn adds;
no new columns. Records stored before v2 had no plain-text rows; the
migration doesn't import them from the text files. Multi-line joining (a
separate project, session `multiline-ingestion`) groups lines before
Normalize, so a joined stack trace arrives as one record with a multi-line
`message`. *Builder: check what else rejection protected against (for
example, stray JSON lines in a test run's output) and say so in the plan.* `record.AllStreams`, `/api/streams`,
`/api/kinds` and the pins API go away (see §4).

**Field tallies and schema inference.** `_fields` is keyed by
`(day, service, source, kind, path)`; it becomes `(day, app_key, source,
path)`. Inference (`schema.FromTallies`) then infers one schema per app and
source; it supplies types and field settings, not the column list.
Field settings (`fields-<source>.toml`) already apply to every kind of a
source, so they are unaffected in meaning.

**Columns come from each result** (Jim's choice, over a per-app-and-source
column list). With no kinds, the table's columns are the fields the matching
rows actually have: the server tallies field paths over the query's rows
(range, app, filters, search) in a light second query beside the samples,
and the page shows those columns, in the order the inferred schema gives.
A favorite with saved columns shows exactly those. A field's type comes from
the app-and-source schema; a path whose type differed between former kinds
widens there, so the plan should check filters and sorts on such a field
still behave. Measure the tally query against the 500 ms target.

### 3. Nested and dotted keys

OTel attribute keys are flat strings; a dot is a naming convention, not
nesting. The semantic conventions contain keys that are both a value and the
prefix of a longer key (`db.system` and `db.system.name`;
`deployment.environment` and `deployment.environment.name`), so a nested
representation (DuckDB STRUCT) can't hold them. loghorn keeps flat dotted
names, as `record.flatten` already produces: `{"http":{"route":"a"}}` and
`{"http.route":"a"}` are the same field `http.route`.

**Collision.** When a record has both spellings of one path with different
values, today the first written wins by key order and the other is dropped
silently. In v2:
- the literal dotted key wins (it is how OTel spells attributes);
- the nested value is stored under `_nested.<path>` in `attributes`, so it
  is not lost and can be queried;
- `_raw` keeps both, as before.

**SQL traps, documented and avoided.** In DuckDB, `attributes->>'http.route'`
finds the flat key, but `attributes->>'$.http.route'` (JSONPath) looks for
the nested form and returns NULL silently; an unquoted `service.name` reads
as table `service`, column `name`. The SQL model adds a macro
`loghorn.attr(key)` that reads `attributes->>key` (and a typed variant if
cheap), and the `-sql` help text, `loghorn.tables` and the column comments
show the right forms.

### 4. Favorites replace streams and pins

The sidebar box that listed streams lists favorites. The stream pins
(`pins.toml`, `/api/pins`) are removed in favour of pinned favorites; on upgrade, each pinned stream is converted into
a per-app favorite with the equivalent filter where one exists (a pinned
`labels.schema` value becomes `labels.schema = <value>`; a pinned span
category becomes the matching built-in, so the pin is dropped), and loghorn
prints what it converted.

**Converting streams on upgrade.** Saved favorites carry `stream` today,
and pins name one; both are converted once, by plan 2, when it first reads
a config folder without the new format marker, and loghorn prints what it
converted. A stream becomes a filter:

| Old stream | Filter |
|---|---|
| a `labels.schema` value | `labels.schema = <value>` |
| from `event.name` / `otel.scope.name` | `event.name = <value>` / `"otel.scope.name" = <value>` |
| `otel` (OTLP log with neither) | `loghorn.source = otlp`, `event.name` and `"otel.scope.name"` absent |
| `http-request` | `httpRequest.*` present (the builder picks the key, e.g. `httpRequest.requestMethod`) |
| a span category (`db`, `http.server`, …) | the matching built-in's filters |
| an unclassified span (its name) | `message = <name>` (the span name is `message`) |
| `*` | no filter |

A converted pin becomes a pinned per-app favorite named after the stream;
one that maps to a built-in pins that built-in instead. An existing favorite
keeps its `columns` as saved columns ("Save columns" on), since they were
chosen by hand; it stays per-app.

**Pinning.** Pins stay, as a property of a favorite rather than a list of
streams: a pinned favorite goes to the top of the list, in the order it was
pinned (drag to reorder within the pinned group is left to the builder).
Pinning a built-in saves its override with the pin set; "Reset" keeps the
pin. A pin follows the favorite's scope: pinning a global favorite pins it
under every app. Below the pinned group: built-ins, then the rest by name.

**A favorite** stores (extending `internal/favorites.Favorite`):
- `name`; optional `description` (one line, shown in the list and given to
  the LLM);
- `id`: a stable SQL-safe slug, set when the favorite is created and kept
  through renames (`server_http`);
- `scope`: `app` (stored in that app's config folder, as today) or `global`
  (stored in the global config folder, `svcconf` base);
- the query: source, filters, search, sort, view and its settings, as
  today, without `stream`;
- `range`: as today, relative (`from = "1h"`, `to = "now"`) or absolute
  (RFC 3339 times);
- `pinned` and its position in the pinned group;
- `columns`: saved only when the user ticks "Save columns". Without them
  the favorite shows the columns its results have, as any query does.

**Saving.**
- Save updates the favorite that is open; Save as new makes a copy.
  Rename and delete are on the favorite's menu.
- The Save dialog has: name, description, scope (This app / All apps),
  "Save columns" (off by default), and the time range shown as it will be
  saved, with a Relative/Absolute switch. It starts Relative when the
  current range is relative and Absolute when it is absolute (after a zoom,
  say).

**The list.**
- Under one app: that app's favorites and the global ones, built-ins
  included.
- Under All apps: global favorites, plus every app's favorites labelled
  with the app. Opening an app favorite under All switches to that app.
  (Today All is read-only for pins and favorites; that rule changes only
  for the list, not for writes of per-app settings.)
- Opening a favorite applies its query and its range.

**Counts.** Every favorite shown in the list carries its count for the
range, as streams do today. Counts come from one query per list load: a
single scan with one `count(*) FILTER (WHERE <favorite's where_sql>)` per
favorite, so the cost is one pass, not one per favorite. Under All, every
listed favorite is counted over all apps (an app favorite over its app).

**Built-ins for logs and spans** (global):
- "Errors": `severity` in ERROR, CRITICAL, ALERT, EMERGENCY. A span with
  error status is already stored with severity ERROR.
- "Stack dumps": any of `exception.stacktrace` present (logs); an
  `exception` event carrying `exception.stacktrace` in `events` (spans; a
  contains test on the stored array, measured against 500 ms); a common
  logger key present (`stack`, `stacktrace`, `stack_trace`, `err.stack`,
  `error.stack`); or `message` matching a stack header (Go `panic:` or
  `goroutine N [`, Python `Traceback (most recent call last)`, Java
  `Exception in thread` or a `\tat ` frame, Node `    at `), matched on
  any line of `message`, not only the first: a joined trace starts with
  the log line before the exception (multi-line joining design), so the
  header is often the second line. Until
  multi-line joining lands, a plain-text trace matches on its header line
  only, and the frames are its neighbouring records.

**Built-ins for spans** (global):
- the five kinds, always shown, with a zero count when empty:
  `"span.kind" = client`, `server`, `internal`, `producer`, `consumer`;
- "Server · HTTP": `"span.kind" = server` and `http.request.method` (or
  legacy `http.method`) present;
- "Client · HTTP": client and HTTP method present;
- "Client · DB": client and `db.system.name` (or `db.system`) present;
- "RPC", "Messaging", "Gen AI": the presence tests in today's `spanRules`;
  shown only when they match something in the range.

Built-ins live in code. Editing one and saving writes a global favorite
with the same `id`, which replaces it in the list; "Reset" deletes that
copy and brings back the current built-in. A user can hide a built-in.

The filters need an operator for "attribute is present" (and its negation)
if the query language lacks one; it compiles to `attributes->>key IS NOT
NULL` or, for a promoted column, `col IS NOT NULL`. Precedence among the
built-ins (a gen_ai span over HTTP is Gen AI, not HTTP) is expressed in
their filters (HTTP built-ins exclude gen_ai), not by first-match code.

**Performance.** Presence tests on `attributes` parse JSON per row. Measure
"Server · HTTP" and "Client · DB" over three days of Parquet against the
500 ms target; if they miss, promote `"http.request.method"` and
`"db.system.name"` to columns in this same schema version rather than
adding a version later.

### 5. The SQL surface for an LLM

The SQL model (`internal/duckstore/model.go`) today makes one typed view per
stream (`logs."<stream>"`, `spans."<stream>"`). It becomes:

- `logs` and `spans`: one view each over every record of that source, with
  the v2 fixed columns (`_app_key` exposed as `app_key`, `_time` as `time`,
  `_raw` as `raw`, as the model does today) plus `attributes`.
- `loghorn.favorites`: every favorite of every app plus the global ones,
  built-ins included (`-sql` has no current app, and none is added): `id`, `name`, `description`, `scope`, `app_key` (NULL for
  global), `source`, `where_sql` (the favorite's filters and search as a
  SQL boolean expression over the `logs`/`spans` view, compiled by the same
  code as the page's queries), `range_from`, `range_to`, `columns`, `url`
  (the page link).
- `favorites."<id>"`: a view per **global** favorite that saved its
  columns (Jim: global queries are the ones that become views; per-app
  ones are rows in `loghorn.favorites` only, so ids never clash across
  apps): `SELECT
  <columns> FROM spans WHERE <where_sql>` (and the app, for an app
  favorite). The view has no time range; the caller adds `WHERE time …`,
  which DuckDB pushes down to the Parquet scan. `loghorn.favorites` lists
  the saved range as a default.
- `loghorn.fields`: from the tallies: `source`, `path`, inferred type, how
  many records had it in the range, so an LLM can find what to group by
  beyond the fixed columns.
- `loghorn.attr(key)`: see §3.

The page's queries and the SQL views compile through one path (`tosql`),
so a favorite returns the same rows in both. The `-sql` help text gains a
short "investigating an incident" example: rate over time from a favorite,
group by a column, then samples.

### 6. `_service` → `_app_key`, Service → App

- Column `_service` → `_app_key`; SQL model column `service` → `app_key`.
- UI label "Service" → "App"; `?service=` → `?app=`. The old parameter is
  still accepted and rewritten in the address bar.
- API JSON field `service` → `app`, with the old name accepted on input for
  one release.
- Saved favorites don't store the app (`query.Query.Service` is `toml:"-"`),
  so no saved files change. Config folders are named by the app's value
  and don't move.
- `record.ServiceKey` → `record.AppKey`, and code names follow, so the code
  and the column agree.

## Calls made (correct any)

- **Built-in mechanism**: built-ins in code, overridden by a saved global
  favorite of the same `id`, with Reset (chosen over seeding copies into
  the user's file, which would freeze them at the version that wrote them).
- **Save's range** starts Relative unless the current range is absolute.
- **Logs get Errors and Stack dumps** (Jim added both views). Text search
  targets `message` by default with "whole line" (`_raw`) as an option, if
  measurement shows `_raw` search misses 500 ms over three days.
- **Sub-presets** other than "Server · HTTP" and "Client · DB" appear only
  when they match; the five kinds always appear.
- **Collision rule**: dotted key wins; nested value kept under `_nested.`.
- **`"span.kind"` values** stored lower case, shown upper case.
- **Pins and saved favorites' streams** are converted to filters on
  upgrade (table in §4); old favorites keep their columns as saved columns.
- **Counts** for every listed favorite, from one batched scan.
- **`-sql` sees every app's favorites**; only global favorites become views.
- **Version 1** is "no stamp"; no stamp is ever written for version 1.

## Left to the builder

- The exact Go shape of a migration step and the batch size.
- How the per-app favorites under All are labelled and sorted.
- The favorite `id` slug rules and how a clash is resolved.
- Whether `loghorn.attr` gets typed variants (`attr_int`, …).
- The wording of upgrade and refusal messages.
- Splitting into plans. Suggested order: (1) versioning and migration
  framework with the v2 schema and `_app_key`; (2) favorites replace
  streams and pins, built-ins, Save dialog; (3) the SQL surface for the
  LLM.

## Sequencing

Plans land on main one at a time. Between plan 1 and plan 2 the sidebar's
stream list, the Heatmap's `*` stream, pins and the per-stream SQL views
may be broken (Jim: acceptable); plan 1 needs no stopgap. Each plan's
commits must still build and pass the tests that remain (tests of removed
behaviour are deleted with it). Plain-text records land in plan 1, so the
`multiline-ingestion` joiner can build on them.

## Related

- `docs/superpowers/specs/2026-11-26-otel-sql-tables-design.md` (draft,
  not accepted) proposed snake_case column names and conceptual tables.
  This design supersedes it on naming (exact OTel names) and on the shape
  of the SQL surface.
- D-007 (text files are the source of truth) is unchanged; migrations don't
  depend on it.
