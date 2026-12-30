# RFC: standard OTel attributes as typed columns

Status: Implemented on branch `promoted-attrs`; not landed yet (see "The existing store").
Date: 2026-12-16, revised 2026-12-30 against `df4c3a9`. Issue: #32.

Decisions marked **User** were settled with the user. Those marked
**Proposed** are the author's calls and may be changed.

## Summary

Every attribute of a record is stored in one JSON column, `attributes`. A
filter or a group on an attribute parses that JSON in every row in range,
and a Parquet archive can't skip row groups for it. Through `serve`, such a
query over the author's 10.8M spans takes 13–14 s, past `query -sql`'s
default time limit of 10 s. The target is 500 ms.

**Recommendation:** store 54 standard OpenTelemetry attributes as typed
columns of the records table too, in the hot DuckDB table and in every
Parquet archive, each named exactly as its attribute. The attribute also
stays in `attributes`. Two small changes go with it: DuckDB's Parquet
metadata cache is turned on, and a span's `name` is read from the column
that already holds it.

From the CLI, the final build answers the same attribute queries in 240–450 ms,
and the page's requests take 160–480 ms, with the same results. The archives
grow by 9.1%. Two that read only columns miss the target: logs by `event.name`
(564 ms) and the page's p95 by span name (514 ms).

## What changed since the first draft

- **New measurements** replace the spikes' (see "Measurements"). The store
  is the same author's, now 12.0M records.
- **Schema 7, not 6.** Schema 6 is the severity change (D-078).
- **No migration in the product.** The migration code was deleted with
  schema 6: `duckstore.CheckVersions` refuses files of another schema. See
  "The existing store".
- **The read path exists.** `storedRead` (`internal/duckstore/read.go`) reads
  a promoted column bare when its type is the field's, and reads severity,
  a span's status, IDs and duration from their columns (#33). This RFC
  adds names to it.
- **The value rule is `schema.Convert`,** not a table of its own.
- **A type mismatch reads the JSON,** so no value disappears from a field.
- **Added: the Parquet metadata cache.** Without it the wider files' footers
  make every query slower, and Samples nearly twice as slow.
- **Added: a span's `name` from the `message` column.** Span statistics by
  name took 13 s, and 0.3 s with it.
- **Dropped: `loghorn.fields.stored`.** `loghorn.columns` has `fast`, taken
  from `storedRead`.
- **Attribute names re-checked** at semconv v1.46.0 and in the GenAI
  repository. None changed.

## Terms

- **Attribute:** a key of a record's normalized fields, such as
  `http.route`. loghorn stores all of them flat in `attributes` (JSON).
- **Resource attribute:** an attribute of the process that sent the record,
  stored under `otel.resource.<key>`.
- **Promoted column:** a column of the records table named after an OTel
  attribute (`record.PromotedColumns`). Today there are 9:
  `service.name`, `service.namespace`, `service.instance.id`,
  `deployment.environment.name`, `process.pid`, `otel.scope.name`,
  `span.kind`, `vcs.repository.url.full` and `vcs.ref.head.name`.
- **Standard column:** one of the 54 this RFC adds.
- **Hot table:** the `records` table in the DuckDB file, about one day.
  Older days are in Parquet archives, written by `exportParquet`.
- **Tallies:** the counts of each field path (`_fields`). Schema inference
  and the field picker read them.
- **semconv:** the OpenTelemetry semantic conventions.

## Measurements

Taken on 2026-12-30 on a clone of the author's store: 12 archives, 1.36 GB,
11,985,678 records (10,799,665 spans, 1,186,013 logs), with an empty hot
table. DuckDB 2.0.1, 18 cores, 48 GB. "Columns" is a prototype build of
loghorn with the 54 columns, over the same archives rewritten by
`exportParquet`. "All" is the final build, which adds the metadata cache and
the `name` change, over the archives that the one-time conversion wrote.
"Before" is main's build. The other numbers in this section are the
prototype's unless the text says otherwise.

### Queries

`loghorn query -tests -sql` over all time, 10.7M spans or 1.2M logs. Median
wall time, CLI start included (5 runs before, 7 after).

| query | before | columns | all |
|---|---|---|---|
| `SELECT 1` | 100 ms | 174 ms | 83 ms |
| app and environment counts (stored columns) | 343 ms | 485 ms | 302 ms |
| failing spans by test name | 417 ms | 478 ms | 303 ms |
| group by `db.operation.name` | 13,520 ms | 497 ms | 298 ms |
| same, with the average duration | 13,350 ms | 498 ms | 303 ms |
| group by `http.response.status_code` | 13,132 ms | 477 ms | 296 ms |
| `http.route` = value, count and average | 13,302 ms | 430 ms | 262 ms |
| routes with a status >= 500 | 13,572 ms | 457 ms | 289 ms |
| `db.query.text` ILIKE | 13,773 ms | 445 ms | 281 ms |
| same, through `loghorn.attr` | 1,799 ms | 1,670 ms | 1,329 ms |
| distinct traces by `server.address` | 13,384 ms | 493 ms | 313 ms |
| latest 10 rows of a route | 13,442 ms | 731 ms | 451 ms |
| group by `http.route`, one day | 1,376 ms | 462 ms | 298 ms |
| failing tests, `loghorn.test_cases` | 3,119 ms | 1,105 ms | 238 ms |
| span `name`: count, average, p95 | 13,378 ms | 10,643 ms | 321 ms |
| logs by `event.name` | 3,787 ms | 749 ms | **564 ms** |
| an attribute that is not promoted | 13,206 ms | 10,946 ms | 9,520 ms |

Every query returned the same rows from main's build and from the final one.

The page's requests (`POST /api/query`, all time, test spans):

| request | before | columns | all |
|---|---|---|---|
| Samples, latest 100 | 417 ms | **783 ms** | 426 ms |
| Samples, `db.operation.name` = value | 3,921 ms | 881 ms | 435 ms |
| Samples, `http.route` = value | 3,608 ms | 860 ms | 400 ms |
| Table by `db.operation.name`, average and p95 | 1,607 ms | 632 ms | 475 ms |
| Table by route, status >= 500, p95 | 2,383 ms | 303 ms | 157 ms |
| Table by `name`, p95 | 1,694 ms | 1,714 ms | **514 ms** |

The final build's answers equal main's but for the request's own end time.

The table by `name` misses 500 ms because of its p95. The page's percentile
is exact, so it sorts every duration: in the final build the same request
takes 166 ms without the p95 and 172 ms with an average instead.

### Where the remaining time goes

Running a query takes 10–40 ms. The rest is planning: about 200 ms to bind
and optimize the model view, whose two tables have 868 tallied fields on
this store, plus the CLI. So no query of the view gets below about 230 ms.

Logs by `event.name` misses 500 ms for that reason alone. The scan reads one
column and no JSON, but planning takes 440 ms, as it does for
`SELECT count(*) FROM logs`: the `logs` view has 609 of the 868 fields, and
each field read from JSON is a large CASE expression. No single optimizer pass
is to blame: of nine turned off one at a time, none saved more than 60 ms. A view
with only the fields that a query names would fix it, but it has to be made
again for every query, and handle `SELECT *` and the views built on it. That
is later work, for every query's sake.

### What reaches the scan

`EXPLAIN ANALYZE` through the model view:

- `GROUP BY "db.operation.name"`: the Parquet scan projects that one column.
  The plan has no `json_extract`: DuckDB drops the unused extraction.
- `WHERE "http.response.status_code" >= 500`: the comparison is a filter
  of the Parquet scan, which read 253 of 1,937 row groups.

### Storage

| layout | archives | growth |
|---|---|---|
| today | 1,360 MB | |
| 54 columns | 1,484 MB | +9.1% |
| 54 columns, `db.query.text` left NULL | 1,464 MB | +7.6% |
| 54 columns, all NULL | 1,374 MB | +1.0% |

The archives that the one-time conversion wrote have the same total, 1,484 MB.
The large test archives grew by 9–10%, the app archives by 4–5%. The gate was 25%.

### Footers, and why the cache is needed

Each Parquet file's footer has statistics per column and row group. The
12 footers grow from 10.7 MB to 24.2 MB. DuckDB parses them again each time
it binds a scan, several times per query, so every query got slower,
including those that read no new column (the "columns" results above).

With `SET GLOBAL parquet_metadata_cache = true`, the bind of
`all_test_records` drops from 116 ms to 41 ms, against 42 ms today without
the cache. serve's memory after the same three queries was 515 MB with the
cache and 617 MB without, so it costs nothing visible.

### Writing

| | before | after |
|---|---|---|
| `BenchmarkWrite`, 100,000 spans | 1.24 s | 1.68 s |
| `exportParquet` over the whole store | 85 s, 3.6 GB peak | 98 s, 4.3 GB peak |

The "before" export wrote the 54 columns as NULLs. Ingest falls from about
80,000 to 60,000 spans a second. The `BenchmarkWrite` "after" is the final
build's; the export numbers are the prototype's.

## Design

### Columns

`record.StandardColumns` is a new list: name, type (string or int) and
whether the attribute is a resource attribute. `PromotedColumns` becomes
today's 9 followed by its names. `columns` (`internal/duckstore/tables.go`)
appends them after `_test`, in list order: `VARCHAR` for a string, `BIGINT`
for an int. No attribute in the list is a float or a boolean.

Every reader and writer of whole rows uses `columnList()`: the views, the
archive of a day, merges, the import sink and `publishImport`, and
`RemoveReplaced`. They need no change of their own.

### Values

**User:** the attribute stays in `attributes`. The column holds a typed copy.
A value of the wrong type is NULL in the column, and the original stays in
the JSON.

**Proposed:** a column holds `schema.Convert(value, field)` for a field of
the column's type, NULL when that is `Bad` or `Empty`. `row()`
(`writer.go`) fills `duration_ms` the same way. Converting the JSON gives
the same value (`jsonConv` is its SQL twin), so the model's columns show
what they show today:

| column type | value | stored |
|---|---|---|
| VARCHAR | string | the string; `""` is NULL |
| VARCHAR | number, boolean, array, object | the text DuckDB gives when it extracts it (`1e5` is stored as `100000.0`) |
| BIGINT | integer, or a string that is one after trimming | the integer |
| BIGINT | anything else (`1.5`, `"abc"`, past int64) | NULL |

The first draft made an array or object NULL in a VARCHAR column. Keeping
its text matches today's view.

**Resource first (Proposed)** only for the two resource attributes,
`host.name` and `vcs.ref.head.revision`. They follow `record.Identity`, like
today's vcs columns: `otel.resource.<key>`, else `<key>`, strings only.
The other 52 read the record's own key, as their fields do today.

A column's text must be valid UTF-8 and hold what DuckDB takes, or DuckDB
refuses the whole row and the record is lost. Each new VARCHAR column is a new way
for that to happen, so `TestOddLinesAreStored` gets a case that puts odd
text in every standard attribute.

### Ingest

`row()` appends the 54 values after `_test`. `PromotedOf` and `Promoted` keep
their named fields. The conversion stays in `duckstore`, which already
imports `schema`. `appendTo` is the only appender, so
live records and imports get the columns alike. `applyFill` sets times only
and doesn't change.

### Reading

`storedRead` already reads a promoted column bare when the types match.
Changes:

- **Int columns.** Its special case for `process.pid` becomes "the column's
  type", from `StandardColumns`.
- **A type mismatch.** A field can have another type than its column: the
  user set one, or inference chose `string` because some
  `http.response.status_code` values aren't numbers. Today's promoted columns are then converted from the
  column (`readPromotedJSON`). For the 52 own-key columns,
  `storedRead` returns `readJSON` instead: the column has dropped the
  values that don't fit it, and the JSON has them all. It is slower, but
  complete. The two resource-first columns keep `readPromotedJSON`.
- **A value that doesn't fit an int column** of an int field shows as
  missing, no longer as bad: finding it again would parse the JSON of every
  row where the column is NULL.
- **A span's `name`** (string type) is read from the `message` column with
  `readColumn`. `row()` fills that column from `name` for spans. A log's
  `name` is still read from JSON.
- **`identityColumn`** and `fieldIdent` follow `PromotedColumns`, so
  `host.name` and `vcs.ref.head.revision` become fast, and a favorite may
  filter on them. As page fields they now read the resource value first, like
  `service.name`.
- **`testCaseSelect`** (`model.go`) reads `test.case.name`,
  `test.case.result.status`, `test.suite.name`, `exception.type`,
  `exception.message` and a span's name from columns.
  **A change in behaviour (Proposed):** an empty
  `test.case.result.status` no longer makes a record a test result. Today a
  log with an empty one counts, judged by its level. The column can't tell
  `""` from missing, and semconv defines only `pass` and `fail`. A span
  named after its test still counts without a status.
- **`columnsView`** leaves `n` out for promoted fields because they read the
  resource first. That must become "is read resource first", or 52 columns
  lose their counts.
- **`live.go`** reads a promoted field's raw text through a string field. With
  the mismatch rule this still gives the text as sent.

The focus (`Focus.Bound`, `ModelCond`), schema inference, the tallies and the
field picker don't change. A standard attribute has a model column only
when it is tallied, as now, so the unused ones don't widen the view.

### The Parquet metadata cache

`open` (`engine.go`) runs `SET GLOBAL parquet_metadata_cache = true` before
`harden` locks the configuration. `SET` without `GLOBAL` changes only the
writer's connection, and the read queries don't get it: a test must read
the setting on `e.DB()`. An archive's name has its generation, and a
published file is never rewritten in place, so a cached footer doesn't go stale.

### Parquet export and validation

- `exportParquet` sizes row groups and ranges from the widths of `_raw` and
  `attributes` plus `exportRowOverhead` (256 bytes). Its size query also
  adds the standard VARCHAR columns' `strlen`: `db.query.text` alone is
  often over a kilobyte. The 256 MB low-memory tests passed with the
  prototype.
- `compareRows` hashes `_raw` and `attributes` only, so a merge that lost a
  standard column would pass. **Proposed:** add a third hash over all the
  other columns. Each row is still reduced to `_id` and hashes before the
  dedup, as `CLAUDE.md` requires.
- There is no `checkStored` any more. Tests hold the columns to their JSON:
  `TestStoredReadParity` gets every standard column, and
  `TestPromotedVcsColumns` the two resource-first ones.

### The existing store

`SchemaVersion` goes from 6 to 7. `serve` then refuses a schema 6 folder
and says to delete it and import again. loghorn has no users (**User**), so the
product gets no migration.

The author's store was taken from schema 5 to 6 by a one-time program
(`cmd/loghorn-migrate-v6`, added in `38cd31a`, deleted in `67faef8`), run by
hand on a stopped store with a backup. This change does the same with
`cmd/loghorn-migrate-v7`, which is simpler: no record is rebuilt from its
line. Each archive is written again through `exportParquet`, with the columns
computed from `attributes`, under its own name and with its commit key. The
hot table is filled the same way.

- It writes a new folder and leaves the records of the old one unchanged.
- `-check` compares the two folders: the old columns by hash, and every new
  column with what Go reads from the row's `attributes`.
- On the clone it took 176 s with a peak of 6.7 GB, and the check 68 s. Every
  check passed.

The program is deleted again on this branch. Commit `5fd25c9` is the last one
that has it. To build and run it from there:

```
git worktree add --detach <dir> 5fd25c9
cd <dir>
go build ./cmd/loghorn-migrate-v7
./loghorn-migrate-v7 -from <data folder> -to <new folder>
./loghorn-migrate-v7 -check -before <data folder> -after <new folder>
```

On the author's store the first run ran out of memory while it validated the
largest archive (5.0M rows): 16 threads, each extracting the attributes from
JSON, were at the edge of DuckDB's 4 GB limit. It stopped and changed nothing.
With `threadMemory` in `internal/duckstore/resources.go` set to 512 MB (8
threads) it finished. The product's own validation reads stored columns and
peaks at about 2.4 GB on that archive, as before this change.

The first run prints the commands that put the new folder in place. `serve`
must stay stopped from before the conversion until the new folder is in place
and this branch has landed: a record written to the old folder in between is
not in the new one, and main's build before the landing refuses a schema 7
store as newer (it changes nothing). So: stop `serve`, convert, check, swap,
land, start.

The author's store is converted only when the user says so, and before the
branch lands: the author's `serve` rebuilds and restarts when main changes,
and would refuse to start on a schema 6 store.

### Help and docs

- `loghorn help query sql` ("Fast columns") names `name`, `"host.name"` and
  `"http.route"` as slow. They become fast. The text says that the standard OTel
  attributes are fast, and that `loghorn.attr(attributes, 'http.route')`
  still parses JSON.
- The same help says that a field named `"host.name"` or
  `"vcs.ref.head.revision"` is refused. Only `"loghorn.run.id"` still is.
- `docs/DECISIONS.md` gets an entry. `CLAUDE.md` gets the value rule and the
  mismatch rule, if they aren't clear from the code.

## The attribute list

"Seen" counts the records, of 12.0M, that hold the key itself; "—" is none.
Names and types were checked against the semconv registry at v1.46.0
(2026-12-14, the latest release), and the GenAI ones against
`model/gen-ai/registry.yaml` of
`open-telemetry/semantic-conventions-genai`. S is stable, D development.

### HTTP, URL, network (13)

| Column | Type | Stab. | Seen | Note |
|---|---|---|---|---|
| `http.request.method` | VARCHAR | S | 634k | filter and group HTTP spans |
| `http.response.status_code` | BIGINT | S | 629k | errors by status |
| `http.route` | VARCHAR | S | 608k | the low-cardinality endpoint name |
| `http.request.body.size` | BIGINT | D | — | large requests |
| `http.response.body.size` | BIGINT | D | 42k | large responses |
| `url.full` | VARCHAR | S | 14k | client spans' target |
| `url.path` | VARCHAR | S | 614k | server spans' path |
| `url.query` | VARCHAR | S | 12k |  |
| `url.scheme` | VARCHAR | S | 614k |  |
| `server.address` | VARCHAR | S | 9.6M | which service or database a span called |
| `server.port` | BIGINT | S | 9.6M |  |
| `client.address` | VARCHAR | S | 234k |  |
| `user_agent.original` | VARCHAR | S | 225k |  |

### Database (10)

| Column | Type | Stab. | Seen | Note |
|---|---|---|---|---|
| `db.system.name` | VARCHAR | S | 9.8M |  |
| `db.namespace` | VARCHAR | S | 9.8M |  |
| `db.collection.name` | VARCHAR | S | 7.7M |  |
| `db.operation.name` | VARCHAR | S | 9.8M |  |
| `db.query.summary` | VARCHAR | S | 9.8M | low-cardinality query name |
| `db.query.text` | VARCHAR | S | 9.8M | `ILIKE` searches |
| `db.response.status_code` | VARCHAR | S | 1.1k | a string in semconv, even for numeric codes |
| `db.response.returned_rows` | BIGINT | D | 6.4M |  |
| `db.operation.batch.size` | BIGINT | S | — |  |
| `db.stored_procedure.name` | VARCHAR | S | — |  |

### Messaging (8)

| Column | Type | Stab. | Seen | Note |
|---|---|---|---|---|
| `messaging.system.name` | VARCHAR | D | 263k |  |
| `messaging.operation.name` | VARCHAR | D | 261k |  |
| `messaging.operation.type` | VARCHAR | D | 263k |  |
| `messaging.destination.name` | VARCHAR | D | 260k |  |
| `messaging.destination.template` | VARCHAR | D | 279 |  |
| `messaging.message.id` | VARCHAR | D | 261k |  |
| `messaging.consumer.group.name` | VARCHAR | D | 50k |  |
| `messaging.batch.message_count` | BIGINT | D | 465 |  |

### RPC (3)

| Column | Type | Stab. | Seen | Note |
|---|---|---|---|---|
| `rpc.system.name` | VARCHAR | S | — |  |
| `rpc.method` | VARCHAR | S | — | the fully qualified `service/method` |
| `rpc.status_code` | VARCHAR | S | — | a string |

### Errors and code (6)

| Column | Type | Stab. | Seen | Note |
|---|---|---|---|---|
| `error.type` | VARCHAR | S | 13k |  |
| `exception.type` | VARCHAR | S | 1.3k |  |
| `exception.message` | VARCHAR | S | 434 |  |
| `code.function.name` | VARCHAR | S | 1.0k |  |
| `code.file.path` | VARCHAR | S | 212k |  |
| `code.line.number` | BIGINT | S | — |  |

### Events, users, tests (6)

| Column | Type | Stab. | Seen | Note |
|---|---|---|---|---|
| `event.name` | VARCHAR | D | 223k | see "Settled questions" |
| `user.id` | VARCHAR | D | 11k |  |
| `test.case.name` | VARCHAR | D | 11.6M |  |
| `test.case.result.status` | VARCHAR | D | 239k |  |
| `test.suite.name` | VARCHAR | D | 515k |  |
| `test.suite.run.status` | VARCHAR | D | 142 |  |

### GenAI (6)

| Column | Type | Stab. | Seen | Note |
|---|---|---|---|---|
| `gen_ai.operation.name` | VARCHAR | D | 1.2k |  |
| `gen_ai.provider.name` | VARCHAR | D | 2.2k |  |
| `gen_ai.request.model` | VARCHAR | D | 606 |  |
| `gen_ai.response.model` | VARCHAR | D | 606 |  |
| `gen_ai.usage.input_tokens` | BIGINT | D | 606 |  |
| `gen_ai.usage.output_tokens` | BIGINT | D | 606 |  |

### Resource (2), resource value first

| Column | Type | Stab. | Seen |
|---|---|---|---|
| `host.name` | VARCHAR | D | in the resource |
| `vcs.ref.head.revision` | VARCHAR | release candidate | in the resource |

Both are identity columns of the model already, read from JSON today.

**Total: 54 new columns, 63 promoted columns with today's 9.**

### Left out on purpose

- `exception.stacktrace`: large, and nobody filters on it by equality.
- `http.request.header.*`, `http.response.header.*`: open-ended names.
- `code.column.number`: rarely sent and rarely filtered.
- Older names (`enduser.id`, `http.method`, `db.statement`, …), uncommon and
  vendor attributes: #34. Not mapped in this step (**User**).
- App-specific keys: never in a fixed list.

## Trade-offs

- **Hot table and archives, or archives only.** Both (**User**): one layout,
  one read path, and a filter that goes through the union as one expression.
- **Keep or strip the JSON copy.** Keep (**User**). Stripping would save
  at most the 9%, and every reader of `attributes` would have to
  merge the columns back in.
- **Wrong-type values.** NULL in the column, the original in the JSON
  (**User**), read back through the mismatch rule.
- **`db.query.text`.** Keep it (**Proposed**): it costs 1.5 points of the
  growth, and its search goes from 13.8 s to 0.3 s.
- **RPC and unused columns.** Keep all 54 (**Proposed**). 54 empty columns
  cost 1% together, and adding a column later costs a new schema version.
- **Costs that stay:** writing a span takes about 35% longer, and a semconv rename of
  a development name needs a new schema version. The JSON copy means a rename
  loses nothing.

## Alternatives considered

- **Every attribute in per-file columns.** The fastest layout for any
  attribute, but each file then has its own columns, so readers need two
  forms, and writing cost 15 times more in an experiment. It can build on
  this step.
- **DuckDB `VARIANT`** (branch `duckdb-variant-spike`): fast only for some
  SQL shapes, 3 times slower to write, and DuckDB 2.0.1 can't read a
  Parquet VARIANT selectively. duckdb-go can't append or scan it.
- **Embedded ClickHouse** (branch `chdb-spike`): no Windows build, a 358 MB
  library and a second SQL dialect, and no faster than typed columns.
- **Status quo:** 13 s per query on this store, growing with it.

## Settled questions

1. **RPC status code:** `rpc.status_code` (string, stable) at the v1.46.0
   tag. `rpc.response.status_code` is deprecated and renamed to it.
2. **GenAI names:** all six are in the GenAI repository's registry, with
   these types. The main registry marks them deprecated only because they moved there.
3. **`event.name`:** keep the name (**Proposed**). It is deprecated as an
   attribute, but the OTLP receiver writes the LogRecord's `EventName` to
   that key, so column and field stay the same.
4. **`user.id`:** keep, without mapping `enduser.id` (**User**: no mapping
   in this step). 11,000 records now have it.
5. **The wrong-type rule:** `schema.Convert`.
6. **Does DuckDB drop the unused JSON extraction?** Yes, through the model view.
7. **`loghorn.fields.stored`:** not needed.

No question is open. Running the conversion on the author's store waits for
the user.

## Later work

1. **The wide model view.** Planning is now most of every query's time.
   Binding only the fields a query names would help all of them.
2. **Per-file columns** for the attributes that aren't standard.
3. **Older and uncommon names** (#34).
4. **Stop storing promoted attributes twice.**

## Implementation outline

1. **The columns, written and read.** `StandardColumns`, `columns`, `row()`,
   `SchemaVersion` 7, `storedRead` (int columns, the mismatch rule, a span's
   `name`), `columnsView`. Tests: `TestStoredReadParity` over every column,
   `TestOddLinesAreStored`, and a pushdown test that a filter on a standard
   column reaches the Parquet scan.
2. **The metadata cache, export and validation.** The global setting with its
   test, `exportParquet`'s width, `compareRows`' third hash.
3. **The test views and identity columns.** `testCaseSelect`, and the tests that
   expect `host.name` to have no field column.
4. **Help and docs.**
5. **The one-time conversion** and its check, run on a clone of the
   store. Then the queries above are run again through the real build and
   compared with these numbers. The conversion is then deleted.
