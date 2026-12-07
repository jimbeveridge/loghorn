# Archive retention: no text logs, per-producer files, merge, disk cap

Status: approved 2026-12-05 (approved in advance by the user; decisions below
were settled in conversation).

## Problem

- serve keeps only 3 days (`store.KeepDays`, `logfile.keepDays`). We want 60.
- Every closed day becomes one Parquet file. A quiet day makes a tiny file
  (150 KB seen); 60 of them cost a footer read and a schema bind each, every
  time the view is built and every scan.
- One producer can write 100× more than the rest (tests, load generators,
  error loops). Its data is the least valuable per byte, and a plain age or
  size limit would delete the valuable quiet history first.
- serve also writes every record as text (`loghorn.log`,
  `loghorn.traces.jsonl`) beside the store. That doubles writes, costs ~10× the
  Parquet's disk, and forces the store's "rebuild from text" machinery, which
  can't coexist with text kept shorter than the archive.

## Decisions

1. **serve stops writing text logs.** DuckDB (its WAL) and the Parquet
   archive are the only store. The incoming spool (`internal/incoming`, run's
   text while serve is down) and `loghorn open` on user files stay.
2. **Retention is age plus a disk cap**, both in `[serve]`:
   `keep-days` (default 60) and `archive-cap` (default `"10GiB"`; `"0"` = no
   cap). The cap covers the Parquet archive only.
3. **A day's export splits by producer.** A producer is
   `(_app_key, "service.name")`, a NULL service counting as `""`. A
   producer-day with at least `HeavyRows` rows (default 1,000,000, about 8
   DuckDB row groups) gets its own file; the rest of the day shares one file.
4. **Small shared files are merged** into files spanning at most 7 days
   (fixed buckets: `day / 7`), up to `MergeBytes` (default 128 MiB). Producer
   files are never merged.
5. **Eviction under the cap deletes whole files, never rewrites them**:
   repeatedly the oldest producer file of the producer holding the most
   producer-file bytes, never a producer's newest file; if no producer file
   is evictable, the oldest shared file except the newest. Over the cap with
   nothing evictable: warn once.
6. **No row is ever read twice or lost** across export, re-export, merge,
   eviction or a crash in any of them (see Commits).

## Part 1: remove serve's text logs

- `serve.Start` no longer opens `logfile.Open`/`Companion` on the data
  folder. It still takes the folder's lock and refuses a folder inside
  loghorn's source tree, and still writes the folder's self-ignoring
  `.gitignore`: add `logfile.LockDir(dir string) (release func() error, err
  error)` doing exactly what `Open` does before it opens a file (source-tree
  check, `MkdirAll` 0700, `.gitignore`, lock), and use it in serve.
  `*logfile.LockedError` stays serve's "already running" error.
- `logSink`/`spanSink` and the router/tag/adopt paths add to the store only.
  Comments that say "loghorn.log keeps it" are rewritten.
- `store.Open` drops the text import and the import mark:
  `importText`, `dayText`, `textBytes`, `clearFiles`, `archived`,
  `duckstore.ImportedFile`, `Imported`, `TakeImported`, `MarkComplete`,
  `ClearStale` and `Engine.complete` go. Every open runs `duckstore.Migrate`
  (a no-op on current files), then `OpenFiles`, `Archive`,
  `ensureInstances`, `ready`.
- **Upgrade, once:** if the data folder still has text logs
  (`loghorn.log`, `loghorn-*.log`, `loghorn.traces.jsonl`,
  `loghorn-*.traces.jsonl`):
  - marked imported: the store has them; delete the text files.
  - not marked: run the old path one last time, then delete the text
    files. As built, it keeps the archive days the text no longer holds
    (the text keeps 3 days, the archive up to keep-days): Migrate, archive
    the closed days, remove the DuckDB file and only the archives of the
    days the text holds, import those days, mark. The DuckDB file's
    `_fields` tallies of the older days go with it.
  Keep this upgrade code in one file (`internal/store/upgrade_text.go`) with a
  comment that it can go after one release. It is the only remaining user of
  the text importer in `store`.
- **Skipped records are lost.** Past the queue bound a live record is still
  skipped, now counted as lost: the warnings in `engine.go`/`closeFiles` say
  "lost" and no longer mention importing from text. A spooled run being
  adopted is not live: its records wait for room (`Store.AddWait`), since
  its folder is deleted once adopted.
- **DuckDB can't open** (not a schema failure): serve keeps records in memory
  for this session, with no preload (`preload` goes), and says so. It adopts
  no spooled run then: the folders stay for the next serve.
- `store.KeepDays` goes; `logfile.keepDays` (3) stays and now governs only
  spool folders' own files.
- README: the data-folder paragraph loses the text files and gains
  `keep-days`/`archive-cap`. `docs/DECISIONS.md` gets an entry.
  CLAUDE.md's startup notes lose "may import the text files first".

## Part 2: file names and commits

### Names

Every archive is immutable once published. Names:

```
records-<first>.parquet                        legacy: shared, one day, gen 0
records-<first>[_<last>][.<producer>].g<gen>.parquet
```

- `<first>`/`<last>`: `YYYY-MM-DD`; `_<last>` only when the file spans days
  (merged).
- `<producer>`: 12 lowercase hex of SHA-256 of `app_key + "\x00" + service`;
  absent for shared files. The file's kv metadata `loghorn.producer` holds
  `{"app":…,"service":…}` (service `""` for none).
- `<gen>`: decimal, unique: one more than the largest gen in the folder at
  the commit. A new file never takes an existing name.

`archiveFile` becomes
`{first, last int; producer string; gen int; path string; bytes int64}`.
`listArchives` parses both forms and skips anything else, as now.

### Commits

Every change to the archive is a **commit**: a set N of new files (maybe
empty) that replaces a set R of existing files (maybe empty) and, for an
export, the day's hot rows. Each file in N carries kv metadata
`loghorn.commit` = `{"gen":g,"files":[N names],"replaces":[R names]}`, as
provenance only: recovery reads the journal below, and nothing else reads
the kv except Migrate, which copies it when it rewrites a file.

The commit's **journal** `duckdb-archive/commit-<gen>.json` holds the same
meta plus `Published`. It is written (tmp, rename) before step 2, rewritten
with `Published` true once every file of N is renamed, and removed after
step 4 only when every file of R is gone and the dir fsync succeeded.

The writer, holding `wmu`:

1. Writes each file of N as `<name>.tmp`, validates it (below), fsyncs it.
2. Renames every `.tmp` to its name; fsyncs the archive dir.
3. Under `schemaMu`: removes R from `arch.files`, adds N, deletes the hot
   rows (export only), rebuilds the views.
4. Deletes R's files; fsyncs the dir.

Readers only see the archive through the views, which change only in step 3,
so a query sees either R (+ hot rows) or N, never both.

**Recovery** (`recoverCommits`, at open): `.tmp` files are removed, as
now. Then each journal left behind:

- **unpublished** (not every file of N was renamed) and a member of N
  missing: the commit is undone: its present members are deleted. R is
  still whole, because R is deleted only after every member of N is
  published.
- **published**, or unpublished with every member of N present: the
  commit is finished: its `replaces` files that still exist are deleted.

Then the journal is removed (kept when a delete fails; an unreadable
journal fails the open, with its path, rather than guess). Completeness is
never judged from which files exist: a file of a complete commit can later
be replaced by a merge or evicted by the cap.

Then the hot overlap rule applies as today: archive rows whose `_id` is
still in a hot table are left out of the view (`archiveSelects`), and the
next export of that day replaces them.

**Dedup guard.** Every export and merge source selects one row per `_id`
(`QUALIFY row_number() OVER (PARTITION BY _id ORDER BY _id) = 1`; any copy
will do, as rows with one `_id` are one record). Validation then checks, per
output set: the outputs together have exactly the source's count, min, max
and sum of `_id` and xor-hash of `_raw` and attributes (`compareRows`), and
`count(*) = count(DISTINCT _id)`. A failed check publishes nothing; the
day stays hot (export) or the inputs stay (merge), with a warning, retried
next time.

### Superseded files

Recovery needs the journals. If one is lost, or an old archive is copied
back by hand under its name, files whose rows a later commit already holds
would be read again. `markSuperseded` finds them from names alone (legacy =
gen 0), right after recovery in `listArchives`. A file is **superseded**
when:

1. it covers one day D and another single-day file of D (shared or
   producer) has a higher gen: every export of D replaces all of D's
   single-day files;
2. it is a shared single-day file of D and a merged file covering D has a
   higher gen: the merge consumed it (late rows exported after the merge
   have a higher gen and stay current);
3. it is a merged file and an overlapping merged file has a higher gen.

Rules 2 and 3 rely on the merge never leaving out a current shared file
whose days overlap its range (Part 3). Producer files are never merged, so
only rule 1 applies to them: a producer file restored for a merged day with
no other single-day file left is read (names can't tell it apart from a
current one).

A superseded file is never read: not by `all_records` (`archiveSelects`),
an export's source or R, a merge, Migrate's tally rebuild, or
`ArchiveUsage().Producers`. It isn't deleted at open: expiry deletes it as
any file (it never outlives the file that supersedes it), and the cap counts
its bytes and evicts superseded files first, oldest first. Serve's log gets
one warning at open (`ignoring N superseded files (a lost commit journal or
a hand edit), e.g. …`). When a file is superseded that wasn't at the last
open (the names are kept in `_meta`), the run index loses its stamp, so
`EnsureInstances` rebuilds it from the files that are read.

### Export (`archiveDay`, per closed day)

Source: the day's hot rows, plus the rows of the day's existing
**single-day** files (shared or producer) whose `_id` is not hot. Those
files are R. Merged files are never in R: late rows for a merged day go into
new single-day files, and the next merge folds them in (rows are disjoint:
merged files hold no hot ids, by the overlap rule).

Split: `SELECT _app_key, coalesce("service.name", '') , count(*) … GROUP
BY 1, 2`. Producers with `count >= HeavyRows` each get a file; the rest one
shared file (none if no rows remain). One commit.

### Expiry

A file is deleted (a commit with N empty) when `last < today − keep-days`.
A merged file straddling the cutoff stays; the archive selects add
`WHERE _id >= cutoff << 32` whenever any listed file has `first < cutoff`.
`expireArchives` keeps deleting `_fields` and `_instances` rows by day as now.

## Part 3: merge

After export and expiry, in `archive()`:

- Candidates: shared files (no producer) with no hot rows in any of their
  days (`hotDays`), whose `last < today − 1` (yesterday's file stays alone,
  so late rows rarely hit a merged day).
- Group by bucket `first / 7` (all of a file's days are in one bucket: a
  merged file never crosses a bucket, and a single-day file trivially
  doesn't). For each bucket with 2+ candidates: merge them, oldest first,
  while the running total of `bytes` stays ≤ `MergeBytes`; a group of 1
  is left alone. Files whose days overlap (a merged file and late rows for
  one of its days) join a group together or not at all (not when together
  they exceed `MergeBytes`), and a group never reaches past a shared file
  that isn't a candidate (hot or yesterday's), so a merged file's range
  holds no current shared file it didn't consume (see Superseded files).
- Output: one file `records-<first>_<last>.g<gen>.parquet` (or without
  `_<last>` if one day), in `(_time, _id)` order (`exportParquet`, as every
  archive is written), deduped and validated as above,
  committed with R = the group.

## Part 4: the cap

After merge, in `archive()`, if `ArchiveCap > 0` and the archive's total
`bytes` > cap:

- Per producer: its producer files, oldest first; its newest is protected.
- Loop: pick the producer with the most producer-file bytes that still has
  an unprotected file; evict its oldest (commit, N empty). Ties: by producer
  key (the name's 12 hex), which is deterministic.
- No producer file evictable: evict the oldest shared file that is not the
  newest shared file.
- Nothing evictable and still over: `warnOnce` "archive is N over its cap;
  raise [serve] archive-cap".
- An evicted producer file also deletes that producer's `_instances` rows
  with `app_key = app`, `service IS NOT DISTINCT FROM nullif(service, '')`
  `first_id >= first << 32` and `last_id < (last + 1) << 32` (a row reaching an
  earlier day stays: its earlier records may be in a kept shared file). `_fields` tallies stay (they are per app
  and source, not per service; a field may stay listed with no rows left).
- Each eviction logs once per producer per day on serve's log:
  `loghorn: archive over its cap: dropped <app>/<service> <day>`.

### Reporting

`Engine.ArchiveUsage() Usage`:

```go
type Usage struct {
    Bytes, Cap int64
    KeepDays   int
    Producers  []ProducerUsage // producer files only, most bytes first
}
type ProducerUsage struct {
    App, Service string
    Bytes        int64
    Oldest       int  // day number of its oldest file
    Capped       bool // a file of it was evicted by the cap since serve started
}
```

serve answers `GET /api/storage` with it as JSON; `loghorn status` prints
`storage: 2.1 GiB of 10 GiB, 60 days` and one line per capped producer:
`  <app>/<service>: since 2026-12-03 (cap)`.

## Config

`[serve]` in the user-level file (`config.ServeConfig`):

```toml
[serve]
keep-days   = 60        # 1–3650; 0 = default
archive-cap = "10GiB"   # bytes with optional KiB/MiB/GiB/TiB suffix; "0" = no cap
```

Validated in `Config.validate`. `serve.Options.Config.Serve` carries them to
`store.Options` (`KeepDays int`, `ArchiveCap int64`), then to
`duckstore.FileOptions{KeepDays, ArchiveCap, HeavyRows, MergeBytes}`
(`HeavyRows`/`MergeBytes` 0 = default; tests set them small).

## Testing

- Commits: a hook that stops a commit after step 2 (published, nothing
  replaced) and after step 3; reopen; the view's count, `_id` sum and xor
  hash equal the source's. Same for an incomplete step 2 (one of N renamed).
- Export split with `HeavyRows` small: one heavy and two light producers make
  two files; re-export with late rows replaces both, counts exact.
- Merge: 7 small days make one file; 8 days across a bucket make two; a day
  with hot rows is skipped; a merged day getting late rows gets a single-day
  file and the next merge folds it in, no duplicates.
- Expiry: a merged file straddling the cutoff hides the expired days.
- Cap: two producers, one 10× heavier: eviction takes only the heavy one's
  oldest days, never its newest; shared files fall back by age; the warning
  when nothing is evictable.
- Upgrade: a folder with text logs, marked and unmarked.
- All existing tests that wrote or read the data folder's text logs move to
  the store.

## Out of scope / later

- Leaving producer files out of `read_parquet` by focus (they carry the
  producer in their name).
- Exporting a day in parts (hourly or by size) for very high volume.
- Backpressure on OTLP instead of dropping past the queue bound.
- Per-producer `keep` overrides.
