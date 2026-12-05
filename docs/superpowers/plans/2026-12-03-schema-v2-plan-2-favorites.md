# Schema v2, plan 2: favorites replace streams and pins; Service → App — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use orchestrating-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Favorites replace the sidebar's stream list and the stream pins: saved filters that are per app or global, with built-ins, counts for the range, pinning, a Save dialog with scope, saved columns and a relative or absolute range. Stored favorites and pins are converted once. The table's columns come from each query's result. The half-done Service → App rename is finished.

**Architecture:** `internal/query` gains filter alternatives (`Filter.Or`) and batched counts (`query.Counts`: one scan, one `count(*) FILTER (WHERE …)` per favorite). `internal/favorites` becomes a `Book` over the global file `<base>/queries.toml` and each app's `<base>/services/<app>/queries.toml`, with built-ins in code that a global favorite of the same id overrides. It converts a v1 app folder (favorites with `stream`, `pins.toml`) the first time it reads it. The web API serves the list with counts, and the page draws it where the stream list was.

**Tech Stack:** Go (cgo, DuckDB), vanilla JS modules in `internal/web/static/`, TOML (BurntSushi).

**Spec:** `docs/superpowers/specs/2026-12-03-schema-v2-favorites-design.md`: §4, §6, and from §2 "Columns come from each result" and the removal of `/api/streams`, `/api/kinds` and the pins API. Plan 1 (`docs/superpowers/plans/2026-12-03-schema-v2-plan-1-storage.md`) is done. Plan 3 (§5: `loghorn.favorites`, the favorite views, `loghorn.fields`, `loghorn.attr`) comes next.

## Global Constraints

- Commit straight to main; at least one commit per task; every commit builds and passes `go test ./...` and `go vet ./...`. Delete the tests of removed behaviour along with it.
- loghorn is public: no private app names in code, tests, docs or commits (use `shop-api`, `mail-worker`, …).
- Tests never reach a real serve, the real data folder or `~/.config/loghorn`: `LOGHORN_SOCKET`, `LOGHORN_DATA_DIR` and `HOME` (or `XDG_CONFIG_HOME`) point at temp dirs. Socket paths go under `os.MkdirTemp("/tmp", …)`, and binary tests append `noAgent`. For a hand check in zsh, **export** the variables: `env $VARS` doesn't split the string and reaches the real serve.
- Handler tests use `httptest.NewServer` (a bare `NewRequest` gets 403), and number values in test records are `json.Number`.
- Rename Service → App **by hand**, never with a search and replace on `.Service` or `service`. OTel's `service.name` (the column, the field, `otlp.AttrService`, `shipper`'s and `otlp.RunLine`'s `Service`, which hold a run's OTel service name) keeps its name.
- Pins, favorites and field settings belong to the selected app. Under All (`*`) the list shows every app's favorites, but per-app writes are refused (`"Choose an app to save"`). Global favorites can be written under any app, All included.
- Every async loader in `app.js` takes a sequence number and drops a superseded answer (`CLAUDE.md`).
- A button inside a control that redraws on blur must `preventDefault` on `mousedown` (`CLAUDE.md`).
- `"span.kind"` values are stored lower case and shown upper case. In `query -sql` the `spans` view still calls it `kind`, from inferred fields (plan 3 fixes that), so nothing in this plan's SQL may depend on a `"span.kind"` model column. The page's filters go through `Relation`, which reads the promoted column, so they are fine.
- A span's name is the `name` field in `attributes` (the `message` column holds it, but the page's filters read `attributes`). Filters on span names use `name`.
- Saved TOML: an optional int needs `omitempty,omitzero` (`CLAUDE.md`).

## Calls made in this plan (Jim may correct)

- **Ids:** `favorites.Slug(name)`: lower case; each run of characters outside `[a-z0-9]` becomes `_`; leading and trailing `_` trimmed; cut to 48 bytes; `fav` when empty; prefixed `f_` when it starts with a digit. Clash with another id in the same file or with a built-in id (unless overriding that built-in): append `_2`, `_3`, …. An id never changes after creation; renaming keeps it.
- **Names** are unique per file, ignoring case (`ErrExists`, 409). Built-in names may repeat across sources (Logs "Errors" and Spans "Errors").
- **One source per favorite.** Errors and Stack dumps exist once for logs and once for spans: ids `log_errors`, `span_errors`, `log_stack_dumps`, `span_stack_dumps`. The list shows the favorites of the current mode only. This keeps plan 3's `favorites."<id>"` views to one table each.
- **OR within a filter:** `query.Filter` gains `Or []Filter` (one level: an alternative has no `Or`). A filter matches when it or any alternative matches; filters still combine with AND. "Attribute is present" is the existing `not-empty` operator.
- **Converting a log stream** can't tell which field named it, so the filter is one filter with alternatives: `labels.schema = v` or `logging.googleapis.com/labels.schema = v` or `event.name = v` or `otel.scope.name = v`. The special values follow the spec's table.
- **Conversion** runs inside `favorites.Book` the first time any request reads or writes an app folder whose `queries.toml` lacks `format = 2`. It renames `pins.toml` to `pins.toml.v1` (kept, not deleted) and logs one line per item converted on serve's log.
- **Pins:** `pin` is a position (1, 2, …; 0 = not pinned). Pinning takes `max(pin)+1` over the files listed for that app (the app's and the global file). There is no drag to reorder: pinned favorites stay in the order they were pinned.
- **List order:** pinned (by `pin`), then built-ins in code order, then the rest by name (case-insensitive); under All, app favorites are labelled `name · app` and sort by name, then app. Hidden built-ins come last, flagged.
- **The Favorites rail tab goes away.** The list sits in the Query pane where the stream list was, under the label "Favorites". The heart button opens the Save dialog.
- **Built-ins always listed:** the five kinds, Server · HTTP, Client · DB, Errors and Stack dumps. Client · HTTP, RPC, Messaging and Gen AI are listed only when their count is above 0.
- **Search** keeps searching `_raw` unless task 5's measurement misses 500 ms (see there).

## Review Focus

1. **Converting a v1 app folder twice, or partly.** Two requests reach an unconverted folder at once, or the process dies between writing `queries.toml` and renaming `pins.toml`. The folder is converted exactly once, and no favorite or pin is lost or doubled. An unreadable `queries.toml` or `pins.toml` is left untouched and the request errors. Tests: task 4 `TestConvertConcurrent`, `TestConvertResumesAfterCrash`, `TestConvertLeavesBadFileAlone`.
2. **A favorite whose filter no longer fits the schema** (`=` with `abc` on a field now inferred `int`, a regex that no longer compiles, a field that never appears). The list still loads with every other count; that favorite shows no count, with the reason in its tooltip. Tests: task 2 `TestCountsBadSpec`, task 5 `TestFavoritesListBadFavorite`.
3. **Old links and old clients.** A `?q=` with `stream` and `service`, an `/api/…?service=`, a query body with `"service"`, and incoming-run `meta.json` files written by older binaries. The right app opens, `stream` is ignored, and the address bar is rewritten to `app`. Tests: task 1 `TestQueryAcceptsServiceAlias`, `TestAppParamAlias`, `TestMetaReadsOldFile`; the page check in task 7.
4. **Editing a built-in, then a newer loghorn changing it.** The override wins until Reset. Reset brings back the current built-in's filters, name and description, and keeps its pin and hidden flag (spec: "Reset keeps the pin"). Tests: task 3 `TestBuiltinOverrideAndReset`, `TestHideBuiltin`.
5. **Quick repeated pin, hide or save clicks** from the page. Each is a single-favorite request that the server applies under `writeMu`, never a list the page read earlier and wrote back, so both of two quick toggles land. Test: task 5 `TestMarkConcurrent`.

---

### Task 1: Finish Service → App

**Files:**
- Modify: `internal/query/query.go` (`Service` → `App`), `internal/query/sqlrun.go`, `internal/query/tosql.go`, `internal/trace/trace.go`, `internal/trace/aggregate.go`, `internal/incoming/incoming.go`, `internal/serve/adopt.go`, `internal/serve/router.go`, `internal/recorder/recorder.go`, `cmd_run.go` (where it fills `incoming.Meta`), `internal/web/server.go`, `internal/web/static/{app.js,agg.js,trace.js,nav.js,index.html}`, `CLAUDE.md` (the notes that say "service" for the app key: "The web handler maps an empty query service…", "Pins, favorites and field settings belong to the selected service")
- Test: `internal/query/query_test.go`, `internal/trace/*_test.go`, `internal/incoming/*_test.go`, `internal/web/server_test.go`

**Interfaces:**
- Produces:
  - `query.Query.App string` with `json:"app,omitempty" toml:"-"`. `func (q *Query) UnmarshalJSON(b []byte) error` also accepts `"service"` when `"app"` is absent (one release; comment says so). Remove the comment on the old field that warned about the half-rename. Put the "OTel service.name keeps its name" warning on `App` instead, shortened.
  - `trace.Node.App string` `json:"app,omitempty"`; `trace.Trace.Services` → `Apps` (`json:"apps"`); `trace.AggOptions.App`; `trace.Operation.App` (`json:"app"`); the per-group `services` set → `apps` (`json:"apps"` where it is serialised). Rename `trace.service(r)` to `trace.appOf(r)`.
  - `incoming.Meta.App string` with the JSON tag **kept** as `json:"service"`: folders written by older binaries must still be adopted. A comment says why the tag differs.
  - `recorder.Options.App` (was `Service`).
  - Web: `appParam(r)` reads `?app=`, else `?service=`; `allApps = "*"`; `saveApp`/`readApp`; the error text `"Choose an app to save"` (also in `app.js`'s `NEED_APP`). `/api/aggregate?app=` (alias `service`). `/api/kinds` answers `{"kinds": [], "apps": [{key,count}]}`; task 5 replaces it.
  - Page: `state.app` (was `state.service`); the `?q=` JSON uses `app`. `applyQuery` takes `q.service` when `q.app` is absent, so the next `saveURL` rewrites the address bar. The localStorage key becomes `loghorn.app` (read `loghorn.service` once as a fallback). The label reads "App" and the select's id is `app`. The aggregate crumb's URL parameter `aggsvc` → `aggapp` (read `aggsvc` too). In trace.js `n.service` → `n.app` and `data.services` → `data.apps`, and text that means the app key says "app" (`"… · 2 apps"`, the aggregate scope chip "app"). Text that means OTel `service.name` stays "service".

- [ ] **Step 1: Write failing tests**
  - `TestQueryAcceptsServiceAlias` (query): `{"app":"a"}` → `App == "a"`; `{"service":"b"}` → `"b"`; `{"app":"a","service":"b"}` → `"a"`; `json.Marshal` writes `app` and never `service`.
  - `TestAppParamAlias` (web): `/api/schema?app=shop-api` and `?service=shop-api` give the same effective schema; `/api/aggregate?app=` filters roots by app; a `POST /api/query` body with `"service":"shop-api"` counts only that app's records.
  - `TestMetaReadsOldFile` (incoming): a `meta.json` with `"service":"shop-api"` → `Meta.App == "shop-api"`, and writing writes `"service"`.
  - Update the trace tests' expectations to `app`/`apps`.

- [ ] **Step 2: Run** `go test ./internal/query/ ./internal/trace/ ./internal/incoming/ ./internal/web/` and expect FAIL.

- [ ] **Step 3: Implement** the renames above by hand. Keep `trace.js` colouring per app as it is now (it already colours by the value now called `app`).

- [ ] **Step 4: Run** `go test ./... && go vet ./...` and expect PASS. Then `grep -rn '\.Service\b' --include=*.go . | grep -v _test` lists only `shipper`/`otlp.RunLine` (OTel service names). Browser check (demo with `HOME` set to a temp dir, `go run ./internal/web/demo -spans testdata/web/services.jsonl testdata/web/app.jsonl`): the label says App, picking an app writes `"app"` to the URL, and opening a URL that has `"service":"…"` in `q` selects that app and rewrites the URL to `app`.

- [ ] **Step 5: Commit** `refactor: Service → App in queries, traces, run metadata, API and page`

---

### Task 2: Filter alternatives and batched counts

**Review: full** (query compilation shared by every view, export SQL and plan 3).

**Files:**
- Modify: `internal/query/query.go` (`Filter.Or`, `Validate`; delete `Query.Stream`), `internal/query/run.go` (`compile`), `internal/query/sqlrun.go` (`where`, `filter`), `internal/query/tosql.go` (`filterCond`)
- Create: `internal/query/counts.go`
- Test: `internal/query/query_test.go`, `internal/query/run_test.go`, `internal/query/parity_test.go`, `internal/query/tosql_test.go`, `internal/query/counts_test.go`

**Interfaces:**
- Consumes: task 1's `Query.App`.
- Produces:
  - `query.Filter.Or []Filter` with `json:"or,omitempty" toml:"or,omitempty"`. `Validate` checks every alternative as it checks a filter, and rejects an alternative that has its own `Or` (`"filter on %q: an alternative can't have alternatives"`).
  - `Query.Stream` is deleted. An old URL or saved file that has `stream` still decodes, because JSON ignores unknown keys. TOML does too, but task 4 reads `stream` through its own v1 struct.
  - `type CountSpec struct { App string; Filters []Filter; Search string }`: `App` "" or `"*"` means every app the relation holds.
  - `func Counts(ctx context.Context, b Backend, s schema.Schema, source string, specs []CountSpec, from, to time.Time) ([]CountResult, error)` with `type CountResult struct { N int; Err string }`. It runs one statement: a relation over `source` and every app, with the union of every valid spec's fields, the range in the WHERE, and one `count(*) FILTER (WHERE …)` per valid spec (its app, search and filters). A spec that fails `Query{Source: source, Filters: …, Search: …}.Validate(s)` is left out of the SQL and gets `Err` set to the validation message and `N == 0`. The error return is for engine failures only.
  - In SQL, an `Or` group is `(<filter> OR <alt1> OR …)`, in `RunSQL` (parameters) and in `ToSQL` (literals) alike.

- [ ] **Step 1: Write failing tests**
  - `TestValidateOr`: an alternative with a bad operator or value fails with the alternative's field in the message; a nested `Or` fails.
  - `TestRunSQLOr` (run_test, through the existing DuckDB-backed helper): records `{a:1}`, `{b:1}`, `{c:1}`. The filter `a not-empty` with `Or: [b not-empty]` matches the first two. With a second filter `c empty` ANDed, it still matches two.
  - Parity: add an `Or` case to `parity_test.go`, so `RunSQL` and `ToSQL` select the same `_id`s.
  - `TestToSQLOr`: the SQL text has `(… OR …)` around the group, and the run still passes against `duckdb` (`tosql_duckdb_test` pattern, `AI_AGENT` unset).
  - `TestRegexAnyLine`: the regex `(?m)^panic: ` matches `message` `"starting worker\npanic: boom"` in `RunSQL` and in `ToSQL`.
  - `TestCounts`: three specs over one source (`severity in [ERROR]`, `app = shop-api` with no filter, and an `Or` group) against a two-app fixture → exact counts. One statement is issued: count the backend's `QueryContext` calls through a wrapper.
  - `TestCountsBadSpec`: a spec with `=` `abc` on an `int` field → its `Err` is set and its `N` is 0. The other specs still count.
  - `TestCountsEmpty`: no specs → `[]CountResult{}` and no query.

- [ ] **Step 2: Run** `go test ./internal/query/ -run 'Or|AnyLine|Counts'` and expect FAIL.

- [ ] **Step 3: Implement.** `compiled` gains `or []compiled`. `sqlRun.filter` wraps the group. `Counts` builds its own `sqlRun`, keeping the arguments in the order their SQL text appears: relation, select list, then WHERE.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` and expect PASS.

- [ ] **Step 5: Commit** `feat(query): filter alternatives (or) and batched favorite counts`

---

### Task 3: Favorites v2: the book, built-ins, ids, overrides

**Review: full** (writes the user's config files). **Model: opus.**

**Files:**
- Rewrite: `internal/favorites/favorites.go`
- Create: `internal/favorites/builtins.go`, `internal/favorites/slug.go`
- Test: `internal/favorites/favorites_test.go` (replace), `internal/favorites/builtins_test.go`

**Interfaces:**
- Consumes: task 2's `Filter.Or`; `svcconf.Dir`, `svcconf.EscapeKey`/`UnescapeKey`, `svcconf.WriteAtomic`.
- Produces:
  - `type Favorite struct { ID string `toml:"id" json:"id"`; Name string `toml:"name" json:"name"`; Description string `toml:"description,omitempty" json:"description,omitempty"`; Pin int `toml:"pin,omitempty,omitzero" json:"pin,omitempty"`; Hidden bool `toml:"hidden,omitempty" json:"hidden,omitempty"`; Query query.Query `toml:"query" json:"query"` }`. `Query.Columns` is non-empty only when the user saved columns.
  - `type Scope string`; `const ScopeApp Scope = "app"`, `ScopeGlobal Scope = "global"`.
  - `type Listed struct { Favorite; Scope Scope `json:"scope"`; App string `json:"app,omitempty"`; Builtin bool `json:"builtin,omitempty"`; Overridden bool `json:"overridden,omitempty"`; ShowEmpty bool `json:"showEmpty,omitempty"` }`.
  - `const FormatVersion = 2`. The file is `format = 2` then `[[favorite]]` tables. The global file is `<base>/queries.toml` and an app's is `svcconf.Dir(base, app)/queries.toml`.
  - `type Book struct { Base string; Logf func(format string, args ...any) /* nil: silent */; mu sync.Mutex }`. Every method takes `mu`, so callers no longer serialise.
  - `func (b *Book) List(app string) ([]Listed, error)`: for one app, the built-ins (with overrides applied), the global favorites and that app's favorites. For `app == "*"`: the built-ins, the global favorites and every app folder's favorites (from `<base>/services/*`, unescaped), with `App` set. Sorted per "List order" above.
  - `func (b *Book) Create(app string, scope Scope, f Favorite) (Listed, error)`: assigns `ID = unique(Slug(f.Name))`. `ErrNeedApp` when `scope == ScopeApp && app == "*"`.
  - `func (b *Book) Update(app string, scope Scope, id string, to Scope, f Favorite) (Listed, error)`: replaces name, description and query. `Pin`, `Hidden` and `ID` are kept from the stored one. When `to != scope` it moves the favorite to the other file, keeping its id unless that clashes there. A built-in id with `scope == ScopeGlobal` and no override creates the override, which keeps the built-in's pin and hidden state.
  - `func (b *Book) Delete(app string, scope Scope, id string) error`: deleting an override is Reset. A built-in with no override → `ErrBuiltin`.
  - `func (b *Book) Mark(app string, scope Scope, id string, pinned, hidden *bool) (Listed, error)`: pinning sets `Pin = max+1` (see Calls made), unpinning sets 0, and hidden is for built-ins only (`ErrBuiltin` otherwise: user favorites are deleted, not hidden). On a built-in with no override it writes the override.
  - Errors: `ErrNotFound`, `ErrExists`, `ErrBadName` (empty or over `MaxNameLen` = 100 runes), `ErrBuiltin`, `ErrNeedApp`.
  - `func Slug(name string) string` (rules in Calls made).
  - `type Builtin struct { Favorite; ShowEmpty bool }` and `func Builtins() []Builtin`, in this order with these exact filters (`source` otel unless stated; `ne` = `not-empty`, `e` = `empty`; `A | B` = a filter with alternative):
    - `kind_server` "SERVER", `kind_client` "CLIENT", `kind_internal` "INTERNAL", `kind_producer` "PRODUCER", `kind_consumer` "CONSUMER": `span.kind = <lower>`. ShowEmpty.
    - `server_http` "Server · HTTP": `span.kind = server`; `http.request.method ne | http.method ne`; `gen_ai.operation.name e`; `gen_ai.system e`; `gen_ai.provider.name e`. ShowEmpty.
    - `client_db` "Client · DB": `span.kind = client`; `db.system.name ne | db.system ne`. ShowEmpty.
    - `client_http` "Client · HTTP": `span.kind = client`; the same method group and gen_ai exclusions as Server · HTTP.
    - `rpc` "RPC": `rpc.system.name ne | rpc.system ne`. `messaging` "Messaging": `messaging.system.name ne | messaging.system ne`. `gen_ai` "Gen AI": `gen_ai.operation.name ne | gen_ai.system ne | gen_ai.provider.name ne`. (Today's waterfall colours any `gen_ai.*` key; a filter can't say "any key with a prefix", so these three stand in. Say so in a comment.)
    - `span_errors` "Errors": `severity in [ERROR, CRITICAL, ALERT, EMERGENCY]`. ShowEmpty.
    - `span_stack_dumps` "Stack dumps": `events contains exception.stacktrace`. ShowEmpty.
    - source `log`: `log_errors` "Errors" (as span_errors); `log_stack_dumps` "Stack dumps": `exception.stacktrace ne | stack ne | stacktrace ne | stack_trace ne | err.stack ne | error.stack ne | message regex StackHeader`. ShowEmpty.
    - `const StackHeader = "(?m)^(panic: |goroutine \\d+ \\[|Traceback \\(most recent call last\\)|Exception in thread |\\tat |    at )"`. Its comment says: matched on any line, because a joined trace starts with the log line before the exception (the multi-line joining design); until joining lands, a plain-text trace matches on its header line only.
    - Every built-in has range `{from: "this-run", to: "now"}` and no columns.

- [ ] **Step 1: Write failing tests** (all on `t.TempDir()` bases)
  - `TestSlug`: `"Server · HTTP"` → `server_http`; `"  Slow /checkout!! "` → `slow_checkout`; `"日本"` → `fav`; `"5xx"` → `f_5xx`; 60 `a`s → 48 `a`s.
  - `TestCreateIDsUnique`: two favorites named `"Slow"` and `"slow!"` in one file → the second is `ErrExists` (names ignore case). `"slow!"` and `"slow?"` → ids `slow`, `slow_2`. A favorite named `"Errors"` in the global file gets an id other than `log_errors`/`span_errors`.
  - `TestRenameKeepsID`: Update changes the name; the id stays.
  - `TestScopes`: Create app and global; `List("shop-api")` has both plus every built-in; `List("mail-worker")` has the global one but not shop-api's; `List("*")` has shop-api's with `App == "shop-api"`. `Create(..., "*", ScopeApp, …)` → `ErrNeedApp`.
  - `TestMoveScope`: Update app→global moves the favorite between files, with the same id.
  - `TestBuiltinOverrideAndReset`: Update `server_http` (global) with an extra filter → listed once, `Overridden`, with the new filter. Delete (Reset) → the code's filters, name and description are back and `Overridden` is false. Pinned (or hidden) before the edit → still pinned (hidden) after Update and after Reset. Deleting a built-in with no edits → `ErrBuiltin`.
  - `TestHideBuiltin`: Mark hidden → listed with `Hidden`, sorted last; Mark not hidden → back in place; Mark hidden on a user favorite → `ErrBuiltin`.
  - `TestPinOrder`: pin A, then the global G, then B (app shop-api) → list order A, G, B ahead of the built-ins. Unpin G → A, B. Under `mail-worker`, G pinned shows (global).
  - `TestBuiltinsValidate` (builtins_test): every built-in's query validates against an empty schema of its source. Ids are unique and SQL-safe (`^[a-z][a-z0-9_]*$`). `StackHeader` compiles, and matches `"starting worker\npanic: boom"`, `"ERROR:root:failed\nTraceback (most recent call last):"`, `"x\n\tat com.Foo.bar(Foo.java:1)"` and `"Error: x\n    at f (a.js:1:1)"`, but not `"panic button pressed"` mid-line or `"what a panic"`.
  - `TestWriteFormat`: the written file starts with `format = 2`, and a favorite without columns writes no `columns` key.

- [ ] **Step 2: Run** `go test ./internal/favorites/` and expect FAIL.

- [ ] **Step 3: Implement.** Reset keeps the pin (spec) and the hidden flag: it discards the override's name, description and query, and when the built-in was pinned or hidden, writes back a minimal override `{id, pin, hidden}` with an empty `Name`. `List` treats an override with an empty `Name` as pin/hidden only: it shows the code's built-in with that pin and hidden flag, and `Overridden` false. `Mark` on a built-in with no override writes such a minimal override.

- [ ] **Step 4: Run** `go test ./internal/favorites/ && go vet ./internal/favorites/` and expect PASS. Run `go build ./...`. The web package still calls the old `Load`/`Put`/`Delete`: keep them compiling as thin wrappers over a package-level `Book` until task 5, or switch `server.go` to the `Book` minimally in this task. Either way, `go test ./...` passes.

- [ ] **Step 5: Commit** `feat(favorites): global and per-app favorites, built-ins, stable ids, overrides`

---

### Task 4: Convert v1 favorites and pins, once

**Review: full** (rewrites and renames user files; concurrency).

**Files:**
- Create: `internal/favorites/convert.go`
- Modify: `internal/favorites/favorites.go` (every read or write of an app folder goes through `ensure`)
- Delete: `internal/svcconf/pins.go` and its tests (after conversion reads `pins.toml` itself)
- Test: `internal/favorites/convert_test.go`

**Interfaces:**
- Consumes: task 3's `Book`, `Builtins`, `Slug`; task 2's `Filter.Or`.
- Produces:
  - `func (b *Book) ensure(dir, app string) error` (internal, under `mu`). Returns nil at once when `queries.toml` has `format = 2`, or when neither `queries.toml` nor `pins.toml` exists. Otherwise it converts: it reads the v1 `queries.toml` through `type v1File struct { Favorites []struct { Name string; Query struct { Stream string `toml:"stream"`; query.Query } } }` (decode `stream` with any approach that works with BurntSushi; the test pins the result), and `pins.toml` (`[[pin]] source, kind`). It writes the v2 file (ids by `Slug`), then renames `pins.toml` to `pins.toml.v1`.
  - `func streamFilters(source, stream string) (filters []query.Filter, builtinID string)`: the conversion table.
    - `*`, `""`, `text`, `log` (plan 1's temporary values): no filter.
    - log `otel`: `loghorn.source = otlp`, `event.name e`, `otel.scope.name e`.
    - log `http-request`: `httpRequest.requestMethod ne`.
    - log, any other v: one filter `labels.schema = v` with alternatives `logging.googleapis.com/labels.schema = v`, `event.name = v`, `otel.scope.name = v`.
    - otel `db`, `http.server`, `http.client`, `rpc`, `messaging`, `gen_ai` → builtinID `client_db`, `server_http`, `client_http`, `rpc`, `messaging`, `gen_ai` (and their filters); `span` (retired) → no filter.
    - otel, any other v: `name = v`.
  - Rules: a v1 favorite becomes a per-app favorite with `streamFilters` prepended to its own filters (a built-in's filters when it maps to one), its columns kept and range kept. A pin that maps to a built-in pins that built-in (a global override, through `Mark`). Otherwise the pin becomes a pinned per-app favorite named after the stream (`"<stream>"`, or `"<stream> (spans)"` when a log pin of the same name exists) with the stream's filters. Pins keep their order. A pin with no filter (`*`) is dropped, and the drop is logged.
  - Log lines through `Logf`, one per item, e.g. `loghorn: favorites of shop-api: favorite "slow checkout" (stream checkout) → filter labels.schema = checkout`; `loghorn: favorites of shop-api: pin db (spans) → built-in "Client · DB", pinned`; then `loghorn: favorites of shop-api: converted; the old pins are in pins.toml.v1`.
  - Crash safety: write `queries.toml` first (atomic). If the process dies before the rename, the next `ensure` sees `format = 2` and a leftover `pins.toml`. In that case it renames `pins.toml` to `pins.toml.v1` without converting it again.

- [ ] **Step 1: Write failing tests**
  - `TestConvertFavorites`: a v1 `queries.toml` with favorites on log stream `checkout` (with columns), log `otel`, log `http-request`, otel `db`, otel `GET /cart`, and `*` → v2 file. The filters match the table (an `Or` group for `checkout`; `client_db`'s filters prepended for `db`; `name = GET /cart`), the columns are kept, and the file has `format = 2`.
  - `TestConvertPins`: `pins.toml` with log `checkout`, otel `http.server`, otel `*` → a pinned app favorite `checkout`, and `server_http` pinned through a global override, with the `*` pin dropped. `pins.toml.v1` exists and `pins.toml` doesn't. The log lines mention each item.
  - `TestConvertOnce`: a second `List` doesn't rewrite the file (mtime unchanged) and logs nothing.
  - `TestConvertConcurrent`: 8 goroutines `List` the same unconverted app → one conversion, each favorite once.
  - `TestConvertResumesAfterCrash`: a v2 `queries.toml` plus a leftover `pins.toml` → `pins.toml.v1` appears and nothing is converted twice.
  - `TestConvertLeavesBadFileAlone`: an unparseable v1 `queries.toml` → `List` errors naming the file, and the file and `pins.toml` are unchanged.

- [ ] **Step 2: Run** `go test ./internal/favorites/ -run Convert` and expect FAIL.

- [ ] **Step 3: Implement** the conversion. Delete `svcconf.Pin`, `LoadPins`, `SavePins`, `ErrBadPin` and their tests. Their only users are the pins handlers, which task 5 deletes; until then, remove those handlers and their tests in this task. The page's pin button fails quietly until task 7, which is acceptable inside this plan.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` and expect PASS.

- [ ] **Step 5: Commit** `feat(favorites): convert v1 favorites and stream pins to v2 favorites once`

---

### Task 5: The favorites API with counts; apps instead of kinds

**Review: full** (handlers that write config; concurrency).

**Files:**
- Modify: `internal/web/server.go`, `internal/store/store.go` (`Counts`), `internal/serve/serve.go` (pass its log to `web.Options.Logf`), `cmd_serve.go`/`cmd_run.go`/`helpers.go`/`internal/web/demo/main.go` only as needed to pass `Logf`
- Test: `internal/web/server_test.go`, `internal/store/store_test.go`, `internal/duckstore/bench_test.go`

**Interfaces:**
- Consumes: task 2's `query.Counts`, `CountSpec`, `CountResult`; tasks 3 and 4's `Book`.
- Produces:
  - `web.Options.Logf func(string, ...any)`; the server holds a `*favorites.Book{Base: ConfigBase, Logf: Logf}`.
  - `func (s *Store) Counts(ctx context.Context, sch schema.Schema, source string, specs []query.CountSpec, from, to time.Time) ([]query.CountResult, error)`, wired like `Store.Query` (the read lock, `ReadOnly`, `queryBackend`).
  - `GET /api/apps?source=&from=&to=` → `{"apps":[{"key","count"}]}` (was `/api/kinds`, which is removed).
  - `GET /api/favorites?app=&source=&from=&to=` → `{"favorites":[ListedJSON]}`, where `ListedJSON` is `favorites.Listed` plus `count *int` (`json:"count"`, null when not counted) and `countError string` (`json:"countError,omitempty"`). It lists the favorites of `source` only. Counts come from one `Store.Counts` call over the effective schema of the app (of All, for `*`). Under All, an app favorite's spec carries `App`. Hidden built-ins are listed and not counted.
  - `POST /api/favorites?app=` body `{"name","description","scope","query"}` → 200 `ListedJSON` (no count).
  - `PUT /api/favorites/{scope}/{id}?app=` body `{"name","description","scope","query"}` (`scope` in the body is where it goes) → 200.
  - `PATCH /api/favorites/{scope}/{id}?app=` body `{"pinned":bool?, "hidden":bool?}` → 200.
  - `DELETE /api/favorites/{scope}/{id}?app=` → 200 `{"deleted": id}`; for an override, a Reset.
  - Status codes: `ErrNotFound` 404, `ErrExists` 409, `ErrBadName`/`ErrBuiltin` 400, `ErrNeedApp` 400 `"Choose an app to save"`, and a query that fails `Validate` against the effective schema 400. Removed: `/api/kinds`, `/api/pins`, `PUT|DELETE /api/favorites/{name}`.

- [ ] **Step 1: Write failing tests** (web, through `httptest.NewServer`, `HOME`/config base in a temp dir)
  - `TestFavoritesListCounts`: spans from two apps (`json.Number` durations; kinds server and client; one with `http.request.method`, one with `db.system.name`, one with `severity` ERROR) → `GET /api/favorites?app=shop-api&source=otel` lists every span built-in with exact counts. Logs built-ins are absent. Client · HTTP is listed with count 0 (the server lists it; the page hides it).
  - `TestFavoritesListAll`: under `app=*`, an app favorite of each app is listed with `app` set and counted over its own app only.
  - `TestFavoritesListBadFavorite`: a saved favorite whose filter is `=` `abc` on an int field → listed, with `count` null and `countError` set; the other counts are present.
  - `TestFavoriteCRUD`: POST (id assigned), PUT rename (same id), PUT scope app→global, PATCH pinned, DELETE. A POST with scope app under `app=*` → 400 `Choose an app to save`. A POST with scope global under `app=*` → 200.
  - `TestMarkConcurrent`: 10 parallel PATCH pinned=true on 10 favorites → all pinned, positions 1–10 distinct.
  - `TestConvertLogged`: a v1 app folder → the first `GET /api/favorites` converts it and `Logf` got the lines.
  - `TestAppsEndpoint`: `/api/apps` counts per app; `/api/kinds` and `/api/pins` → 404.
  - Benchmark `BenchmarkFavoriteCounts` (duckstore, reusing `BenchmarkPresenceFilters`' 3-day × 300,000-span fixture): `query.Counts` with every span built-in's spec. Report the p50.

- [ ] **Step 2: Run** `go test ./internal/web/ ./internal/store/ -run 'Favorite|Apps|Mark|Convert'` and expect FAIL.

- [ ] **Step 3: Implement** the handlers. They use `Book`'s own lock, not `writeMu`, for favorites; `writeMu` stays for field settings.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` and expect PASS. Run `go test ./internal/duckstore/ -run '^$' -bench FavoriteCounts -benchtime 5x`. The p50 must be ≤ 500 ms. If it misses, stop and report the number with a per-filter breakdown instead of changing the design.

- [ ] **Step 5: Commit** `feat(web): favorites API with batched counts; /api/apps replaces kinds and pins`

---

### Task 6: Columns from each result

**Files:**
- Modify: `internal/query/sqlrun.go` (`samples`), `internal/query/run.go` (`intervalColumns` takes counts)
- Test: `internal/query/run_test.go`, `internal/duckstore/bench_test.go`

**Interfaces:**
- Produces:
  - When `q.Columns` is empty, `samples` runs a second statement over the same `m`: `SELECT k, count(*) FROM (SELECT unnest(json_keys(attributes)) AS k FROM m) GROUP BY k`. Those counts feed `intervalColumns(counts map[string]int, s schema.Schema) []string`, which orders the columns by `schema.DefaultColumns` as now. With no rows matched, it falls back to `s.Columns`, as now.
  - `const columnTallyRows = 0`, where 0 means every matched row. Step 4 decides whether to cap.

- [ ] **Step 1: Write failing tests**
  - `TestColumnsFromWholeResult`: 150 matched records, where only the oldest 10 (past the 100-row page) have field `cart.size` → the columns include `cart.size`. Today's page-only tally drops it.
  - `TestColumnsFollowFilters`: two kinds of records with different fields, and a filter that matches only the second kind → only the second kind's fields are columns.
  - `TestWidenedFieldFilterAndSort`: `retries` is `json.Number(3)` in some records and `"three"` in others of the same app and source. The inferred type (whatever `schema.FromTallies` widens to) lets `retries = 3` match the numeric records, and sorting by `retries` returns every record without error.

- [ ] **Step 2: Run** `go test ./internal/query/ -run 'ColumnsFrom|ColumnsFollow|Widened'` and expect FAIL (the widened test may already pass; keep it).

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Measure.** Add `BenchmarkSamplesNoColumns` and `BenchmarkSearchRaw` on the presence fixture: a samples query with no columns over the 3 days, and the same with `search: "checkout"`. Run `go test ./internal/duckstore/ -run '^$' -bench 'SamplesNoColumns|SearchRaw' -benchtime 5x`.
  - If the no-columns p50 is over 500 ms, set `columnTallyRows = 5000` (tally the 5,000 most recent matched rows: `… FROM (SELECT attributes FROM m ORDER BY _time DESC NULLS LAST LIMIT 5000)`), add a comment with both numbers, and rerun.
  - If search is over 500 ms, don't change search: report it as a finding for Jim (the spec's "whole line" option).
  - Record the numbers in the commit message.

- [ ] **Step 5: Run** `go test ./... && go vet ./...` and expect PASS. **Commit** `feat(query): the table's columns come from the whole result`

---

### Task 7: The page: favorites list instead of streams

**Model: opus** (largest UI change; many interacting loaders).

**Files:**
- Modify: `internal/web/static/app.js`, `internal/web/static/index.html`, `internal/web/static/app.css`, `internal/web/static/heatmap.js` (only if it refers to `ALL_KINDS`), `CLAUDE.md` (web notes), `docs/DECISIONS.md`, `README.md` (any mention of streams or pins)
- Test: browser check (below); `go test ./internal/web/` for the embed

**Interfaces:**
- Consumes: task 5's endpoints.
- Produces (page):
  - `state.stream`, `ALL_KINDS`, `kinds`, `pins`, `pinCounts`, `loadKinds`, `loadPins`, `togglePin`, `kindRow*`, `selectKind`, `fallbackKind`, `enterAllKinds`, `streamKey`, `serviceFavorites`, `favoriteColumns`, the rail tabs (`#rail-tabs`, `#sb-favs`, `setRail`, `RAIL_KEY`) are gone.
  - `let openFav = null`, holding `{scope, app, id}` for the favorite open now. The URL carries it as `&fav=<scope>:<id>`, where app scope uses `state.app` (or, under All, `&fav=app:<app>:<id>`).
  - `let favs = []` (the last list) and `let apps = []`; `async function loadLists()`: one sequence number; `GET /api/apps` and `GET /api/favorites` (mode, app, range) in parallel; returns false when superseded. It replaces every `loadKinds` call (refresh, mode, app and range changes, and after any favorite write).
  - `function renderFavList()`: rows in the server's order, each with the name (`name · app` for an app favorite under All), its count (`—` with `countError` as the title when null), and a `⋯` menu button. Built-ins with `showEmpty` false and count 0 are left out. Hidden built-ins sit behind a "Hidden (n) ▸" toggle, shown greyed with an Unhide item. The existing "More ▸"/filter box behaviour applies to rows past the first 10 unpinned ones. Pinned rows are marked, as pins are now. The row of `openFav` is selected.
  - `async function openFavorite(f)`: `applyQuery(f.query)`, with the favorite's source as the mode, the favorite's range, and its saved columns (else `[]`). Under All, an app favorite switches to its app (`storeApp`). Then `openFav` is set, temporary widths and hidden columns are reset, and it calls `loadSchema`, `rebuildExplore` and `runQuery`.
  - The menu (`mousedown` `preventDefault`): Pin/Unpin (PATCH); Rename… (`prompt`, then PUT with the current stored query); Hide (built-in) / Reset (override) / Delete (user favorite, with confirm). Every item is disabled with `NEED_APP` as the title for an app favorite under All.
  - Mode switch: `openFav = null`, then `resetQueryParts()`, `loadLists()`, `loadSchema()` and `runQuery()`. The query runs over every record of the mode; nothing needs selecting.
  - `runQuery` and `loadSchema` no longer require a stream. The Heatmap view just runs its query (no `*`). `rootLabel()` is the view plus the open favorite's name.
  - `"span.kind"` cells and the kind built-ins show upper case (CSS `text-transform: uppercase` on cells of path `span.kind`; the value itself stays lower).
  - `CLAUDE.md` (web section): delete the notes on streams, `ALL_KINDS` and "the Spans stream list stays empty". Update "Every async loader…" to name `loadLists`, `loadSchema` and `runQuery`. Update "Pins, favorites and field settings belong to the selected service" to say app, and add that the list under All shows every app's favorites while writes to app favorites stay refused there. Change the note that says field settings apply "to every kind of that source" to "to every record of that source".
  - `docs/DECISIONS.md`: new entry "Favorites replace streams and pins" (date; built-ins in code, overridden by a global favorite of the same id; one source per favorite; conversion once, with `pins.toml.v1` kept; counts from one scan, with the task 5 benchmark number).

- [ ] **Step 1: Write the browser check first** as a checklist in the task's report, using Playwright against the demo. Use temp `HOME`, `go run ./internal/web/demo -port 0 -spans testdata/web/services.jsonl testdata/web/app.jsonl` (or the fixture files that carry several apps, HTTP server spans, a DB client span and an ERROR log), and kill any demo already on the port first (`CLAUDE.md`):
  1. Spans mode: the list shows SERVER … CONSUMER, Server · HTTP, Client · DB, Errors and Stack dumps with counts. A zero-count Gen AI is absent.
  2. Clicking Client · DB → the table shows only client DB spans, its filters appear in the filter rows, and the URL has `fav=global:client_db`.
  3. Pin it → it moves to the top. Reload → still on top and still selected.
  4. Hide Errors → it moves under "Hidden (1)"; Unhide → back.
  5. Switching to Logs → Errors and Stack dumps (logs) are listed; the table shows every log record.
  6. App = All → app favorites are labelled `· app`. Opening one switches the App select. The app favorite's menu items are disabled under All.
  7. Heatmap tab → it draws, with no stream needed.
  8. An old URL with `"stream":"db"` and `"service":"<app>"` in `q` → it opens, the URL is rewritten to `app` and has no `stream`, and no error banner shows.
  9. A v1 app folder put under the temp `HOME` (a `queries.toml` with a `stream` and a `pins.toml`) → after load, the converted favorites appear, and the demo's stderr shows the conversion lines.

- [ ] **Step 2: Implement** the page changes above.

- [ ] **Step 3: Run** `go test ./... && go vet ./...` and expect PASS. Run the browser checklist; every item passes. Attach screenshots of items 1 and 6 to the report.

- [ ] **Step 4: Commit** `feat(web): favorites list with counts replaces the stream list and pins`

---

### Task 8: The Save dialog and OR filters in the page

**Files:**
- Modify: `internal/web/static/app.js`, `internal/web/static/index.html`, `internal/web/static/app.css`
- Test: browser check

**Interfaces:**
- Consumes: task 5's POST/PUT; task 7's `openFav`, `favs`, `loadLists`.
- Produces (page):
  - `<dialog id="fav-dialog">` holds: Name (required, at most 100 characters); Description (one line); Scope radios "This app" / "All apps" ("This app" disabled under All, and both fixed to All apps when the open favorite is a built-in or an override); "Save columns" checkbox (default on when the open favorite has saved columns, else off); Range, shown as text as it will be saved, with a Relative/Absolute switch; and the buttons **Save** (shown when `openFav` is set and writable: PUT to it), **Save as new** (POST), and Cancel. A 409 shows "A favorite with that name exists" inside the dialog. On success it closes, sets `openFav` to the saved one, and runs `loadLists()`.
  - The heart button (`#fav-save`) opens the dialog. Under All, it opens with "All apps" fixed.
  - The range switch starts Relative when `state.range.from` is relative (`isAgo`, `this-run`, `all`) and `to` is `now`, otherwise Absolute. Relative → Absolute writes the last result's resolved `from`/`to` as RFC 3339 (`all` keeps `from` empty). Absolute → Relative writes `from` as whole minutes back from now (`"<n>m"`, at least `1m`) and `to: "now"`, and the shown text says so. `this-run` stays `this-run` under Relative.
  - The saved body: `state` minus `app`, `offset`, `cell` and `format`; `columns` only when "Save columns" is ticked (else `[]`).
  - Filter alternatives: each filter row gets an "or" button that adds an alternative row under it, indented and labelled "or". Each alternative is a full field/op/value triple and can be removed. `state.filters[i].or` holds them. Removing the main row of a group that has alternatives promotes the first alternative. Commit, validate and redraw follow `commitTriple` (the same error display). A favorite opened with alternatives (Server · HTTP) shows them this way.

- [ ] **Step 1: Write the browser check** (same demo setup as task 7):
  1. Open Server · HTTP → its method filter shows `http.request.method` `not-empty`, with an "or" row `http.method` `not-empty`.
  2. Add an "or" alternative to a filter, run → the results include rows matching either.
  3. Heart → the dialog opens Relative with `this-run`. Switch to Absolute → RFC 3339 times shown. Save as new "Slow cart" with This app and Save columns on → it appears in the list with a count; reopening it restores its columns and range.
  4. Edit its filters, Heart → Save (update) → the list shows the same id (the URL's `fav` is unchanged) with the new filters.
  5. Open Client · DB, add a filter, Save → the built-in is shown overridden. The menu shows Reset; Reset brings back the original filters.
  6. Under All: Heart → scope fixed to All apps; saving works.
  7. Saving with a name that exists → the dialog shows the 409 message and stays open.

- [ ] **Step 2: Implement.**

- [ ] **Step 3: Run** `go test ./... && go vet ./...` and expect PASS. Run the checklist; every item passes. Then `golangci-lint run --no-config --default=none -E unused --tests=false ./internal/...` until it prints nothing. Grep `app.js` and the Go sources for leftover `stream`, `kind-list`, `pins` and `services` names (comments included) and fix any stale ones.

- [ ] **Step 4: Commit** `feat(web): Save dialog with scope, columns and range; OR alternatives in filters`

---

## For plan 3 (provided here, not built here)

- `favorites.Book.List("*")` lists every app's favorites, the global ones and the built-ins (with overrides applied), each with `ID`, `Name`, `Description`, `Scope`, `App` and `Query`.
- Ids are SQL-safe slugs that never change, and the built-in ids are fixed (task 3).
- `ToSQL`'s `where` compiles filters, `Or` groups and search for the `logs`/`spans` model views (task 2). Plan 3's `where_sql` reuses it.
