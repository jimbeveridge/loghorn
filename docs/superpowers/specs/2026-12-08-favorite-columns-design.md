# Favorites carry columns: pinned, hidden and adaptive fill

Status: awaiting approval, 2026-12-08. Issue #9.

## Intent

loghorn's users are mostly not log-tool experts. Day 1 has to be easy: the
first page they see must show a useful table with no setup. If a user needs
two hours of customizing to get a good first view, loghorn has failed.

Today the columns come from one of two places:

- **Inferred.** When `Query.Columns` is empty, `schema.DefaultColumns`
  (`internal/schema/infer.go`) picks up to 8 columns from the matched
  records: the source's lead fields, the always-shown fields, the attributes,
  then the most common other fields. The pick is redone on every query, so
  the columns change when the range or filters change.
- **Fixed.** When `Columns` is non-empty, exactly those columns show. A
  favorite saved with columns pins them all, and a column it names that the
  data lacks shows up empty.

A user can't keep the columns they care about and still see new fields
appear. A column they remove (`hiddenThisQuery`) comes back after the next
favorite or reload. And no favorite (built-in or not) brings columns that
suit it: "Server · HTTP" narrows the rows, but the columns are still the
generic inferred ones.

This design makes the columns part of what a favorite is, combines chosen
and inferred columns in one model, and makes the starting view a favorite.

## Goals

- A new user's first page shows a good table with no setup.
- Clicking a built-in favorite gives columns that suit it.
- Users can keep the columns they want and still see adaptive ones, or turn
  adaptive columns off.
- A column the user removes stays removed.
- Column and filter edits are remembered across restarts and never lost
  silently. A one-click Revert gets back to a known-good view.
- The Columns picker shows which columns are displayed and how common each
  field is (the original #9 complaints).

## Non-goals

- Separate saved "column sets" or "views" that favorites refer to. There is
  one kind of saved object, the favorite. This can be revisited if users ask
  to share columns between favorites.
- Auto-saving edits into a favorite.
- Per-favorite unsaved drafts.
- Runs mode's columns: they stay as they are (`RUNS_COLUMNS`).
- Table, Graph and Heatmap views: their columns come from group-by and
  aggregates, as today. This design is about Samples.

## Anti-goals

These would make the design fail even if it works technically:

- Columns that jump around or reorder when the range changes.
- A removed column that comes back by itself.
- Any choice or mode the user must make before seeing data.
- Clicking a favorite and getting something other than that favorite.

## Approaches considered

1. **Favorites carry columns, as pinned + hidden + fill (chosen).** One
   saved object. The current page state is a working copy of a favorite,
   like a document opened from a file.
2. **Separate column sets that favorites point to.** This lets several
   favorites share columns, but users have two kinds of saved object to
   learn and a link between them. That works against day 1. Kibana splits
   saved searches from data views this way; Seq's signals hold filters only.
3. **Auto-save edits into the open favorite.** One less button, but a stray
   drag permanently changes the default view. Filters would have to
   auto-save too, or the rule is inconsistent, and then any exploration
   destroys the favorite it started from. Datadog and Kibana both use an
   explicit save.
4. **A draft per favorite** (each favorite keeps its own unsaved edits).
   Nothing is ever lost, but clicking a favorite no longer gives that
   favorite. Instead, browser Back after opening a favorite restores the
   previous state.

## Design

### The column model

A query's Samples columns are three things:

- **Pinned** (`columns`): the columns the user chose, in their order. They
  come first and never move.
- **Hidden** (`hide`, new): paths never shown as adaptive columns. Pinning a
  hidden path takes it off the hidden list.
- **Fill** (`fill`, new, a boolean; the UI calls it "Adaptive"): when on,
  inferred columns follow the pinned ones, up to the column limit
  (`maxDefaultColumns`, 8, counting pinned columns too). When the pinned
  columns already reach the limit, fill adds none.

This covers every case:

| Case | Pinned | Fill |
|---|---|---|
| Fully adaptive | none | on |
| Chosen columns plus adaptive ones | some | on |
| Chosen columns only | some | off |

**Pinned columns absent from the results are dropped.** A pinned path that no
matched record holds is left out of the result. This lets a favorite pin
both the old and new OTel names (`http.status_code`,
`http.response.status_code`) and show whichever the data uses. It also keeps
stale pins out of the way. When nothing matched at all, keep today's
fallback (the schema's own default columns), so the table keeps its
headings.

**Compatibility, with no migration.** `fill` is omitted when unset. When it
is unset it is derived: on when `columns` is empty, off when it isn't. So
existing saved favorites and URLs behave exactly as today. The page writes
`fill` explicitly whenever the user changes the toggle or the pins.
(Builder's call: `*bool` in Go, or another way of encoding "unset".)

### Better inference for fill

Fill uses the same ranking as `DefaultColumns`, with two more rules:

- **Most rows.** A field is a fill candidate only if at least half of the
  matched records hold it. The lead and always-shown fields are exempt: they
  are the basic fields, so they follow today's rules.
- **Not constant.** A field with the same value in every matched record is
  skipped, because it uses a column and tells the user nothing (for example
  `service.name` when only one service is running).

`fieldCounts` (`internal/query/sqlrun.go`) already counts the keys over the
matched records. The constant check is new work, so keep it within the
500 ms target: test only the few candidates that would actually be picked
(e.g. `count(DISTINCT …)` or `approx_count_distinct` over the top
candidates), not every key. Measure it with `BenchmarkSamplesNoColumns`.

Field counts are needed whenever fill is on or any column is pinned (for the
absent-drop rule). Today they are computed only when `columns` is empty.

The result marks each column that fill added (e.g. `Column.Adaptive bool`),
so the page can style it.

### Stable adaptive columns

Adaptive columns must not reorder when counts shift. The page keeps the
order of the previous result's adaptive columns: any that are still chosen
keep their relative order, and new ones go after them. This is done in the
page when it draws the header. The server stays stateless.

### Editing columns in the table

- **Adding a column** (from the picker) pins it, at the end of the pinned
  columns.
- **Moving a column** pins it at its new position. A pinned column dropped
  among the adaptive ones goes to the end of the pinned columns, because
  pinned columns always come first.
- **Removing a column** unpins it if it is pinned, and adds it to `hide`.
- **The Adaptive toggle** sets `fill`. It sits with the Columns control in
  the sidebar.
- Width, label and type edits stay field settings (`fields-<source>.toml`),
  as today. They don't pin anything.

`hide` replaces `hiddenThisQuery`: removals now last as long as the state or
favorite they belong to.

### Built-in favorites carry columns

Two new built-ins open the default view, one per mode, listed first:

- **All spans** (`all_spans`, Spans, no filters): pinned timestamp, name,
  duration_ms, service.name; fill on.
- **All logs** (`all_logs`, Logs, no filters): pinned timestamp, severity,
  message; fill on.

Both have `ShowEmpty` set.

Existing built-ins get pinned columns, with fill on. Where OTel renamed an
attribute, pin both names; the absent-drop rule shows the one the data has.

| Built-in | Pinned columns |
|---|---|
| Server · HTTP | timestamp, http.request.method, http.method, http.route, http.response.status_code, http.status_code, duration_ms |
| Client · HTTP | timestamp, http.request.method, http.method, server.address, url.full, http.url, http.response.status_code, http.status_code, duration_ms |
| Client · DB | timestamp, db.system.name, db.system, db.query.text, db.statement, duration_ms |
| Errors (spans) | timestamp, name, service.name, exception.type, plus the span's status message |
| Errors (logs), Stack dumps | timestamp, severity, message |
| Kind, RPC, Messaging, Gen AI | none (fully adaptive) |

The builder confirms each path against how loghorn stores span attributes and
status (`record.IsSpanAttribute`, the model's status column), and trims a row
whose pinned columns would pass the limit of 8. Pinning both old and new
names counts toward the limit only for names actually shown, because absent
pins are dropped first. If needed, raise the limit when pins are dropped this
way.

### The current state and the open favorite

The page's state (filters, search, sort, view, columns, `hide`, `fill`) is a
working copy. `openFav` names the favorite it came from.

| Action | Effect |
|---|---|
| Open a favorite | Its query is copied into the state (as `openFavorite` does now), and it becomes `openFav`. This adds a history entry, so Back restores the previous state. |
| Edit filters, search, sort, view or columns | Only the state changes. |
| **Modified** | The state differs from `openFav`'s query. The header shows "*Name* · modified". |
| **Save** | Write the state into `openFav` (a built-in writes its global override, as Save does today). |
| **Save as…** | The existing Save dialog, as a new favorite. |
| **Revert** | Reopen `openFav`. |

**What Save writes.** Header Save writes the state's filters, search, sort,
view and its explore settings, columns, `hide` and `fill` into `openFav`,
and keeps the favorite's own saved range. It doesn't open the dialog. It
doesn't write the current range, because that would freeze a built-in on
"from all, to now" to whatever range is on show, and break `openFavorite`'s
rule that a favorite on the default range opens in the range on show.
Changing a favorite's range stays a job for the Save dialog. The dialog's
"save columns" checkbox (`fd-columns`) goes: columns, `hide` and `fill` are
part of a favorite now and are always saved. (My call.)

**Overrides saved before this change.** A global override of a built-in
saved before built-ins had columns holds `columns: []` with `fill` unset.
Then an empty list never meant "I chose adaptive", so when an override has
no columns and no `fill`, it takes the built-in's columns, `hide` and `fill`
from code (in `applyOverride`). Without this, users who once saved over a
built-in would never see its new columns. (My call.)

What counts toward "modified": filters, search, sort, view and its explore
settings, columns, `hide`, `fill`. What doesn't: the time range (built-ins
already open in the range on show, so a favorite with no range of its own
isn't changed by a range edit), the focus, and the app.

**Editing a filter never replaces the columns.** The absent-drop rule and
fill adapt them to the new data, so the page never has to decide whether a
filter change was "substantial".

**Removing every filter and the search drops `openFav`** (no label), unless
the favorite itself has none (All spans, All logs). The columns stay.

**Header.** The favorite's name and the "· modified" marker go where the
results header names the view today (`rootLabel`). Save and Revert appear
next to the marker only while the state is modified.

**Reset** opens the mode's default built-in (All spans or All logs). It's a
small button in the results header, shown whenever the state isn't that
built-in unmodified. (My call: this gives a beginner a visible way back
without going through the favorites list.)

**Opening a favorite is a history step.** Today the page writes its URL with
`replaceState` (`saveURL`). Opening a favorite pushes an entry instead. The
trace and aggregate views already keep a crumb stack in `history.state`
(`nav.js`): the new entry must fit that stack (`navState`, `syncNav`), and
Back from a trace still closes the trace first.

### Remembered across restarts

The state, including `openFav`, is remembered per app and mode in
`localStorage` under `loghorn.state.<app>.<source>`, next to the per-app
focus (`loghorn.focus.<app>`).

- On load with a `q` in the URL, the URL wins, as today.
- On load with no `q`, the page restores the remembered state for the app and
  mode. If there is none, it opens the mode's default built-in.
- Switching mode (`setMode`) saves the current mode's state and restores the
  new mode's state (or its default built-in). Today it closes the open
  favorite and shows every record. Runs mode is unchanged.
- Switching app does the same, per app. All (`*`) has its own key,
  `loghorn.state.*.<source>`. (My call.)
- Opening an app favorite under All (which switches to that favorite's app,
  as `openFavorite` does today) first saves the All state under All's key.
  The opened favorite then becomes the target app's state, replacing that
  app's remembered state, as opening any favorite does. Back restores the
  previous state. (My call: clicking a favorite always gives that favorite.)

### The Columns picker

This covers the original #9 complaints:

- Sorted alphabetically by path.
- Each field shows whether it is displayed (pinned, or adaptive), and
  whether it is hidden.
- Each field shows how often it appears in the matched records, as a
  percentage (from the same field counts).
- It takes less room in the sidebar than today. The layout is the builder's
  call, within the sidebar's `.sb-field` row rules (CLAUDE.md, Web view).

## Constraints

- The server requires `plot` and `order` to be count or one of the
  aggregates (`syncAggregates`). Nothing here changes aggregates, but the
  "modified" comparison must use the same normalized query that
  `openFavorite` applies (unset sort field, default range), or a freshly
  opened favorite reads as modified.
- Every async loader drops superseded answers (CLAUDE.md). Restoring a
  remembered state on a mode or app switch must go through the existing
  sequenced loaders.
- App favorites can't be written under All (`*`). Save on an app favorite
  under All stays refused, as today.
- Tests must not touch the real `~/.config/loghorn` or a real serve.

## Decided after review

**Built-ins are overridden globally only.** Columns depend on the app (one
app's All spans might want `http.route`, another's `job.name`), but per-app
overrides of built-ins are left out until usability testing shows a need.
A built-in's override stays in the global file, and a built-in's id in an
app file stays an ordinary favorite (`isBuiltin` in
`internal/favorites/favorites.go`).

**SQL favorite views use the pinned columns, built-ins included.** Today
`favoriteView` (`internal/store/sql.go`) makes a `favorites."<id>"` view for
every global favorite with saved columns. That stays, so built-ins with
pinned columns gain views (`favorites.server_http` and the rest), which is
useful for `query -sql`. A view selects the pinned columns only. Fill and
`hide` have no SQL form and are ignored, and the absent-drop rule doesn't
apply, so a view that pins both an old and a new OTel name shows both, one
of them empty. A fully adaptive favorite (no pins) gets no view, as today.
Update `topHelp` and README (kept equal by `TestReadmeUsageMatchesHelp`) to
say a view holds the favorite's pinned columns, including both names where
OTel renamed an attribute.

## Left to the builder

- How `fill` encodes "unset" in Go, TOML and JSON.
- How the constant-field check is computed within the 500 ms target.
- How adaptive columns are styled.
- The picker's layout.
- The exact attribute paths in the built-ins' columns, and trimming to the
  limit.
