# Imports archive at once — design

**Date:** 2026-12-20 · **Status:** draft, for the user's review ·
**Follows:** `2026-12-16-import-command-design.md` (`loghorn import`, being
built on branch `import-cmd`); this spec starts from that branch's code.

## Why

A stored import is a large, finished batch. One build's CI telemetry is
about 212 MB of JSON across ~2,000 files, and 14 MB once it is in an
archive's Parquet. Today (on `import-cmd`) an import's rows go through
`AddWait` into the hot table and stay there until the day closes, so 20
builds in a day hold ~4 GB of JSON's worth of rows in `loghorn.duckdb`, and
the file keeps its high-water size after the midnight archive deletes them.
Nothing will ever be added to an imported job, so there is no reason to keep
its rows hot: they can go to Parquet as soon as they are stored.

Separately, an import can make serve **lose live records**, which this spec
also fixes (Part 1).

## Goals

- An import's rows leave the hot table within seconds of being stored, for
  Parquet files in `duckdb-archive/`, so `loghorn.duckdb` grows by at most
  one batch (below) however many imports a day brings.
- No live record is skipped, and no live `Store.Add` blocks, because an import is running.
- Every existing invariant holds without new code to keep it: `_instances`,
  tallies, the test relabel, dedup of imported jobs, the commit journal and
  its recovery, expiry and the cap.

## Non-goals

- Reading OTLP JSON Lines artifacts, the GitHub action and the slim
  receiver: a second spec (CI capture).
- Storing metrics (they stay discarded).
- `-temp` imports: their store is in memory and has no archive; unchanged.
- Changing what an `_id`'s day means (below).

## Anti-goals

- Live records skipped or delayed past the queue because of an import.
- Rows lost or stored twice if serve crashes mid-import or mid-commit.
- A day ending with dozens of archive files that never merge.

## What the code does today (the facts this design rests on)

1. **An `_id` carries its arrival day**, not its record's time:
   `r.Seq = day<<32 + n`, with `day` the local date on arrival
   (`internal/store/store.go`, `Add` / `add`, D-011's storage design). Every
   row of an import done today is on today's day number, whatever days its
   timestamps cover. Archive files are grouped by that day; a query's time
   cut still prunes, by each row group's `_ts` min/max. Consequence, kept on
   purpose: an old run imported with `-gh-since` is kept `keep-days` from the
   day it was imported.
2. **One writer queue for everything**, bounded by `MaxQueue` (200,000,
   `internal/duckstore/engine.go`). `Engine.Add` skips a record when the
   queue is full (lost, one "writer is behind" warning); `Engine.AddWait`
   waits for room. But `Store.add` (`internal/store/store.go`) numbers,
   times and hands each record to the engine **while holding `s.mu`**, so
   that records reach the writer in id order and in order with `SetTime`.
   An import's `AddWait` that waits for room therefore waits holding `s.mu`,
   and every live `Store.Add` (a running process's recorder, an OTLP
   request) blocks behind it on the mutex. Live records are mostly
   *delayed*, not dropped, but a blocked OTLP request can time out in the
   sender's SDK, which then drops the batch: data lost on the far side.
   When the writer frees room, live and import race for `s.mu`, and a live
   record that wins into a full queue is skipped.
3. **`writeTx`** (`internal/duckstore/writer.go`) stores a batch's rows, its
   tallies, its `_instances` rows and the test relabel in one transaction,
   using the writer's indexer (writer state, touched only by the writer
   goroutine).
4. **`commit(out, replaces, hotLo, hotHi)`** (`internal/duckstore/commit.go`)
   writes files as `.tmp`, checks they hold exactly their sources' rows,
   journals, renames, then under `schemaMu` swaps the listing, deletes the
   hot rows `hotLo <= _id < hotHi` and rebuilds the views. A crash anywhere
   is finished or undone by `recoverCommits`.
5. **At midnight `archiveDay`** (`internal/duckstore/archive.go`) exports the
   closed day's hot rows together with *every* current single-day file of
   that day, of either tag, into one `.app.` and one `.test.` file that
   replace them. So any number of single-day files for a day collapse into
   one per tag when the day closes, rewritten once.
6. **The cap evicts test files first** (`capVictim`, `cap.go`), oldest first,
   keeping the newest; imports therefore never push out app data, only
   shorten how far back test data reaches.
7. **`MaxSeq(day)`** reads `all_records` (hot and archive), so numbering
   after a restart continues past ids already in Parquet.

## Approaches considered

- **A. Archive right after storing (chosen by the user).** The import stores
  its rows through the writer as today; once a batch of them is committed, a
  commit exports exactly those rows to Parquet and deletes them from the hot
  table. Every invariant in fact 3 holds because nothing about the write
  changes. Cost: the rows are compressed twice (DuckDB's native format, then
  Parquet), a few seconds of CPU per build, and the writer is held for the
  export (about 2–3 s per 212 MB build at zstd 9, from `export.go`'s measured
  3.5 s per 280 MB), which the queue absorbs as it absorbs the midnight
  archive today.
- **B. Write the rows straight to Parquet.** No hot table at all. Rejected:
  `_instances` comes from the writer's indexer, so the rows would still pass
  through the writer, and the side tables would be updated outside the
  transaction that publishes the file, needing their own recovery.
- **C. One file per day, rewritten at each import.** Rejected: the 20th
  import rewrites the 19 before it (quadratic), and fact 5 already merges a
  day's files once, at midnight.

## Part 1 — live records keep room in the queue

A waiting producer must never wait while holding `s.mu`, and must leave
room in the queue for live records. Both without giving up fact 2's
ordering rule (numbering and the hand-off to the engine stay together
under `s.mu`): **the wait moves before the lock, as a reservation.**

- **`Engine.Reserve()`** (new) blocks, holding only `e.mu` through its
  `cond.Wait`, until `len(e.queue) + e.reserved < e.maxQueue/2`, then
  increments `e.reserved`.
- **`Engine.AddReserved(r)`** (new) appends without waiting and decrements
  `e.reserved`. It never skips.
- **`Store.add` with `wait`**: calls `s.e.Reserve()` *before* `s.mu.Lock()`,
  then numbers, times and calls `AddReserved` under `s.mu` as today. A
  reservation is taken per record; if `add` returns early without a put, it
  releases it (`Engine.Unreserve`).
- `Engine.Add` (live) is unchanged: it skips only at `maxQueue`. Waiting
  producers stop at half, so live records always have at least
  `maxQueue/2` (100,000) slots, less the reservations in flight (one per
  concurrent waiting producer).
- `Engine.AddWait` stays for callers outside `Store` (if any; else it
  becomes `Reserve` + `AddReserved`).
- Every `Store.AddWait` caller is affected (imports, spool adoption,
  replays, the text upgrade); each only gets slower to fill the queue,
  never loses records.
- **Tests:** (1) with a small `SetMaxQueue` and a blocked writer, producers
  saturating `Store.AddWait` leave live `Store.Add` calls *returning
  without blocking* and queued, not skipped, until live records alone fill
  the other half; (2) ids still reach the writer in order and `SetTime`
  still lands after the records it times (the existing ordering tests,
  run with a saturating producer alongside).

Part 1 is independent of Part 2 and protects the import on `import-cmd`
as built; it should land first, as its own change.

## Part 2 — an import's rows are archived as soon as they are stored

### Ids: an import numbers its rows in reserved blocks

So that "this import's rows" is a short list of `_id` ranges with no live
row inside them, an import's records are numbered from blocks of ids
reserved for it, not from the shared counter one record at a time.

- **`Store.NewImport() *Import`** (new, `internal/store`). `Import.AddWait(r,
  received)` is `Store.AddWait` (Part 1's reservation, then the hand-off
  under `s.mu`) except for two things:
  - **Numbering:** under `s.mu` it takes the next id from its current
    block, and when the block is used up (or `s.liveDay` has moved on)
    reserves a new one by advancing `s.seq[day]` by
    **`importBlock` = 65,536** ids at once. The unused end of a block is a
    gap in the day's ids; nothing reuses it.
  - **Its own time state.** The `Import` keeps its own `last` and `pending`
    in place of the store's `s.last` / `s.pending`. Shared, an import with
    `-gh-since` would time live untimed records with months-old times
    (`SetTime(s.pending, …)`) and give imported records live times; that
    already happens on `import-cmd` and this fixes it. An imported record
    with no time takes `received` (serve passes `Now()`), else the import's
    previous time; records still untimed when the import closes stay so,
    which leaves them hot (below) until midnight.
- `Import.Ranges() [][2]int64` gives its blocks' `[lo, hi)` ranges, cut at
  the last id actually used; `Import.Close()` ends it.
- The recorder (`recorder.Options`) and `handleImport`'s span path use the
  import's `AddWait` in place of `Store.AddWait`. One `Import` per request.
- Ranges cross a day only where a new block was reserved after midnight,
  so each range is within one day.

**Builder must check:** nothing assumes a day's ids are dense or that a
later arrival has a larger id. `MaxSeq` takes the max and `exportBounds`
sorts by `_time, _id`: fine. No Go code finds new rows by "`_id` above the
last one seen" (checked); the web UI's JavaScript (`internal/web/static/`)
has not been checked for such a cursor and must be.

### The archive step

**`Engine.ArchiveImported(ranges [][2]int64) error`** (new, writer side,
takes `wmu`). For each day the ranges touch, it builds the source

```sql
SELECT <columns> FROM <hot> WHERE (<ranges predicate>) AND _time IS NOT NULL
```

and commits one `records-<day>.<tag>.g<gen>.parquet` per tag with rows
(`_test IS NOT TRUE` → app, `_test` → test, as `archiveDay` splits them),
**replacing nothing**: earlier files of the day stay, and fact 5 collapses
them at midnight.

- `commit`'s hot deletion takes a predicate instead of `hotLo, hotHi`:
  `commit(out, replaces, hotWhere string)`, with `""` for none; existing
  callers pass `_id >= lo AND _id < hi`. The rule in `writeCommit` stands:
  the sources must select every row the predicate deletes, each once — here
  both use the same predicate.
- **Rows without a time stay hot.** A record stored with no time waits for
  the next real time (D-023, `SetTime` / `applyFill`, which updates hot rows
  only); archiving it first would freeze it untimed. Imported records nearly
  always carry their own times, so this leaves little behind, and midnight
  archives it.
- A range whose rows are all gone already (the midnight archive took its
  day first) yields no file; nothing fails.

### When the archive step runs

Per request would make one file per GitHub job (thousands for a window of
runs); per whole import is unknown to serve, which sees one request per job
or file. So serve batches:

- serve keeps the ranges of finished import requests not yet archived, and
  their `_raw` bytes (counted as the import goes).
- At the end of an import request, if those bytes reach
  **`importArchiveBytes` = 64 MiB**, it calls `ArchiveImported` with all of
  them.
- Otherwise, **30 s** after the last import request ended with none still
  running, it archives what is pending.
- On a failure, the ranges stay pending and are tried at the next trigger;
  the rows are safe in the hot table meanwhile, and midnight archives them
  if nothing else does. A restart forgets pending ranges: midnight archives
  those rows too.
- Where the trigger lives (serve, store or engine) is the builder's call;
  `ArchiveImported` is the only new engine entry point.

So a 212 MB build makes about four files and the DuckDB file grows by about
one batch; a day of 20 builds has ~80 small files until midnight makes them
one per tag.

### What stays as it is

- `_instances`, tallies and the relabel: written by `writeTx`, untouched.
  Their `first_id` / `last_id` still name the rows wherever they live.
- Dedup of imported jobs (`/api/sql` over `spans`): the views read the
  archive, and `ArchiveImported` returns only after `rebuildViews`.
- Expiry, the cap and the merge: they see ordinary single-day files, and
  **still run only from `archive()`** (midnight and open), never from
  `ArchiveImported`. Run there, the cap (`capVictim` keeps only the newest
  test file) would evict today's earlier import files before midnight
  collapses them, and their `_instances` rows with them
  (`dropInstances`), so `import`'s dedup would store those jobs again. The
  price: the archive can sit over its cap until midnight by one day's
  imports (~280 MB on a 20-build day).
- The `-temp` path.

### Read cost of today's files (measure, then decide)

`archiveSelects` reads every file whose day still has hot rows behind
`_id NOT IN (<all hot ids>)`, so nothing is read twice after a crash
between a commit's view swap and its hot delete. Today always has live hot
rows, so every import file of today (~80 on a 20-build day) takes that
anti-join on every query, `import`'s dedup over `spans` and the web view
included. Until now this was rare (late rows, crashes).

The plan's first Part 2 task measures it: 80 files of ~3.5 MB beside
200,000 hot rows, timing the dedup query and a web-view page query with and
without the filter. If the filter adds more than **50 ms** to either, a
task narrows it per file to the hot ids inside that file's own `_id`
range (`_id NOT IN (SELECT _id FROM hot WHERE _id BETWEEN <file min> AND
<file max>)`, the bounds read from the file's Parquet statistics at load).
Under 50 ms, the measurement is recorded and nothing changes.

## Known limitations

- **A late test mark misses archived rows.** `relabel` updates hot rows
  only. If a process is first marked a test after its rows were archived,
  those rows keep `_test` false. This already happens to rows archived at
  midnight; reserved blocks keep live rows out of import files, so it can
  only affect an imported process whose mark arrives in a later request, a
  case the import design avoids by tagging a whole job up front
  (`-tests`, GitHub records marked as tests).
- Ids gain gaps (the unused end of each block).

## Done when

- Part 1's tests, plus: an import saturating the queue on a running serve
  while a live run writes leaves `skipped` at 0.
- Importing the same 212 MB build five times on one day: `loghorn.duckdb`
  ends no more than one batch (~64 MiB of `_raw`) larger than it started;
  `duckdb-archive/` holds the test rows in about 14 MB per import; queries,
  the web view and `import`'s dedup (the second to fifth imports skip every
  job) behave as with hot rows.
- After the day is archived, that day has one `.test.` file.
- A crash at each `stopCommitAfter` point during `ArchiveImported` loses no
  row and duplicates none on the next open (as the commit tests do today).
- New decisions recorded in `docs/DECISIONS.md` (D-049 on, after
  `import-cmd`'s D-043..D-048): AddWait leaves half the queue to live
  records; imports archive at once in reserved id blocks.

## Claude's calls (for the user to check)

1. Part 1 keeps the ordering rule and moves the wait before `s.mu` as a
   reservation, rather than relaxing the order (found by the builder check:
   the first draft's fix, a lower wait bound inside `Engine.add`, would
   have kept producers waiting under `s.mu` longer).
2. An `Import` keeps its own `last` / `pending` time state.
3. The cap and expiry stay at midnight; the archive may be over its cap by
   a day's imports until then.
4. The per-file read filter is measured first and narrowed only past
   50 ms.
5. `importBlock` 65,536, `importArchiveBytes` 64 MiB, 30 s idle.

## Left to the builder

- Where the batching trigger lives, and its tests' clock.
- The exact shape of the ranges predicate (a few `OR`ed `BETWEEN`s is
  expected; there are few blocks per batch).
- Whether `importBlock`, `importArchiveBytes` and the 30 s idle become
  settings; constants are fine for now.
