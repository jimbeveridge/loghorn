# Schema v2, plan 3: the SQL surface for an LLM — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use orchestrating-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `loghorn query -sql` gives an LLM what it needs to investigate an incident: `logs` and `spans` views with the v2 fixed columns (`"span.kind"` included) and `attributes`, `loghorn.favorites` (every favorite with its filter as SQL and its page link), a `favorites."<id>"` view per global favorite that saved its columns, `loghorn.fields` (what to group by), and `loghorn.attr`. The guard lets the new objects through read-only, and `query -h` teaches an incident walk-through.

**Architecture:** The table model stays one DDL list that `Store.SQL` applies under `Engine.WithModel`. `duckstore.ModelDDL` takes a `Model` (tables plus favorite rows) and returns the core statements and, separately, the favorite views, which are applied one by one after the core commits, so one bad view can't take `-sql` down. `query.WhereSQL` compiles a favorite's search and filters with the same code `ToSQL` uses. The web `/api/sql` handler reads `favorites.Book.List("*")`, builds each favorite's page link (no focus), and passes the list to `Store.SQL`.

**Tech Stack:** Go (cgo, DuckDB via `github.com/duckdb/duckdb-go/v2`, DuckDB 2.0), TOML favorites (read only).

**Spec:** `docs/superpowers/specs/2026-12-03-schema-v2-favorites-design.md` §5 (scope), §2 and §3 (columns, flat dotted keys, `loghorn.attr`), "Calls made", "Left to the builder". Also `docs/superpowers/specs/2026-12-04-workspaces-and-runs-design.md` §5–§6 (favorites carry no focus; `loghorn.instances`; the favorite-view join example; run macros gone). Plans 1 and 2 are done; plan 2's "For plan 3" section lists what this plan consumes.

## Open questions

None. The product calls this plan makes are under "Calls made"; Jim may correct any of them.

## Where the spec and the landed code differ (follow the code)

- **The model views keep their typed field columns and identity columns.** Spec §5 says "the v2 fixed columns plus `attributes`". Today's views also carry one typed column per tallied field and the nine identity columns (workspaces-and-runs, resource first), and `ToSQL`'s `where` names fields as columns (`"http.route"`), so `where_sql` needs them. This plan adds the missing fixed columns and `attributes`; it removes nothing.
- **`loghorn.attr` takes the JSON as its first argument:** `loghorn.attr(attributes, 'http.route')`. DuckDB refuses a macro body that names a column ("Referenced column "attributes" was not found because the FROM clause is missing"; a default parameter can't name a column either; checked with DuckDB 2.0). No typed variants: the help shows `TRY_CAST(… AS DOUBLE)`.
- **The run macros are gone** and `this-run` reads as `all` (workspaces-and-runs §5). `range_from` shows `all` for a stored `this-run`.
- **Identity fields:** `ToSQL` refuses a field named like a non-promoted identity column (`host.name`, `vcs.*`, `loghorn.run.id`). A favorite filtering on one gets `where_sql` NULL and no view. The page still runs it (it reads the record's own field).
- **The model uses inferred types over every app** (`schema.Effective(inferred, nil)` of app `*`), not the app's saved field settings, as it does today. `where_sql` is compiled against that same schema so it always binds to the view; a favorite whose filter only validates under one app's narrower type or a saved type override gets `where_sql` NULL.
- **`loghorn.instances` exists** (workspaces-and-runs). Favorite views carry `"service.instance.id"` so the help's join example works on them.
- **Archive retention** changed `internal/duckstore` (no `ClearStale`/import; `commit.go`). This plan touches no migration or archive code. `loghorn.fields` reads `memory.main.all_fields`, the existing tally view, which covers the hot table and every retained day (tallies expire with `expireTallies`).

## Calls made in this plan (Jim may correct)

- **`loghorn.favorites` columns**, in this order: `id`, `name`, `description` (NULL when empty), `scope` (`app` | `global`), `app_key` (NULL for global), `source` (**the table to query**: `logs` or `spans`, not `log`/`otel`), `where_sql` (NULL when the filter doesn't compile for the model), `range_from`, `range_to` (as saved; `this-run` shown as `all`), `columns` (`VARCHAR[]`, NULL when none saved), `url`. Rows in `Book.List("*")` order. Hidden built-ins are included (hiding is a sidebar choice, and the LLM still benefits). Later columns (`needs`, `outputs`, `focus_rule`) are one entry each in `favoriteColumns` (task 2).
- **`where_sql`** is search and filters only, ANDed, `TRUE` when there are none. No app (that is `app_key`), no range, no focus.
- **`url`**: `http://127.0.0.1:<port>/?fav=<ref>&q=<query JSON>` with the favorite's query (app set for an app favorite, `focus`, `cell` and `offset` cleared, `this-run` → `all`). `fav` is `global:<id>` or `app:<app>:<id>` (the page's `parseFav` form). With port 0 (a test server) it is host-less (`/?fav=…`), which `loghorn query` also accepts.
- **A favorite view** is `CREATE VIEW memory.favorites."<id>" AS SELECT seq, "time", app_key, "service.instance.id", <saved columns> FROM memory.main.<table> WHERE <where_sql>`. A saved column that is already one of the first four, or has no model column (`fieldIdent` refuses it), is left out. A global favorite with no saved columns or with `where_sql` NULL gets no view. Built-ins have no saved columns, so they become views only through an override that saved columns.
- **Fixed columns always present in both views**, after the identity columns and in this order: `"service.namespace"`, `"otel.scope.name"`, `trace_id`, `span_id`, `parent_span_id`, `"span.kind"`, `severity`, `message`, `duration_ms`. Each is read as the page reads the field (through `relation`, promoted ones from their storage column for spans), with the inferred type when tallied, else the default type in `fixedFields`. `attributes` (JSON) is the last column. `_source` and `_time_inherited` are not exposed (the table says the source; nothing asked for the other).
- **`loghorn.fields`** has one row per source, app, arrival day and path (the tally's grain): `source` (`logs`|`spans`), `app_key`, `day` (DATE; NULL for replayed records, day 0), `path`, `sql_name` (the view column, quoted where SQL needs it; NULL when the path has no column), `sql_type` (the view column's type), `n`. Counts are per arrival day, not per record time; the help says so.
- **A broken favorites file** doesn't fail `-sql`: the handler falls back to `favorites.Builtins()` and adds an `X-Loghorn-Note`. `List("*")` may convert a v1 app folder on first read, as the page's list does; plan 3 adds no write of its own.

## Global Constraints

- Work in the worktree `/Users/jim/code/loghorn/.claude/worktrees/schema-v2-plan-3` (branch `schema-v2-plan-3`). Another session shares the main checkout's index: never `git add` or commit there. Commit with `git commit -m "…" -- <paths>`. At least one commit per task; every commit builds and passes `go test ./...` and `go vet ./...`.
- Plan 3 changes nothing in `internal/favorites` (model or API): favorites are read-only input. It touches no migration or archive code in `internal/duckstore`.
- loghorn is public: no private app names in code, tests, docs or commits (use `shop-api`, `mail-worker`, …).
- Tests never reach a real serve, the real data folder or `~/.config/loghorn`: `HOME` (and `ConfigBase`) in temp dirs; socket paths under `os.MkdirTemp("/tmp", …)`; binary tests append `noAgent`. Handler tests use `httptest.NewServer` or the unix-socket helpers in `internal/web/sql_test.go`; number values in test records are `json.Number`.
- Unset `AI_AGENT` for any `duckdb` CLI a test runs. The engine's config is locked in `harden()`: nothing may `SET`.
- Flat dotted keys (§3): `attributes->>'a.b'` and `loghorn.attr(attributes, 'a.b')` read the flat key `a.b`; `attributes->>'$.a.b'` reads the nested form. An unquoted `service.name` is table `service`, column `name`; the column is `"service.name"`. Help, header and examples use the right forms.
- `topHelp` is unchanged, so README's `<!-- loghorn help -->` block stays equal to it (`TestReadmeUsageMatchesHelp`). README edits are in task 7 only, based on the committed README in the worktree.

## Review Focus

1. **Favorite text that tries to leave its quotes.** A name, description, filter value or search holding `'`, `"`, `\`, `--`, `;`, `*/` or a newline shows verbatim in `loghorn.favorites`, and no statement beyond the model runs. A NUL byte drops that favorite's row with a warning. Tests: task 2 `TestFavoritesQuoting`; task 3 `TestFavoriteViewBodyChecked`.
2. **A favorite whose filter names a field no record has** (Client · DB on an app with no DB spans; a filter on `cart.size` before any cart record). `where_sql` still runs and selects nothing; it never fails with "column not found", and its view binds. Tests: task 2 `TestWhereSQLAbsentField`; task 3 `TestFavoriteViewAbsentColumn`.
3. **A favorite that can't compile for the model** (a filter on `host.name`, `>` on a field that widened to string across apps). Its row has `where_sql` NULL and no view, and every other row and view is there. Tests: task 2 `TestFavoritesBadFilter`; task 3 `TestFavoriteViewSkipsBadFavorite`.
4. **Reaching around the guard by name.** `favorites.x` and `loghorn.x` are read only from the `memory` catalog: `loghorn_db.favorites.x`, a CTE named `favorites` used as a schema, `main.favorites` and a table function in a favorite view's place are refused, and no attached catalog is ever named `loghorn` or `favorites` (a two-part name could resolve to a catalog). Tests: task 3 `TestCheckReadOnlyFavorites`, `TestNoCatalogShadowsModelSchemas`.
5. **The same rows on the page and in SQL.** For every built-in, `SELECT seq FROM <source> WHERE <where_sql>` returns exactly the ids `Store.Query` returns for the favorite (app `*`, range all), including Or groups, the stack-header regex on a multi-line message, and `"span.kind"`. Test: task 2 `TestBuiltinsWhereSQLParity`.

---

### Task 1: `logs` and `spans` carry the v2 fixed columns and `attributes`

**Files:**
- Modify: `internal/duckstore/model.go` (`modelColumns`, `modelSelect`), `internal/store/sql.go` (`modelTables`), `internal/query/tosql.go` (`modelColumns`, `SQLHeader`), `cmd_query.go` (`queryUsage`, the "Tables:" paragraph only)
- Test: `internal/duckstore/model_test.go`, `internal/store/sql_test.go`, `internal/query/tosql_model_test.go`, `cmd_query_sql_test.go`

**Interfaces:**
- Produces:
  - `var duckstore.FixedFields = []schema.Field{{Path: "service.namespace", Type: TString}, {Path: "otel.scope.name", Type: TString}, {Path: "trace_id", Type: TString}, {Path: "span_id", Type: TString}, {Path: "parent_span_id", Type: TString}, {Path: "span.kind", Type: TString}, {Path: "severity", Type: TString}, {Path: "message", Type: TString}, {Path: "duration_ms", Type: TFloat}}` — the default type is used only when the schema has no field of that path.
  - `func duckstore.WithFixed(s schema.Schema) schema.Schema`: a copy of `s` whose `Fields` contain every `FixedFields` path (the schema's own field kept when present). `store.modelTables` applies it, so the view and anything compiled for it (task 2) see one schema.
  - Model column order: `seq, "time", app_key, raw`, the nine identity columns, the fixed columns above, the other field columns, then `attributes` (JSON, the stored object). A fixed path wins a case clash with a tallied field (`Severity` gets no column).
  - `attributes` joins `modelColumns` in both `duckstore` and `query`: a field named `attributes` (any case) has no column, and `fieldIdent("attributes")` is refused with the existing "has no column" message.
  - `SQLHeader` and `queryUsage` name the fixed columns and `attributes`, and say that `"span.kind"` is `client`, `server`, `internal`, `producer` or `consumer` (lower case) for spans.

- [ ] **Step 1: Write failing tests**
  - `TestModelSpanKindColumn` (duckstore): a span with `kind: "SERVER"` and one with `kind: "CLIENT"` → `SELECT "span.kind" FROM spans ORDER BY seq` is `server`, `client`; `kind` is still a column too.
  - `TestModelFixedColumnsAlwaysPresent` (store): a store holding only plain log lines → `DESCRIBE spans` and `DESCRIBE logs` list every `FixedFields` path and `attributes`, in the order above; `SELECT trace_id, duration_ms FROM spans` runs (no rows).
  - `TestModelAttributesColumn` (store): a log line `{"http":{"route":"a"},"http.route":"b",…}` → `SELECT attributes->>'http.route', attributes->>'$.http.route' FROM logs` is `b`, NULL; `json_keys(attributes)` holds `_nested.http.route`.
  - `TestModelFieldNamedAttributes` (duckstore): a field `Attributes` gets no column, and `attributes` is the JSON column.
  - `TestToSQLSpanKindOverModel` (query, in `tosql_model_test.go`): `ToSQL` of a spans query with filter `span.kind = server` runs over the model and selects the server span's seq only.
  - `TestToSQLRefusesAttributesField` (query): a filter on field `attributes` → error containing `has no column`.
  - Extend `TestQueryUsageTeachesSQL`: help contains `"span.kind"` and `attributes`.

- [ ] **Step 2: Run** `go test ./internal/duckstore/ ./internal/store/ ./internal/query/ . -run 'SpanKind|FixedColumns|Attributes|TeachesSQL'` and expect FAIL.

- [ ] **Step 3: Implement.** In `modelSelect`, the fixed paths come first among the field columns, read through `relation` like any field (so `"span.kind"` reads the promoted column for spans and the attribute for logs, as `promoted` decides). `attributes` is passed through `relation`'s base columns as it already is; select it last.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` and expect PASS.

- [ ] **Step 5: Commit** `feat(sql): logs and spans carry the v2 fixed columns, "span.kind" and attributes`

---

### Task 2: `where_sql` and `loghorn.favorites`

**Review: full** (user text becomes DDL; shared query compilation).

**Files:**
- Modify: `internal/query/tosql.go` (split `where`), `internal/duckstore/model.go`, `internal/store/sql.go`, every caller of `Store.SQL` and `ModelDDL`/`WithModel` (`internal/web/sql.go` passes `nil` until task 4; tests)
- Create: `internal/duckstore/model_favorites.go`
- Test: `internal/query/tosql_test.go`, `internal/duckstore/model_test.go`, `internal/store/sql_favorites_test.go`

**Interfaces:**
- Consumes: task 1's `WithFixed`; `favorites.Builtins()` (tests only).
- Produces:
  - `func query.WhereSQL(q Query, s schema.Schema) (string, error)`: validates each filter and alternative as `Validate` does (`validateFilter`, the nested-`Or` rule), then ANDs the search condition and the filter conditions that `where` builds, through one shared helper `(b *sqlBuilder) filterConds(q Query, s schema.Schema) ([]string, error)` that `where` also calls. Returns `TRUE` when there are none. Never includes app, range, focus or cell.
  - `type duckstore.Model struct { Tables []ModelTable; Favorites []ModelFavorite }`.
  - `type duckstore.ModelFavorite struct { ID, Name, Description, Scope, App, Table, WhereSQL, RangeFrom, RangeTo, URL string; Columns []string; View string }` (`View` is task 3's; empty here). Empty strings and a nil `Columns` are NULL, except `ID`, `Name`, `Scope`, `Table`, `RangeFrom` and `RangeTo`.
  - `func duckstore.ModelDDL(m Model) (core, views []string)`; `func (e *Engine) WithModel(ctx context.Context, core, views []string, fn func() error) error` (`views` is applied in task 3; it is `nil` here). The cache key covers both lists.
  - `loghorn.favorites` is `CREATE VIEW memory.loghorn.favorites AS SELECT … FROM (VALUES …) f(…)` with every value a literal (`lit`, `CAST(NULL AS …)`, a `VARCHAR[]` list literal), built from a table `var favoriteColumns = []struct{ name, typ string; val func(ModelFavorite) string }` so a new column is one entry. With no favorites it is an empty view of the same columns (`WHERE false`).
  - `type store.SQLFavorite struct { ID, Name, Description, Scope, App string; Query query.Query; URL string }`.
  - `func (s *Store) SQL(ctx context.Context, q string, max int, favs []SQLFavorite) (SQLResult, error)`.
  - `store.modelTables(favs)`: per source, `WithFixed(Effective(inferred "*", nil))` plus a field (type string, count 0) for every path a favorite of that source names in a filter, an alternative or saved columns and the schema lacks, so `where_sql` and every view bind.
  - `func favoriteRow(f SQLFavorite, s schema.Schema) (duckstore.ModelFavorite, bool)`: `Table` from the query's source; `WhereSQL` from `query.WhereSQL(f.Query, s)`, "" on error; `RangeFrom` with `this-run` → `all` and "" → `all`; `RangeTo` "" → `now`. `false` (row dropped, `Engine.Warn` once with the favorite's id) when any text field or filter value holds a NUL byte or invalid UTF-8.

- [ ] **Step 1: Write failing tests**
  - `TestWhereSQL` (query): `kind_server`'s query → exactly `"span.kind" = 'server'`; no filters → `TRUE`; a search plus two filters → `raw ILIKE … AND … AND …` in that order; an `Or` group → `(… OR …)`; a range, an app and a focus on the query appear nowhere in the text.
  - `TestWhereSQLInvalid` (query): `>` on a string field, and a filter on `host.name` → error.
  - `TestFavoritesTable` (store): two `SQLFavorite`s (a global log favorite with columns `[message, code]` and range `1h`/`now`; an app favorite of `shop-api` over spans with range `this-run`) → `SELECT * FROM loghorn.favorites ORDER BY id` gives the exact columns in the "Calls made" order and values: `source` `logs`/`spans`, `app_key` NULL / `shop-api`, `columns` `[message, code]` / NULL, `range_from` `1h` / `all`.
  - `TestFavoritesQuoting` (store): name `it's "x" -- ; */`, description with `\` and a newline, a filter value `a'); DROP VIEW logs; --` and a search `%_'\` → each reads back verbatim; `where_sql` reads back and, pasted into `SELECT count(*) FROM logs WHERE …`, runs; `logs` still exists. A favorite with a NUL in its name → absent, the others present.
  - `TestFavoritesBadFilter` (store): a favorite filtering `host.name = x` → its row has `where_sql` NULL; the other rows have theirs.
  - `TestWhereSQLAbsentField` (store): a spans favorite filtering `db.system.name not-empty` with no record holding it → `SELECT count(*) FROM spans WHERE <where_sql>` is 0, no error.
  - `TestBuiltinsWhereSQLParity` (store): a store with spans of each kind, HTTP server and client spans (`http.request.method` and legacy `http.method`), a DB client span, an RPC, a messaging and a gen_ai span, an ERROR span, a span whose `events` carry `exception.stacktrace`, and logs including `"starting worker\npanic: boom"` and a `stack` field. For every `favorites.Builtins()` entry: the ids of `SELECT seq FROM <table> WHERE <where_sql> ORDER BY seq` equal the ids `Store.Query` returns for the built-in's query with app `*` and range all. Each built-in's `where_sql` is non-NULL.
  - `TestWhereSQLWidenedField` (store): `retries` is a number in `shop-api` and a string in `mail-worker`; an app favorite of `shop-api` with `retries = 3` → either `where_sql` is NULL or its rows within `app_key = 'shop-api'` equal the page's (`Store.Query` under `shop-api`).
  - Update existing `Store.SQL`, `ModelDDL` and `WithModel` callers in tests to the new signatures.

- [ ] **Step 2: Run** `go test ./internal/query/ ./internal/duckstore/ ./internal/store/ -run 'WhereSQL|Favorites|Builtins'` and expect FAIL.

- [ ] **Step 3: Implement** as in Interfaces. `Store.SQL` builds the favorite rows from the same per-source schemas it builds the tables from.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` and expect PASS.

- [ ] **Step 5: Commit** `feat(sql): loghorn.favorites with each favorite's filter as SQL`

---

### Task 3: `favorites."<id>"` views; the guard and `loghorn.tables` see them

**Review: full** (the `-sql` guard is a security boundary).

**Files:**
- Modify: `internal/duckstore/model.go` (`WithModel`, `applyModel`, `tablesView`), `internal/duckstore/model_favorites.go`, `internal/duckstore/guard.go` (`modelSchemas`), `internal/store/sql.go`
- Test: `internal/duckstore/guard_test.go`, `internal/duckstore/model_test.go`, `internal/store/sql_favorites_test.go`

**Interfaces:**
- Consumes: task 2's `Model`, `ModelFavorite.View`, `WithModel(ctx, core, views, fn)`, `favoriteRow`.
- Produces:
  - `store.favoriteView(f SQLFavorite, row duckstore.ModelFavorite) string`: the body in "Calls made" (over `memory.main.<table>`), only for `Scope == "global"`, non-empty saved columns and non-empty `WhereSQL`; else "". `func keepReadOnly(ctx context.Context, db *sql.DB, bodies map[string]string, warn func(string)) map[string]string` (store) keeps, by id, the bodies that `duckstore.CheckReadOnly` passes (parse-only, it binds nothing) and calls `warn` once for each it drops; `Store.SQL` applies it with `s.e.DB()` and `Engine.Warn`.
  - `ModelDDL`'s `core` starts with `DROP SCHEMA IF EXISTS memory.favorites CASCADE` and `CREATE SCHEMA memory.favorites`; `views` holds one `CREATE VIEW memory.favorites.<ident(id)> AS <body>` per body.
  - `WithModel` applies `core` in one transaction (as now), then each of `views` as its own statement. A view that fails (a bind error) is skipped, and `Engine.Warn` reports it once per model text with the view's name. `fn` runs either way.
  - `guard.go`: `modelSchemas` gains `favorites`; the refusal message stays.
  - `loghorn.tables` lists `logs`, `spans`, `loghorn.favorites`, `loghorn.instances` (and `loghorn.fields` once task 5 adds it: the list is every view in `memory.loghorn` but `tables`) and each `favorites."<id>"`, each `name` ready to paste (schema-qualified, quoted where SQL needs it), with its columns as today.

- [ ] **Step 1: Write failing tests**
  - `TestFavoriteView` (store): a global spans favorite `slow_cart` with columns `[http.route, duration_ms]` and filter `duration_ms > 500` → `SELECT * FROM favorites.slow_cart` has columns `seq, time, app_key, service.instance.id, http.route, duration_ms` and only the slow spans; `WHERE "time" >= …` narrows it. An app favorite with columns and a global favorite without columns → no view (`favorites.<id>` is an unknown table).
  - `TestFavoriteViewKeywordID` (store): a global favorite with id `select` → `SELECT count(*) FROM favorites."select"` works.
  - `TestFavoriteViewAbsentColumn` (store): saved column `cart.size`, which no record has → the view exists and the column is NULL.
  - `TestFavoriteViewSkipsBadFavorite` (store): one favorite with `where_sql` NULL and one good → only the good view; `loghorn.favorites` has both rows.
  - `TestFavoriteViewBindFailure` (duckstore): `WithModel` with a view statement that fails to bind (`SELECT nope FROM memory.main.logs`) and a good one → `fn` runs, the good view and `logs` work, the warning names the bad view.
  - `TestFavoriteViewBodyChecked` (store): `keepReadOnly` with bodies `{"ok": "SELECT seq FROM memory.main.logs", "bad": "SELECT * FROM read_text('x')"}` keeps only `ok` and warns once naming `bad`.
  - `TestCheckReadOnlyFavorites` (duckstore guard): allowed `SELECT * FROM favorites.x`, `FROM memory.favorites."x"`, `SELECT loghorn.attr(attributes, 'k') FROM logs` (task 5 makes it run; the guard allows it now). Refused, each with the `is not allowed` text: `loghorn_db.favorites.x`, `loghorn_db.main.favorites`, `main.favorites`, `SELECT * FROM favorites` (no schema), `WITH favorites AS (SELECT 1) SELECT * FROM favorites.x JOIN all_records USING (seq)`.
  - `TestNoCatalogShadowsModelSchemas` (duckstore): on an engine with its file attached, `SELECT database_name FROM duckdb_databases()` holds neither `loghorn` nor `favorites`.
  - `TestTablesListsModel` (store): `SELECT name FROM loghorn.tables ORDER BY name` lists `favorites."select"`, `favorites.slow_cart`, `logs`, `loghorn.favorites`, `loghorn.instances`, `spans` (task 5 adds `loghorn.fields` to this test), with `favorites."select"` quoted and `favorites.slow_cart` not.

- [ ] **Step 2: Run** `go test ./internal/duckstore/ ./internal/store/ -run 'FavoriteView|CheckReadOnly|NoCatalog|TablesLists'` and expect FAIL.

- [ ] **Step 3: Implement** as in Interfaces.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` and expect PASS.

- [ ] **Step 5: Commit** `feat(sql): favorites."<id>" views for global favorites with saved columns; the guard allows them`

---

### Task 4: `/api/sql` lists every favorite, with its page link

**Files:**
- Modify: `internal/web/sql.go`
- Create: `internal/web/sql_favorites.go`
- Test: `internal/web/sql_test.go`, `cmd_query_sql_test.go`

**Interfaces:**
- Consumes: task 2's `store.SQLFavorite`, `Store.SQL(ctx, q, max, favs)`; `favorites.Book.List("*")`, `favorites.Builtins()`, `favorites.Listed` (read only).
- Produces:
  - `func (s *server) sqlFavorites() ([]store.SQLFavorite, string)`: from `s.book.List("*")`; on error, `favorites.Builtins()` as global favorites and the note `favorites unavailable: <err>; loghorn.favorites lists the built-ins only`.
  - `func favoriteURL(port int, l favorites.Listed) string`: the "Calls made" link. The query is copied with `Focus`, `Cell` nil, `Offset` 0, `App` = `l.App` for an app favorite (else ""), `this-run` → `all`; `q` is its `json.Marshal`. Parameters through `url.Values.Encode()`.
  - The handler sends the note, when any, in `X-Loghorn-Note` (joined with `; ` to the row-cap note).

- [ ] **Step 1: Write failing tests**
  - `TestSQLListsFavorites` (web, over the unix socket): a global favorite and a `shop-api` favorite created through `favorites.Book` under the test's `ConfigBase` → `SELECT id, scope, app_key FROM loghorn.favorites` holds both and every built-in.
  - `TestFavoriteURL` (web): for an app favorite with a query that carries a `Focus` and `Range{From: "this-run"}`, the URL starts with `http://127.0.0.1:4380/?`; `fav` is `app:shop-api:<id>`; decoding `q` gives `app` `shop-api`, `range.from` `all` and no `focus` key; the URL has none of the parameters `host`, `repo`, `branch`, `run`, `commit`, `at`. Port 0 → it starts with `/?`. A global favorite → `fav=global:<id>` and no `app` in `q`.
  - `TestSQLFavoritesFileBroken` (web): an unparseable `<ConfigBase>/queries.toml` → the SQL answers 200, `loghorn.favorites` holds the built-ins, and `X-Loghorn-Note` starts with `favorites unavailable`.
  - `TestQuerySQLFavorites` (root, `cmd_query_sql_test.go`): `runCLI` with `opts{sql: "SELECT count(*) AS n FROM loghorn.favorites WHERE id = 'kind_server'"}` prints `n\n1\n`.

- [ ] **Step 2: Run** `go test ./internal/web/ . -run 'SQLListsFavorites|FavoriteURL|FavoritesFileBroken|QuerySQLFavorites'` and expect FAIL.

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run** `go test ./... && go vet ./...` and expect PASS.

- [ ] **Step 5: Commit** `feat(web): -sql sees every app's favorites, each with its page link`

---

### Task 5: `loghorn.fields` and `loghorn.attr`

**Files:**
- Modify: `internal/duckstore/model.go` (core DDL; share the column choice of `modelSelect`)
- Test: `internal/duckstore/model_test.go`, `internal/store/sql_test.go`

**Interfaces:**
- Consumes: task 2's `Model`; `memory.main.all_fields` (`day, app_key, source, path, n, kinds`), read only.
- Produces:
  - `func modelColumnsOf(t ModelTable) []schema.Field`: the fields that get a column, in column order (the selection `modelSelect` makes today, extracted so `loghorn.fields` and the views agree).
  - `loghorn.fields` (columns in "Calls made"): `all_fields` joined (LEFT) with a `VALUES` list of `(source, path, sql_name, sql_type)` for every column of each table. `sql_type` is the SQL type of the view column (duration → `DOUBLE`, time → `TIMESTAMPTZ`, as `modelValue` makes them). `day` is `DATE '1970-01-01' + day` when `day > 0`, else NULL. A tallied path with no column has NULL `sql_name` and `sql_type`.
  - `CREATE MACRO memory.loghorn.attr(j, key) AS json_extract_string(j, '/' || replace(replace(key, '~', '~0'), '/', '~1'))` — a JSON pointer, so any key (one starting with `$` or `/`, one holding `.`) reads the flat key.
  - `TestModelNoMacros` (store) keeps its assertions on the retired run macros.

- [ ] **Step 1: Write failing tests**
  - `TestFieldsView` (store): records of two apps, one with `http.route`, one with `code` as a number → `SELECT source, app_key, path, sql_name, sql_type, sum(n) FROM loghorn.fields WHERE path IN ('http.route', 'code') GROUP BY ALL ORDER BY ALL` is exact (`"http.route"` quoted, `code` bare, `BIGINT`); a path of a field named `time` has NULL `sql_name`; `day` is today's date for live records.
  - `TestAttrMacro` (store): attributes `{"a.b":"x","a":{"b":"y"},"$k":"d","p/q":"s"}` → `loghorn.attr(attributes, 'a.b')` `x`; `attributes->>'$.a.b'` `y`; `loghorn.attr(attributes, '$k')` `d`; `loghorn.attr(attributes, 'p/q')` `s`; a missing key NULL; `TRY_CAST(loghorn.attr(attributes, 'n') AS DOUBLE)` a number.
  - Extend task 3's `TestTablesListsModel` with `loghorn.fields`.
  - `TestStoreSQLServiceNameTrap` (store): `SELECT "service.name" FROM spans` works; `SELECT service.name FROM spans` fails with DuckDB's error (pins the trap the help warns about).

- [ ] **Step 2: Run** `go test ./internal/duckstore/ ./internal/store/ -run 'FieldsView|AttrMacro|ServiceNameTrap|NoMacros'` and expect FAIL.

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run** `go test ./... && go vet ./...` and expect PASS.

- [ ] **Step 5: Commit** `feat(sql): loghorn.fields from the tallies and loghorn.attr(attributes, key)`

---

### Task 6: `query -h` teaches an incident; header and notes

**Files:**
- Modify: `cmd_query.go` (`queryUsage`), `internal/query/tosql.go` (`SQLHeader`: name `loghorn.favorites`, `loghorn.fields`, `loghorn.attr`), `CLAUDE.md` (a short "SQL model" note)
- Test: `cmd_query_sql_test.go`

**Interfaces:**
- Consumes: tasks 1–5.
- Produces (help text, after the `loghorn.instances` paragraph): one paragraph naming `loghorn.favorites` (its columns, `where_sql`, `source` as the table), `favorites."<id>"` (global favorites with saved columns; no range, no focus: add `WHERE "time" …`), `loghorn.fields` (per arrival day) and `loghorn.attr(attributes, 'key')` with the trap line (`attributes->>'$.a.b'` reads the nested form; `service.name` unquoted is table `service`). Then "Investigating an incident:" with these steps, each a runnable command (`@-` heredocs where SQL has quotes):
  1. `SELECT id, name, source, where_sql FROM loghorn.favorites`
  2. a rate: `SELECT time_bucket(INTERVAL 1 MINUTE, "time") AS minute, count(*) AS n FROM spans WHERE "time" >= now() - INTERVAL 1 HOUR AND "span.kind" = 'server' GROUP BY ALL ORDER BY minute` (the `where_sql` of `kind_server`, pasted)
  3. a breakdown: `SELECT path, sum(n) AS n FROM loghorn.fields WHERE source = 'spans' GROUP BY ALL ORDER BY n DESC LIMIT 20`, then `SELECT "http.route", count(*) AS n, avg(duration_ms) AS avg_ms FROM spans WHERE … GROUP BY ALL ORDER BY n DESC`
  4. a baseline: the same breakdown for the hour a day earlier
  5. samples: `SELECT "time", trace_id, "http.route", duration_ms, message FROM spans WHERE … ORDER BY duration_ms DESC LIMIT 20`
  6. a favorite view narrowed to a worktree's latest run by joining `loghorn.instances` on `"service.instance.id"` (the workspaces-and-runs example), with the existing note that the join covers instance rows only.
- `CLAUDE.md` note (under "Commands and serve"): "`Store.SQL` takes the favorites (`/api/sql` reads `Book.List("*")`); favorite views are applied after the model's core DDL, one by one, so a bad one is skipped; `where_sql` and the views are compiled against the model's own schema (`WithFixed`, every app)."

- [ ] **Step 1: Write failing tests**
  - Extend `TestQueryUsageTeachesSQL`: help contains `loghorn.favorites`, `where_sql`, `favorites."`, `loghorn.fields`, `loghorn.attr(attributes,`, `Investigating an incident`, `"service.name"`, and still none of `this_run`, `loghorn.run.id`.
  - `TestQueryUsageExamplesRun` (root): extract every `-sql '…'` one-liner and every `-sql @- <<'SQL'` … `SQL` block from `queryUsage` (undo the `'\''` shell quoting), run each through `runCLI` against a socket serving a store with server and client spans carrying `http.route`, `service.instance.id` and `duration_ms`, logs, and one global favorite with saved columns → every one exits 0.

- [ ] **Step 2: Run** `go test . -run 'QueryUsage'` and expect FAIL.

- [ ] **Step 3: Write** the help, header and note.

- [ ] **Step 4: Run** `go test ./... && go vet ./...` and expect PASS. Then `golangci-lint run --no-config --default=none -E unused --tests=false ./internal/...` and repeat until it prints nothing.

- [ ] **Step 5: Commit** `docs(query): -sql help walks through an incident with favorites, fields and attr`

---

### Task 7: README

Docs only, kept small, last: the main checkout's README has uncommitted edits by others, so expect a conflict when this lands. Base it on the committed README in the worktree. No reviewer.

**Files:**
- Modify: `README.md` (the `-sql` bullet under "Query from the command line" only)

- [ ] **Step 1: Edit.** After the `loghorn.tables` sentence, add two sentences: `loghorn.favorites` lists every favorite (built-ins, global and each app's) with its filter as `where_sql` and its page link; a global favorite with saved columns is also a view, `favorites."<id>"`; `loghorn.fields` lists field paths with their SQL names and counts per day; `loghorn.attr(attributes, 'key')` reads a flat dotted key. Point to `loghorn help query` for the incident walk-through. Leave the `<!-- loghorn help -->` block alone.

- [ ] **Step 2: Run** `go test . -run TestReadmeUsageMatchesHelp` and expect PASS.

- [ ] **Step 3: Commit** `docs(readme): the SQL surface: favorites, favorite views, fields, attr`
