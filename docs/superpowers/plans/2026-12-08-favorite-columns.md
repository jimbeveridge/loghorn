# Favorites carry columns — Implementation Plan

> **For agentic workers:** executed with the `orchestrating-plans` skill: one task runner per task, each with its own fresh reviewer. Steps use checkbox (`- [ ]`) syntax.

**Goal:** Samples columns become pinned + hidden + adaptive fill, favorites (built-in ones included) carry them, and the page's state is a remembered working copy of an open favorite with Save / Revert / Reset.

**Architecture:** The server gains `hide` and `fill` on `query.Query`, a fill ranking in `schema`, and absent-drop / constant-skip / adaptive marking in `sqlrun.samples`. Built-ins gain columns in `favorites/builtins.go`. The page's column logic that can be pure (move, remove, stable order, "modified", storage keys) goes in a new DOM-free module `internal/web/static/columns.js`, unit-tested with `node --test`; `app.js` wires it.

**Tech Stack:** Go (DuckDB via `internal/query/sqlrun.go`), BurntSushi/toml, vanilla ES modules, Node 26 `node --test`, Playwright browser checks against `go run ./internal/web/demo`.

**Spec:** `docs/superpowers/specs/2026-12-08-favorite-columns-design.md` (approved 2026-12-08). Read it before your task; it is the source of truth for behaviour this plan does not restate.

## Global Constraints

- Column limit is `maxDefaultColumns` = 8, counting shown pinned columns. Pinned columns themselves are never cut by the limit; fill adds `max(0, 8 - shownPinned)`.
- `fill` unset means: on when `columns` is empty, off otherwise. Go encodes it as `Fill *bool` with `json:"fill,omitempty" toml:"fill,omitempty"`; the page keeps `state.fill` as `true`, `false` or absent, and writes it only when it is a boolean.
- `hide` is `Hide []string` with `json:"hide,omitempty" toml:"hide,omitempty"`.
- Runs mode (`source: "runs"`) and the Table / Graph / Heatmap views are unchanged: no field counts, no absent-drop, no fill there.
- Samples p50 stays under 500 ms on `BenchmarkSamplesNoColumns` (`internal/duckstore/bench_test.go`).
- localStorage key for remembered state: `loghorn.state.<app>.<source>`, with `*` for All; value is JSON `{"q": <saved query>, "fav": "<fav= value or empty>"}`.
- Default built-in per mode: `all_spans` (otel), `all_logs` (log).
- Every async loader drops superseded answers (CLAUDE.md, Web view). Restoring state goes through the existing `loadSchema` / `reloadLists` / `runQuery` sequence.
- Tests and demos must not touch `~/.config/loghorn` or a real serve: `HOME` at a temp dir, demo on port 8797 (check `lsof -nP -iTCP:8797 -sTCP:LISTEN` first; kill only a demo you started).
- Follow `CLAUDE.md`'s Web view rules (`.sb-field` rows, `[hidden]` rule, `navState`/`syncNav`, `preventDefault` on mousedown for buttons in redrawing controls).

## Review Focus

1. A pinned **non-attribute** field (`timestamp`, `name`, `duration_ms`, `severity`, `message`) is wrongly dropped as "absent" because it is not a key of `attributes` — Task 1 pins these in a test over a real backend.
2. A freshly opened favorite (built-in, override, or user) reads as **modified** because normalization differs (sort field, default range, view, unset vs derived `fill`, plot/order defaults) — Task 3 `isModified` tests and Task 6 browser check.
3. **Back** after opening a favorite in the same mode doesn't restore the previous state (`followURL` returns early on same source today), or Back with a trace open no longer closes the trace first — Task 6.
4. An **old link or saved favorite** (columns set, `fill` absent → fixed columns; columns `[]` → adaptive) changes behaviour — Task 1 Go test, Task 3 node test, Task 2 override test.
5. **Unreadable or stale remembered state** (bad JSON in localStorage, a `fav` that no longer exists, rapid mode/app switching) shows an error, a wrong mode, or a superseded table — Task 7.

---

### Task 1: Server — pinned, hide, fill in samples

**Files:**
- Modify: `internal/query/query.go` (Query fields + `FillOn`), `internal/query/run.go` (Column, Result, `samplesRows`, `intervalColumns`), `internal/query/sqlrun.go` (`samples`, new constant check), `internal/schema/infer.go` (fill ranking)
- Test: `internal/schema/infer_test.go`, `internal/query/run_test.go` (or the sqlrun test file the existing samples-column tests live in)

**Interfaces:**
- Produces:
  - `Query.Hide []string`, `Query.Fill *bool`; `func (q Query) FillOn() bool`
  - `Column.Adaptive bool` (`json:"adaptive,omitempty"`)
  - `Result.FieldCounts map[string]int` (`json:"fieldCounts,omitempty"`), set for samples outside Runs: how many matched records hold each path (Task 5 shows it as a percentage of `Matched`).
  - `type FillCandidate struct { Path string; Basic bool }` and `func FillRanking(source string, fields []Field, matched int) []FillCandidate` in `schema`.

- [ ] **Step 1: Write failing schema tests** in `infer_test.go`:
  - `TestFillRankingHalfRule`: fields with Counts {timestamp:10, name:10, duration_ms:10, a:6, b:4}, matched 10, source otel → paths include `a`, exclude `b`; `timestamp`,`name`,`duration_ms` have `Basic: true`.
  - `TestFillRankingBasicExempt`: `severity` with Count 1 of matched 10 on a log source is still returned, `Basic: true`.
  - `TestFillRankingOrderMatchesDefault`: for the existing DefaultColumns fixtures, with every Count == matched, the first 8 ranked paths equal `DefaultColumns(...)`.
  - Basic = the source's lead fields, `alwaysColumns`, and `kind` for spans. Attributes and the rest are not Basic (they must pass both rules).
- [ ] **Step 2: Run** `go test ./internal/schema/ -run FillRanking` → FAIL (undefined).
- [ ] **Step 3: Implement `FillRanking`** sharing the ordering code with `DefaultColumns` (same lead → always → kind → attributes → rest-by-count order, same `shown` rule). A non-Basic field passes only if `2*Count >= matched`. `DefaultColumns`' output must not change.
- [ ] **Step 4: Run** `go test ./internal/schema/` → PASS.
- [ ] **Step 5: Write failing samples tests** over the real backend the existing samples tests use (find them with `grep -n 'samplesRows\|intervalColumns\|Columns:' internal/query/*_test.go`):
  - `TestSamplesFillUnsetDerived`: `Columns: ["timestamp","x"]`, `Fill: nil` → columns exactly `timestamp, x` (old fixed behaviour); `Columns: nil, Fill: nil` → inferred columns, every one `Adaptive: true`.
  - `TestSamplesPinsThenFill`: `Columns: ["timestamp","name"]`, `Fill: true` → first two are the pins, not adaptive; following ones adaptive; total ≤ 8.
  - `TestSamplesAbsentPinDropped`: pins `["timestamp","http.status_code","http.response.status_code","duration_ms","name","severity"]` over records holding only `http.response.status_code` → `http.status_code` absent from columns; `timestamp`, `name`, `duration_ms` present (Review Focus 1). For a log fixture, pin `severity`,`message` and see them kept.
  - `TestSamplesHideSkipsFill`: `Hide: ["a"]` where `a` would otherwise be adaptive → `a` not shown; a pinned path in `Hide` is still shown.
  - `TestSamplesConstantSkipped`: field `svc` with the same value in every matched record is not adaptive; field `k` with two values is.
  - `TestSamplesPinsAtLimit`: 9 shown pins → 9 columns, none adaptive.
  - `TestSamplesNothingMatched`: filters match nothing → columns = schema's `s.Columns` (today's fallback).
  - `TestSamplesFieldCounts`: `res.FieldCounts["a"]` equals the number of matched records holding `a`.
  - `TestSamplesFillOffNoPins`: `Columns: nil, Fill: false` → behaves as fill on (never an empty table).
- [ ] **Step 6: Run them** → FAIL.
- [ ] **Step 7: Implement.**
  - `samples`: compute `fieldCounts()` for every samples query except Runs; set `res.FieldCounts`.
  - `samplesRows(page, counts, s, q, res)` builds the list: pins with `counts[p] > 0` (when `counts` is nil, i.e. Runs, pins as today); then if `q.FillOn()` (or no pin survived), candidates from `FillRanking` over `intervalColumns`-style fields (Count = counts[path], Count 0 dropped), skipping pinned and hidden paths and constant ones, until 8 columns. Adaptive columns get `Adaptive: true`. If nothing matched, keep the `s.Columns` fallback.
  - Constant check: a non-Basic candidate with `Count == matched` is constant when `min(e) = max(e)` over `m`, `e = json_extract_string(attributes, <JSON pointer of the path>)` (pointer `'/' + path` with `~`→`~0`, `/`→`~1`, as `runID` in `samples` reads a key). Check in batches of (needed + 4) unchecked candidates, one `SELECT` per batch with one `min(..)=max(..)` per candidate; at most 3 batches, then take the rest unchecked. Pass a `constant func([]string) (map[string]bool, error)` (or equivalent) into the column builder so `samplesRows` stays testable.
- [ ] **Step 8: Run** `go test ./internal/query/ ./internal/schema/` → PASS. Also `go test ./internal/web/ ./internal/store/` (parity / page-query tests) → PASS; if `parity_test.go` or `tosql.go` compare samples columns, keep them in step.
- [ ] **Step 9: Benchmark** `go test ./internal/duckstore/ -run XXX -bench 'SamplesNoColumns|SearchRaw' -benchtime 10x` on the plan base (`git stash` not needed: run it before Step 7 or on the base commit in a scratch worktree) and after. Expected: under 500 ms/op after. Put both numbers in the commit body and in `columnTallyRows`' comment.
- [ ] **Step 10: Commit** `feat(query): pinned, hidden and adaptive fill columns in samples` (explicit paths).

### Task 2: Built-in favorites carry columns

**Files:**
- Modify: `internal/favorites/builtins.go`, `internal/favorites/favorites.go` (`applyOverride`, the `Favorite` doc comment)
- Test: `internal/favorites/builtins_test.go`, `internal/favorites/favorites_test.go`

**Interfaces:**
- Consumes: `query.Query.Hide`, `query.Query.Fill` (Task 1).
- Produces: built-in ids `all_spans` and `all_logs`, listed first in `Builtins()`; every built-in in the spec's table has `Query.Fill` = pointer to true.

- [ ] **Step 1: Write failing tests.**
  - `TestBuiltinsDefaultsFirst`: `Builtins()[0].ID == "all_spans"` (otel, no filters, ShowEmpty), `[1].ID == "all_logs"` (log, no filters, ShowEmpty); pins exactly as the spec (`timestamp, name, duration_ms, service.name` / `timestamp, severity, message`).
  - `TestBuiltinColumns`: table-driven over the spec's "Built-in | Pinned columns" table, with these resolved choices: `span_stack_dumps` pins the same as `span_errors`; `log_errors` and `log_stack_dumps` pin `timestamp, severity, message`; `kind_*`, `rpc`, `messaging`, `gen_ai` pin nothing; all have `Fill` true.
  - `TestBuiltinPinsAreRealPaths`: normalize one fixture span through `record.NormalizeSpan` holding a service name, HTTP (old and new names), DB (old and new), `exception.type` and an error status with a message; collect its field paths; every otel built-in pin must be one of them, except that of each old/new pair only one needs to be. Use the paths this proves (e.g. if the service name is stored as `otel.resource.service.name`, pin that; find the status-message path the same way). Do the same for a log fixture.
  - `TestBuiltinShownPinsWithinLimit`: per built-in, pins minus the absent alternate of each pair ≤ 8.
  - `TestLegacyOverrideTakesBuiltinColumns` (favorites_test): a global override of `server_http` saved with `columns = []` and no `fill` → `List` returns the code's columns, hide and fill with the override's filters and name. An override with `fill = true` and no columns keeps its own (adaptive) — no substitution.
  - `TestFillRoundTripsTOML`: save a favorite with `Fill` false and with nil → reload gives false and nil; nil writes no `fill` key.
- [ ] **Step 2: Run** `go test ./internal/favorites/` → FAIL.
- [ ] **Step 3: Implement**: a `cols(...string)` option on `builtin(...)` (or a field set after construction) — builder's call; `applyOverride` copies `Columns`, `Hide`, `Fill` from the built-in when the override has `len(Columns)==0 && Fill == nil`.
- [ ] **Step 4: Run** `go test ./internal/favorites/ ./internal/web/` → PASS (web favorites tests may assert the built-in list; update expected lists for the two new built-ins).
- [ ] **Step 5: Commit** `feat(favorites): built-ins carry columns; All spans and All logs`.

### Task 3: Page column model as a pure module

**Files:**
- Create: `internal/web/static/columns.js`, `internal/web/jstest/columns.test.mjs`, `internal/web/js_test.go`

**Interfaces:**
- Produces (all exported from `columns.js`, no DOM, no globals):
  - `fillOn(q) -> boolean` — `q.fill` when boolean, else `!(q.columns && q.columns.length)`.
  - `stableAdaptive(prevAdaptive: string[], nextAdaptive: string[]) -> string[]` — paths of `next`, those also in `prev` first in `prev`'s order, then the new ones in `next`'s order.
  - `pinAt(pinned: string[], shownPinned: string[], path: string, toIndex: number) -> string[]` — `toIndex` is a display index. Remove `path` from both lists; if `toIndex < shownRest.length` insert before `shownRest[toIndex]` in `pinned`, else after the last of `shownRest` in `pinned` (or at the end if none). Adding from the picker is `pinAt(pinned, shownPinned, path, Infinity)`.
  - `removeColumn({columns, hide}, path) -> {columns, hide}` — unpins; adds to `hide` (front, no duplicates).
  - `unhide(hide, path) -> string[]` — used when pinning a hidden path.
  - `normalizeFav(favQuery, onShow: {view, range}) -> object` — exactly the normalization `openFavorite` does today (view defaults to the one on show; empty sort field → no sort; default range → `onShow.range`), plus `fill` resolved to `fillOn`, `hide` defaulting to `[]`.
  - `MODIFIED_KEYS` = filters, search, sort, view, groupBy, aggregates, bucket, plot, order, chart, top, limit, columns, hide, fill; `isModified(state, favQuery, defaults) -> boolean` compares those keys after both sides pass through the same normalization and `applyQuery`-style defaults (`defaults` carries `{DEFAULT_FROM, DEFAULT_TOP, view, range}` so the module needs no globals). Range, focus and app are not compared.
  - `stateKey(app, source) -> string` = `"loghorn.state." + (app || "default") + "." + source` (`*` stays `*`).
  - `DEFAULT_FAV = { otel: "all_spans", log: "all_logs" }`.

- [ ] **Step 1: Write failing tests** in `columns.test.mjs` (`import ... from "../static/columns.js"`), one `test()` per behaviour: `fillOn` (unset+[] → true, unset+pins → false, explicit wins); `stableAdaptive` ([a,b,c] then [c,d,a] → [a,c,d]); `pinAt` (move pinned within pins; drop pinned among adaptive → end of pins; adaptive moved to index 0 → front of pins; absent pins keep their relative place); `removeColumn` (pinned path unpinned and hidden; adaptive path hidden; no duplicate in hide); `isModified` false for a built-in as listed by Go (sort `{field:"",desc:true}`, range `{from:"all",to:"now"}`, no view, no fill, columns []) against the state `applyQuery` would produce from it, and true after one filter edit, a column move, or toggling fill; a range change alone is not modified (Review Focus 2, 4); `stateKey("*","otel") === "loghorn.state.*.otel"`.
- [ ] **Step 2: Add `js_test.go`**: `TestColumnsJS` runs `node --test internal/web/jstest/` (from the package dir: `node --test jstest/`), `t.Skip` when `exec.LookPath("node")` fails, and fails with node's output otherwise. `jstest/` sits outside `static/`, so it is not embedded.
- [ ] **Step 3: Run** `go test ./internal/web/ -run ColumnsJS` → FAIL.
- [ ] **Step 4: Implement `columns.js`.**
- [ ] **Step 5: Run** `go test ./internal/web/ -run ColumnsJS` and `node --check internal/web/static/columns.js` → PASS.
- [ ] **Step 6: Commit** `feat(web): pure column-model module with node tests`.

### Task 4: Page — editing columns with pins, hide and Adaptive

**Files:**
- Modify: `internal/web/static/app.js`, `internal/web/static/index.html`, `internal/web/static/app.css`

**Interfaces:**
- Consumes: `columns.js` (Task 3); `Column.Adaptive`, `Result.FieldCounts` (Task 1).
- Produces: `state.hide` (array), `state.fill` (boolean or absent) round-trip through `applyQuery` / `saveURL` / `savedQuery`; `hiddenThisQuery` is gone.

- [ ] **Step 1: State.** `applyQuery` reads `hide` (array, else `[]`) and `fill` (kept only when boolean, else deleted); `resetQueryParts` clears both; `saveURL` writes them as they are.
- [ ] **Step 2: Header order.** Keep the previous Samples result's adaptive paths; when drawing a new result, reorder its adaptive columns (and their cells) with `stableAdaptive`, pins untouched. Style adaptive headers with a class (`th.adaptive`, builder's look) so they read as automatic.
- [ ] **Step 3: Edits.** Add (picker / submenu "Add") → `pinAt(..., Infinity)` + `unhide`; header arrows / start / end / drag → `pinAt` at the display index; hide → `removeColumn`; A→Z pins the shown columns sorted; "show all" pins shown + every other field; "restore defaults" sets `columns: [], hide: [], fill: true`. Remove `hiddenThisQuery` and its resets in `openFavorite` / `switchMode` / `setApp`; the submenu's "· hidden" mark reads `state.hide`.
- [ ] **Step 4: Adaptive toggle.** A checkbox "Adaptive" in the Columns section, as an `.sb-field` row with `data-views="samples heatmap"` (as `#sb-columns`). On → `fill: true`. Off → `fill: false` and pin the adaptive columns on show after the pins, so what the user sees stays.
- [ ] **Step 5: Verify syntax** `node --check internal/web/static/app.js` and `go test ./internal/web/` → PASS.
- [ ] **Step 6: Browser check** (demo `HOME=$(mktemp -d) go run ./internal/web/demo -spans <file>` on 8797 with spans of two services and varied attributes; Playwright): adaptive headers styled; remove an adaptive column → it stays gone after changing the range and after reload; drag an adaptive column to the front → it is pinned (URL `columns` has it); Adaptive off keeps the same columns, on again adds adaptive ones; change range → adaptive columns keep their relative order. Screenshot the header.
- [ ] **Step 7: Commit** `feat(web): pin, hide and Adaptive column editing`.

### Task 5: Page — the Columns picker

**Files:**
- Modify: `internal/web/static/app.js`, `internal/web/static/app.css`, `internal/web/static/index.html` (if the picker's markup lives there)

**Interfaces:**
- Consumes: `lastResult.fieldCounts`, `lastResult.matched`, `lastResult.columns[].adaptive`, `state.hide`.

- [ ] **Step 1: Implement** (spec § The Columns picker): the field list (sidebar names and the "Add" submenu) sorted by path, A to Z; each entry marks pinned / adaptive / hidden; each shows its share of matched records as a whole-number percent (`<1%` for a non-zero share under 1%, nothing when there's no samples result); the sidebar list takes less room than today (builder's layout within `.sb-field` rules).
- [ ] **Step 2: Verify** `node --check internal/web/static/app.js`; `go test ./internal/web/` → PASS.
- [ ] **Step 3: Browser check** on the Task 4 demo: list alphabetical, marks correct after pin / hide / Adaptive off, percentages match a field present in half the records (≈50%). Screenshot the sidebar before and after for the height comparison.
- [ ] **Step 4: Commit** `feat(web): Columns picker sorted, marked and counted`.

### Task 6: Page — open favorite, modified, Save / Revert / Reset, history

**Files:**
- Modify: `internal/web/static/app.js`, `internal/web/static/index.html`, `internal/web/static/app.css`; maybe `internal/web/static/nav.js` (only if the root crumb's label must carry the buttons)

**Interfaces:**
- Consumes: `normalizeFav`, `isModified`, `DEFAULT_FAV` (Task 3); built-ins `all_spans` / `all_logs` (Task 2).
- Produces: `openFavorite(f, {push = true})` — pushes a history entry unless `push` is false; `openDefault(source) -> Promise` — waits for the favorites list (through the sequenced loader) and opens `DEFAULT_FAV[source]` with `push: false`; if the list has no such built-in, falls back to today's empty query with `fill` on.

- [ ] **Step 1: openFavorite** builds the state through `normalizeFav` (one normalization shared with `isModified`), copies `columns`, `hide`, `fill`, and pushes a history entry (`history.pushState(null, "", <url>)` after `saveURL` computes it, as `pickRunRow` does, after closing an open trace/aggregate view through `nav`).
- [ ] **Step 2: Back/Forward.** `followURL` today returns when the URL's source equals the page's; change it to also apply the URL's `q` and `fav` when they differ from the page's current `q`/`fav` and the entry carries no crumbs (trace and aggregate entries keep following the URL themselves, so Back from a trace still closes the trace first).
- [ ] **Step 3: Header.** Where `rootLabel` names the view, show `Name · modified` when `isModified`; next to it `Save` (only when modified and `favWritable(cur)` and `noSaveWhy()` allows it; under All an app favorite stays refused with today's message) and `Revert` (reopen `openFav` with `push: false`). `Reset` (small, results header) opens `openDefault(state.source)` with a push, shown whenever the state isn't the mode's default built-in unmodified. Runs mode shows none of these.
- [ ] **Step 4: Header Save** writes `PUT favPath(cur)` with the favorite's name, description and scope, and `savedQuery()` whose `range` is replaced by `cur.query.range` (spec § What Save writes); then reloads lists; the marker clears.
- [ ] **Step 5: Save dialog.** Remove `fd-columns` (markup and code); the dialog saves `state.columns`, `state.hide` and `state.fill` (the pins, not the displayed columns).
- [ ] **Step 6: Dropping the label.** After any filter or search edit, if the state has no filters and no search and `openFav`'s query has some, set `openFav = null` (columns stay).
- [ ] **Step 7: Verify** `node --check` on changed JS; `go test ./internal/web/` → PASS.
- [ ] **Step 8: Browser check** (demo): click Server · HTTP → its pins show, header reads `… · Server · HTTP` with no "modified"; move a column → "modified", Save and Revert appear; Revert → back to the favorite; edit again, Save → reload page → still saved, not modified; change only the range → not modified; Back after opening Client · DB returns to Server · HTTP's state; open a trace, then Back closes the trace only; remove all filters on Server · HTTP → label gone, columns kept; Reset → All spans. Screenshots of the modified header and the reset state.
- [ ] **Step 9: Commit** `feat(web): favorites as working copies — modified, Save, Revert, Reset`.

### Task 7: Page — remembered state per app and mode

**Files:**
- Modify: `internal/web/static/app.js`; `CLAUDE.md` (Web view: one bullet on `loghorn.state.<app>.<source>`, the default built-ins, and that `columns.js` is tested by `node --test` via `TestColumnsJS`)

**Interfaces:**
- Consumes: `stateKey`, `DEFAULT_FAV` (Task 3); `openFavorite(f, {push})`, `openDefault(source)` (Task 6).
- Produces: `rememberState()` (writes `{q: savedQuery(), fav: <favParam value>}` under `stateKey(state.app, state.source)`; called from `saveURL`, never for Runs) and `restoreState(app, source) -> boolean` (applies a remembered entry; false when there is none or it is unreadable).

- [ ] **Step 1: Implement** per spec § Remembered across restarts: `init` with a `q` in the URL → URL wins; without → `restoreState(state.app, source)` else `openDefault(source)`. `setMode` (Spans ↔ Logs, and leaving Runs by a mode button rather than Back) saves the current state, then restores the new mode's or opens its default; entering Runs is unchanged. `setApp` saves under the old app's key and restores the new app's (or default). Opening an app favorite under All saves All's state first. A `fav` that names no listed favorite → `openFav = null`, the query still applies. Unreadable JSON → ignored (no error banner), default opens. All restores go through `switchMode` / `loadSchema` / `runQuery` so superseded loads drop.
- [ ] **Step 2: Verify** `node --check internal/web/static/app.js`; `go test ./internal/web/` → PASS.
- [ ] **Step 3: Browser check** (demo, fresh `HOME`, cleared localStorage): first load with no `q` opens All spans with its columns; open Server · HTTP and move a column, switch to Logs → All logs, switch back → Server · HTTP modified state returns; reload without `q` → same; switch app and back → each app's own state; put `{` under the key → reload opens All spans with no banner; click Spans/Logs five times quickly → final table matches the final mode. Screenshot first load.
- [ ] **Step 4: Commit** `feat(web): remember the page state per app and mode` (explicit paths, CLAUDE.md included).
