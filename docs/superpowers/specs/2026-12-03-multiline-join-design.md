# Multi-line joining and record context — design

Date: 2026-12-03. Status: draft, awaiting Jim's approval.

## Intent

A user searches the web view's text for a crash and finds the `panic:` or
`Traceback` line, but the rest of the stack trace is in separate records
that the search didn't match, and there is no way to see them from the hit.
Two features fix that, and both ship now:

- **A. Join stack traces at ingest.** Java, Python, Go and Node stack traces
  printed as plain text become one record whose message is the whole trace.
  A search hit is the whole trace; the multiline visualizer (b412968) shows
  its first line with "+N lines" and the detail shows all of it with Copy.
  `-filter` prints and `-notify` alerts on the whole trace, not the lines
  that happen to say "panic" (ROADMAP "Multi-line grouping").
- **B. Context in a record's detail.** Expanding any log record shows the
  records just before and after it from the same run, ignoring the current
  filters, with buttons to load more (ROADMAP "Surrounding context"). It
  covers what A's rules don't recognise: any multi-line output, and logs
  around an error.

## Goals, non-goals, anti-goals

Goals
- Recognised traces become one record on every ingest path that frames
  plain text: `run` (both streams), `open` of a file, stdin or a GitHub job,
  and a replay of loghorn's stored log files.
- A trace's lines reach the terminal unchanged and on time; only recording
  waits for the trace to end.
- Context works today for every stored log record (JSON and YAML logs are
  stored now), and for plain text once schema v2 stores it.

Non-goals
- Storing plain-text lines as records. Schema v2
  (`docs/superpowers/specs/2026-12-03-schema-v2-favorites-design.md`, the
  loghorn-8c session) owns that: it rewrites `record.Normalize` so a non-JSON
  line becomes a log record with `message` = its text. This work must not
  change `record.Normalize` or the records table's columns. Until v2 lands,
  A changes `-filter`, alerts and the log file, and B shows JSON/YAML logs.
- Joining inside JSON or YAML records, or stack traces embedded in a JSON
  field (they are already one record).
- Other languages (Ruby, .NET, Rust, C++ sanitizers). The rules are a table
  that can grow later.
- Context for spans (the trace view already covers them).

Anti-goals (a failure even if the feature works)
- A rule swallows an ordinary line that follows a trace, so a search for
  that line finds it buried in a trace, or `-filter` hides it.
- Terminal output of the wrapped command is delayed or altered.
- A replay of the stored log file gives different records from what was
  stored live, beyond the documented edge cases below.
- Undoing the multi-line JSON framing and compaction work (4072334,
  0875d1c, 90240cd, 756c00f): JSON array and YAML framing are untouched.

## Constraints found in the code

- **Pipeline.** `ingest.Records` frames a stream: JSON array, YAML
  documents, or one record per line (`FormatText`). `wrap.output.emit`
  strips ANSI and calls `recorder.Recorder.Line`, which writes the record to
  the sink (log file, or serve via `otlp.RunLine`), parses it with
  `adapter.Parser.ParseLine`, sets `Important` (`engine.IsImportant`:
  severity ≥ error, HTTP ≥ 500, or `panic|fatal|exception|traceback` in the
  message) and stores it if `record.Normalize` accepts it. Plain text is
  rejected there today.
- **On disk, one record per line.** `ingest.CompactRecord` (used by
  `cmd_run.go` and `internal/serve/serve.go` before `logs.Write`) collapses
  a multi-line record that isn't JSON and doesn't begin `--` into one line,
  replacing newlines with spaces. `ingest.Stored` frames stored files line by
  line, re-grouping only YAML documents. 756c00f's rule: only a record a
  replay can re-group may stay multi-line on disk.
- **Replay paths.** `ingest.Stored` is used by `store/open.go` (importing
  the text files into DuckDB), `store/store.go`, `incoming/incoming.go` and
  `cmd_open.go` for a stored file. `ingest.Records` is used by `run` and by
  `open` for files, stdin and GitHub jobs.
- **Streams are framed separately.** `wrap.Run` frames stdout and stderr in
  their own goroutines, so each stream needs its own joiner.
- **GitHub Actions prefix.** A GitHub job log line starts with an RFC 3339
  timestamp (`adapter.StripActionsPrefix`). Rules must match the text after
  it.
- **Record ids.** `_id` is `day<<32 | counter`, assigned in arrival order,
  so within a run `_id` order is arrival order. `_time` may be inherited and
  ties are common, so context orders by `_id`.
- **Run identity.** serve's router stores each JSON line from `run` already
  tagged (`router.runLine` calls `Line(tagRecord(...))`), so live and
  replayed JSON records from a run carry `loghorn.run.id` in `attributes`,
  as do the child's OTLP records.   `tagRecord` leaves plain text untagged. Schema v2's
  plan 1 task 5 (5acaf33) adds `recorder.Options.RunID`, set by serve's
  router and adopt paths, so a plain-text record stored live gets
  `loghorn.run.id`. Plain-text lines in `loghorn.log` stay untagged for now
  (Jim's decision), so a re-import or replay has no run for them; context
  then falls back to the service. Records from `open` or a plain serve
  input carry no run.
- **Web.** `toggleDetail`/`fillRecordDetail` in `internal/web/static/app.js`
  render a record's detail from `GET /api/record?seq=N` (server.go:100) as
  `detailSection`s. CLAUDE.md's loader rule applies: every async loader
  takes a sequence number and drops a superseded answer.

## Approaches considered

- **A. Join at ingest** — chosen. Recognise traces line by line and emit one
  record. It is the only way a search hit, `-filter` and alerts carry the
  whole trace, and it makes schema v2's "Stack dumps" view exact. Cost:
  rules per language, and recording waits briefly for a trace's end.
- **B. Context around a hit** — chosen as well. No recognition, works for
  any output and for logs around an error. Alone it leaves the search hit a
  fragment, interleaves goroutines' lines, and does nothing for `-filter`.
- **B'. "Show in context" jumping the table** — rejected for now. Clear
  filters, scroll to the record, breadcrumb back. Leaves the result list on
  every check and needs the nav-stack work; the inline section fits "expand
  a hit".

Jim picked A and B with the inline context section.

## Design — A: the joiner

### Where it sits

A new `ingest.Joiner` wraps an emit function: it takes framed records and
emits joined ones. It applies only to line framing (`FormatText` or auto
detected as text); JSON array and YAML framing bypass it. A record that
starts with `{` (after any Actions prefix) is never joined into, nor joined
onto anything.

```go
// NewJoiner returns a joiner that passes records to emit, joining the
// lines of a recognised stack trace into one record separated by "\n".
// quiet > 0 flushes a pending record after that long with no new input
// (live paths); quiet == 0 holds it until the next record or Close (replay).
func NewJoiner(emit func(rec []byte), quiet time.Duration) *Joiner
func (j *Joiner) Add(rec []byte)  // copies rec; safe for the "valid only during the call" contract
func (j *Joiner) Close()          // flushes the pending record and stops the timer
```

Wiring:
- `ingest.Records` gains joining for line framing: callers that want it use
  a new `ingest.RecordsJoined(r, format, quiet, emit)` (or an option); the
  joiner is closed when the stream ends, so the last trace isn't lost.
- `run`: `wrap.output` gets one joiner per stream, placed after ANSI
  stripping (rules must not see escape codes) and before
  `Recorder.Line`. `Recorder.Line` is called from the joiner's emit, which
  may run on the timer goroutine; the recorder already serialises under its
  own lock, and `-filter` printing already takes `output.mu`. Live quiet
  time: 200 ms (builder may tune; it only delays recording).
- `open` of a file, stdin or GitHub job: joined with quiet = 0.
- `ingest.Stored`: plain-text lines are passed through a joiner (quiet = 0)
  so a replay re-groups what live joined (see "On disk").
- serve needs no joiner: run sends records already joined, and serve's own
  sources are OTLP or stored files.

The terminal copy is untouched: without `-filter`, `wrap` tees bytes to the
terminal as read, before framing. With `-filter`, a trace prints when it
ends, all at once.

### Rules

A trace is a **header** line followed by **continuation** lines. The
joiner holds at most one pending record: the last line or the trace being
built. Each new line either continues the pending record or flushes it and
becomes the new pending record. Holding recent lines is what lets a Java or
Node trace claim the line before its first frame as its header, and any
trace claim a **lead line** (below). The joiner therefore holds up to two
unflushed lines before a trace is recognised.

Matching is on the text after an Actions prefix, with trailing `\r`
removed. "Indented" means starting with a space or tab.

| Language | Starts a trace | Continues it |
|---|---|---|
| Python | `Traceback (most recent call last):` | indented lines; then exactly one non-indented, non-blank line (the `XxxError: msg` line), which ends the trace. Chained exceptions: a blank line, then `During handling of the above exception, another exception occurred:` or `The above exception was the direct cause of the following exception:`, then a blank line and a new `Traceback` — all continue it. |
| Java / JVM | any non-JSON line, when the next line is a frame | frames `^\s+at \S`, `^\s*\.\.\. \d+ (more|common frames omitted)`, `^\s*Caused by: `, `^\s*Suppressed: ` |
| Node | same as Java (`    at ` frames); the header is the error line | same frame pattern |
| Go | `panic: `, `fatal error: `, `runtime: ` at line start | blank lines, `goroutine \d+ \[`, `[signal `, indented lines, `created by `, and function lines `^[\w./*()\-\[\]]+\(.*\)$`; also `exit status \d+`. Stops at the first other line. |

**Lead line (Jim's decision).** Loggers print a log line and then the
exception (logback/log4j: `... ERROR OrderService - failed to save order`,
then `java.lang.NullPointerException`, then frames; Python
`logging.exception`: `ERROR:root:failed ...`, then `Traceback`). The trace
takes the one line just before its header as its first line, when that
line is still held (same stream, not yet flushed by the quiet timer), is
not blank, not JSON, not indented, and not itself part of an earlier
trace. The joined record then starts with the log line, so a search for
the message finds the whole trace, and the adapter finds that line's
timestamp and level. Accepted cost: an unrelated line printed just before
an uncaught crash (`starting worker`) is merged into the trace.

Calls made here (builder may refine with tests, but the anti-goal wins):
- A Java/Node header is the single line before the first frame; with the
  lead line, at most two lines precede the first frame. A line already
  emitted (flushed by the timer) can't become a header or lead line: the
  frames then form a record of their own.
- Frames with no header (they follow a JSON line, or the start of the
  stream) still join into one record.
- Limits: a trace is flushed at 2,000 lines or 1 MiB, whichever comes
  first, and the next line starts fresh; this bounds memory when a rule
  would otherwise never stop.
- Joined lines are separated by `\n`; each line keeps its own Actions
  prefix in the raw record.

### What the joined record is

`Recorder.Line` gets the joined bytes, so `entry.Entry.Raw` and `Message`
are the whole trace. `IsImportant` sees the whole text, so a trace is
important if any line mentions panic/exception/traceback. Severity and
timestamp come from the adapter's parse of the joined text, as for any
record; the header line comes first, so a leading timestamp or level on it
is the one found. When schema v2 stores plain text, `message` is multi-line
and `isStackPath`/the multiline visualizer apply.

### On disk

`CompactRecord` must not collapse a joined trace, or a replay gives a
single long line and the stored `_raw` differs from live. Change it to keep
newlines when the record is plain text that the joiner would rebuild: its
lines, run through a fresh joiner with quiet = 0, come back as this one
record. (Equivalently: expose `ingest.Rejoins(rec) bool`.) Otherwise it
collapses as today. `ingest.Stored` then re-groups such records with its
joiner, alongside its YAML re-grouping. Update 756c00f's docs to say "YAML
documents and joined stack traces".

Known replay differences, accepted:
- A trace split live by the quiet timer (its producer paused over 200 ms
  mid-trace, or between the lead line and the header) is re-joined on
  replay.
- Log files written before this feature get their traces joined on replay
  and import. That is wanted.
- In serve's `loghorn.log`, plain-text lines from two concurrent runs can
  sit next to each other (tagging doesn't mark plain text); a run's frame
  lines directly after another run's trace would join on replay. Tagging
  plain text on disk is deferred, so the joiner works without a run id;
  once text lines carry their run on disk, it should not join across runs.
- The same holds for one run's two streams. Live, stdout and stderr each
  have their own joiner, but both write to the same log file, which doesn't
  record a line's stream. Without a PTY (stdout piped), a stdout line
  directly before a stderr trace (`processing 5`, then an uncaught
  `Traceback`) becomes the trace's lead line on replay; a frame-shaped
  stdout line right after a stderr trace joins onto it. Once lines carry
  their stream on disk, the joiner should not join across streams.
  `TestStoredJoinsAcrossStreams` pins the current behaviour.

### No switch

Joining is always on, on every path. A config switch was considered and
dropped: `ingest.Stored` and its replay callers take no config, and a
switch obeyed live but not on replay would make a replay disagree with
what was stored live. If a rule misfires, fix the rule.

## Design — B: context in a record's detail

### API

`GET /api/context?seq=N&before=K&after=K` returns the log records around
record N, ignoring the page's query:

- Neighbourhood: same `loghorn.run.id` as record N if it has one; else the
  same `_service`. Log records only (`_source` is the log source).
- Order: by `_id`. `before` records with `_id < N` (newest first, reversed
  for the answer), `after` with `_id > N`.
- `before`/`after` default 10, capped at 200 each.
- Answer: `{"records": [{seq, time, severity, message}...], "anchor": N,
  "moreBefore": bool, "moreAfter": bool}`. `message` is the record's message
  (first line is enough for the list; the page uses the multiline
  visualizer's first-line-plus-count form).
- 404 for an unknown seq; 400 for a span record.

Implemented through the store (`Store.Context(seq, before, after)` on the
engine's `all_records` view), with a handler test using `httptest.NewServer`
(CLAUDE.md: `NewRequest` gets 403) and `json.Number` values.

### Page

In `fillRecordDetail`, for a log record, a **context** section after the
record's text sections:

```
├ context (same run) ───────── [▲ 10 more]
│ 14:02:11.090  INFO  handling /api/orders
│ 14:02:11.118  WARN  retrying db
│▶14:02:11.120  ERROR panic: runtime error …   ← this record
│ 14:02:11.300  INFO  worker restarted
└──────────────────────────── [▼ 10 more]
```

- Title says "same run" or "same service".
- Each line: local time, severity, message's first line with "+N lines".
  Clicking a line expands it in place (its own detail via
  `fillRecordDetail`, raw section closed).
- "▲ 10 more" / "▼ 10 more" load the next 10 in that direction and are
  hidden when `moreBefore`/`moreAfter` is false. Buttons use the
  `mousedown` `preventDefault` rule if they sit in a redrawing control.
- The loader takes a sequence number and drops a superseded answer; its
  error shows in the section, not the page banner (no `clearError` on
  success, so it can't wipe another loader's banner).
- Hidden for spans. Section starts open.

## Order of work and schema v2

Schema v2 (loghorn-8c) owns storing plain text; this work doesn't wait for
it. The joiner, `-filter`, alerts, the log file and replay are testable
now through `ingest`, `wrap` and `recorder` tests. Context is testable now
with JSON log records. A web check of a joined plain-text trace (multiline
visualizer, context around it) waits until v2 stores plain text; the plan
says so instead of faking it. Neither piece changes `record.Normalize` or
the records columns.

## Left to the builder

- Exact regexes, with table tests from real traces of each language
  (including Python chained exceptions, Java `Caused by`/`... N more`, Go
  multi-goroutine panics, Node `at async`), plus negative tests for lines
  that must not join (an indented line after a normal log line, a JSON line
  after a trace).
- Whether the joiner lives in `ingest.Records` behind an option or as a
  wrapper the call sites apply.
- The quiet-timer mechanism and its test (inject a clock or make quiet tiny).
- Where `Rejoins` is computed cheaply in `CompactRecord`.
- Store/engine query for context and its SQL.
