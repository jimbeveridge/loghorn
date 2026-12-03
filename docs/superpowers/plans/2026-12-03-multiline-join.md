# Multi-line joining and record context — Implementation Plan

> **For agentic workers:** execute with the `orchestrating-plans` skill: one
> task-runner subagent per task, each dispatching its own fresh reviewer.
> Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Keep Java, Python, Go and Node stack traces printed as plain text
as one record on every ingest path, and show the records around any log
record in its expanded detail.

**Architecture:** A new `ingest.Joiner` sits between framing and the
recorder. It joins a recognised trace's lines (plus the log line just before
it) into one `\n`-separated record, and passes every other record through.
`wrap.output` runs one joiner per stream, after ANSI stripping. `ingest.Stored`
runs one for replays, and `CompactRecord` keeps a joined trace's newlines on
disk so a replay rebuilds it. Context is a new `GET /api/context` backed by a
DuckDB query on `_id` order within the record's run (else its service), and a
section in `fillRecordDetail`.

**Tech Stack:** Go (stdlib `regexp`, `bufio`, `time`), DuckDB via
`internal/duckstore`, vanilla JS in `internal/web/static/`.

**Spec:** `docs/superpowers/specs/2026-12-03-multiline-join-design.md`

## Global Constraints

- Do not change `record.Normalize` or the records table's columns (schema v2,
  another session, owns both).
- Terminal passthrough is unchanged: without `-filter`, `wrap` tees the
  child's bytes before framing; nothing in this plan delays or alters them.
- JSON array and YAML framing stay as they are. A record that starts with
  `{` (after an Actions prefix) or already contains `\n` is never joined
  into or onto.
- Live quiet flush: 200 ms (`ingest.DefaultJoinQuiet`).
- Trace limits: 2,000 lines or 1 MiB, whichever comes first.
- Context: `before`/`after` default 10, capped at 200 each; order by `_id`;
  log records only; same `loghorn.run.id` if the anchor has one, else the
  same `_service`.
- No config switch for joining.
- Worktree rules: run git as single plain commands (no `&&`/`;` chains with
  git), no heredocs (write scripts with the Write tool), never set
  `XDG_CONFIG_HOME` by hand; tests point `HOME` at a temp dir.
- Binary tests append `noAgent` to the environment (`loghornCmd` does).
  Socket paths go under `os.MkdirTemp("/tmp", …)`.
- loghorn needs cgo: `go test ./...` with the default `CGO_ENABLED`.
- Commits go on branch `multiline-join`. End each message with:
  ```
  Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>
  Claude-Session: https://claude.ai/code/session_01BwT7CM3bWTzNCnB9HVhikr
  ```

## Review Focus

1. An ordinary unindented log line right after a trace ends must stay its
   own record, for every language (the anti-goal). Tests in Task 1.
2. Two runs of `-filter` on the same Python traceback, one live from `run`
   and one from `open` of the stored `loghorn-*.log`, print the same joined
   record. Test in Task 3.
3. A CRLF stream and a GitHub Actions-prefixed stream join the same as plain
   LF lines (rules match after the prefix, with `\r` trimmed). Tests in
   Task 1.
4. A producer that prints a trace and then goes quiet (no further line, no
   EOF) still has the trace recorded within about 200 ms. Test in Task 2.
5. Context for a record whose run has thousands of records, or with no run
   id at all, returns the right neighbours quickly and reports
   `moreBefore`/`moreAfter` correctly at both ends. Tests in Task 4.

---

### Task 1: The joiner and its rules

**Model: opus** (the rules are the design risk). **Review: full.**

**Files:**
- Create: `internal/ingest/join.go`
- Test: `internal/ingest/join_test.go`

**Interfaces:**
- Produces:
  ```go
  // DefaultJoinQuiet is how long a live joiner waits with no new input
  // before it emits a pending record.
  const DefaultJoinQuiet = 200 * time.Millisecond

  type Joiner struct{ /* mu, emit, quiet, pending lines, state, timer */ }

  // NewJoiner returns a joiner that passes records to emit. quiet > 0
  // flushes pending lines after that long with no Add (live paths);
  // quiet <= 0 holds them until the next Add or Close (replays).
  // emit is called with the joiner's lock held, so records come out in
  // order even when the timer flushes; emit must not call back into j.
  func NewJoiner(emit func(rec []byte), quiet time.Duration) *Joiner

  // Add takes one framed record; it copies rec.
  func (j *Joiner) Add(rec []byte)

  // Close emits whatever is pending and stops the timer. Add after
  // Close is a programming error (it may panic).
  func (j *Joiner) Close()
  ```

**Rules** (spec "Rules" table and "Lead line"). Match on the line after
`adapter.StripActionsPrefix`'s prefix (call it if the import is
cycle-free; otherwise copy its prefix test into `ingest` as
`stripActionsPrefix`) with trailing `\r` removed. Indented = first byte is
space or tab.

- Passthrough: a record containing `\n`, or starting with `{`, flushes
  everything pending and is emitted as-is.
- Idle state holds up to two unflushed lines. A third line flushes the
  oldest as its own record.
- Trace starts:
  - Python: line is `Traceback (most recent call last):`.
  - Go: line starts `panic: `, `fatal error: ` or `runtime: `.
  - Java/Node: a frame line (`^\s+at \S`) arrives while a held line exists:
    the newest held line is the header.
  - A frame line with no eligible held line starts a headless trace.
- Lead line: when a trace starts, the held line before its header (for
  Python and Go the newest held line, for Java/Node the one before the
  header) joins as the first line if it is not blank, not `{`-JSON, not
  indented and not a frame. An ineligible held line is flushed on its own
  first.
- Continuation, per trace kind:
  - Java/Node: `^\s+at \S`, `^\s*\.\.\. \d+ (more|common frames omitted)`,
    `^\s*Caused by: `, `^\s*Suppressed: `.
  - Python: indented lines; then exactly one unindented, non-blank line ends
    the trace (the `XxxError: msg` line). After it, a blank line is held
    tentatively. `During handling of the above exception, another exception
    occurred:` or `The above exception was the direct cause of the following
    exception:` after it continues the trace (then blank, `Traceback`,
    frames…). Anything else flushes the trace and the held blanks are
    processed as ordinary lines.
  - Go: blank lines, `^goroutine \d+ \[`, `^\[signal `, indented lines,
    `^created by `, function lines `^[\w./*()\[\]{}\-]+\(.*\)$`,
    `^exit status \d+$`. Trailing blank lines held when the trace ends are
    not part of it.
  - The first non-continuation line flushes the trace and is processed fresh
    (it may hold, or start a new trace).
- Limits: at 2,000 lines or 1 MiB the trace is emitted and the next line
  starts fresh.
- Joined lines are separated by `\n`, each line verbatim (prefix and all).
- Quiet timer: each Add resets it; when it fires, everything pending
  (trace and held lines) is emitted in order.

- [ ] **Step 1: Write the failing tests** in `join_test.go`, as a table
  test `TestJoiner` over `(name, lines []string, want []string)` run with
  `quiet = 0`, collecting `emit` and calling `Close`. Cases (fixtures as
  real tracebacks from each language, about 5–15 lines each):
  - `python traceback with lead line`: `["ERROR:root:failed to save order", "Traceback (most recent call last):", "  File \"a.py\", line 3, in <module>", "    f()", "ValueError: boom", "INFO:root:next"]` → two records, the first the five lines joined, the second `INFO:root:next`.
  - `python chained exceptions` (both connector sentences) → one record.
  - `python traceback then unrelated indented line after a blank` → the indented line is not swallowed after a non-connector line.
  - `java logback` (`... ERROR OrderService - failed`, `java.lang.NullPointerException: null`, `\tat a.B.c(B.java:1)`, `Caused by: x.Y: z`, `\t... 3 more`, `... INFO next`) → trace of five lines, then `next`.
  - `java exception in thread` header with no lead line before it (stream start).
  - `node error` (`Error: boom`, `    at f (/a.js:1:1)`, `    at async g (/a.js:2:2)`).
  - `go panic, two goroutines` (`panic: runtime error: index out of range [3] with length 3`, blank, `goroutine 1 [running]:`, `main.main()`, `\t/app/main.go:9 +0x1d`, blank, `goroutine 7 [chan receive]:`, …, `exit status 2`, then `next line`) → one record, then `next line`.
  - `headless frames after a json line` (`{"a":1}`, `\tat x.Y(Z.java:1)`, `\tat x.Y(Z.java:2)`) → `{"a":1}` alone, the frames as one record.
  - `json and multi-line records pass through` (a `{…}` line between traces; a record containing `\n`) → unchanged, order kept.
  - `plain lines are not joined` (`a`, `  indented b`, `c`) → three records.
  - `blank or json line is no lead line` (``, `Traceback …`, …) → the blank line alone, then the trace.
  - `crlf lines` (every line ending `\r`) → joined like LF; records keep their bytes as given.
  - `actions prefix` (each line prefixed `2026-12-03T14:02:11.1234567Z `) → joined; each line keeps its prefix.
  - `limit` (a Go panic followed by 2,100 indented lines) → the first record has exactly 2,000 lines.
  - `held lines flushed at close` (`a`, `b`) → `a`, `b`.

  Plus `TestJoinerQuietFlush`: `quiet = 20ms`, Add a complete Python trace,
  no Close; within 1 s `emit` has received it (poll a channel, don't
  sleep a fixed time). And `TestJoinerAddCopies`: mutate the slice after
  Add; the emitted record is unchanged.

- [ ] **Step 2: Run them to see them fail**

  Run: `go test ./internal/ingest -run 'TestJoiner' -count=1`
  Expected: FAIL (undefined: NewJoiner)

- [ ] **Step 3: Implement `join.go`** per the rules above. A small state
  machine (`idle`, `inJava`, `inPython`, `pythonEnded`, `inGo`) with a
  `held [][]byte` and `trace [][]byte` reads best; compile the regexes once
  at package level.

- [ ] **Step 4: Run the tests to see them pass, with the race detector**

  Run: `go test -race ./internal/ingest -count=1`
  Expected: `ok`

- [ ] **Step 5: Commit**

  `git add internal/ingest/join.go internal/ingest/join_test.go`
  `git commit -m "feat(ingest): join plain-text stack traces into one record"` (plus the trailer)

---

### Task 2: Join in `run` and `open`

**Review: full** (concurrency: timer goroutine into the recorder and
`-filter` output).

**Files:**
- Modify: `internal/wrap/wrap.go` (`Options`, `output.copy`, `output.emit`)
- Modify: `cmd_open.go` (`openLog`: no quiet timer for files and GitHub jobs)
- Test: `internal/wrap/pipe_test.go`, `cmd_open_test.go`, `e2e_test.go`

**Interfaces:**
- Consumes: `ingest.NewJoiner`, `ingest.DefaultJoinQuiet`, `(*Joiner).Add/Close` (Task 1).
- Produces: `wrap.Options.JoinQuiet time.Duration` — "pending trace is
  recorded after this much quiet; 0 = ingest.DefaultJoinQuiet; negative =
  only at the next record or end of stream (replays of a file)".

Shape: `output.copy` creates one joiner per call (one per stream), calls
`o.Frame(r, func(rec){ j.Add(strip(rec)) })`, then `j.Close()` once framing
returns (also on error). The joiner's emit is today's `emit` body minus the
ANSI stripping: `Recorder.Line`, then the `-filter` print under `output.mu`.
`Run` and `Pipe` need no other change. `openLog` sets `JoinQuiet: -1` for
`file` and `gh-job`/`gh-run` sources, and leaves stdin at the default.

- [ ] **Step 1: Write the failing tests**
  - `pipe_test.go` `TestPipeFilterPrintsWholeTraceback`: `Pipe` over a
    reader holding `"starting\nERROR:root:failed\nTraceback (most recent call last):\n  File \"a.py\", line 1, in <module>\nValueError: boom\nok\n"` with `Filter: true`; Stdout is exactly the four joined lines plus `\n` (the record is important; `starting` and `ok` are not printed).
  - `pipe_test.go` `TestPipeRecordsTraceAsOneLine`: a recorder with a
    `Sink` collecting records gets `starting`, the joined trace, `ok` (3
    records).
  - `pipe_test.go` `TestPipeStripsANSIBeforeJoining`: frames wrapped in
    `\x1b[31m…\x1b[0m` with `StripANSI: true` still join.
  - `pipe_test.go` `TestPipeQuietFlushWithoutEOF` (Review Focus 4): an
    `io.Pipe` writer sends a complete Go panic and stays open; the sink
    sees the joined record within 1 s; then close the writer.
  - `e2e_test.go` `TestWrapperFilterJoinsTraceback`: `loghorn run -filter
    -- sh -c 'printf …'` printing a Python traceback to stderr; stdout of
    loghorn holds the joined traceback once. Follow `TestWrapperFilter`'s
    setup.
  - `cmd_open_test.go` `TestOpenFileFilterJoinsJavaTrace`: `open -filter`
    of a file with a logback line, exception line and `\tat` frames prints
    them as one block.

- [ ] **Step 2: Run them to see them fail**

  Run: `go test ./internal/wrap -run 'Traceback|Trace|ANSIBefore|QuietFlush' -count=1`
  Expected: FAIL (lines printed or recorded separately)

- [ ] **Step 3: Implement** the `wrap` and `openLog` changes above.

- [ ] **Step 4: Run the package tests and the whole suite**

  Run: `go test -race ./internal/wrap -count=1`, then `go test ./... -count=1`
  Expected: `ok` for every package. An existing test that expected
  separate records for lines that now join must be updated only if those
  lines are a real trace by the rules; say which in the commit message.

- [ ] **Step 5: Commit**

  `git add -A internal/wrap cmd_open.go cmd_open_test.go e2e_test.go`
  `git commit -m "feat(run,open): record stack traces as one record"` (plus the trailer)

---

### Task 3: Traces survive the log file

**Review: full** (on-disk format and replay; spec "On disk").

**Files:**
- Modify: `internal/ingest/compact.go` (`CompactRecord`; add `Rejoins`)
- Modify: `internal/ingest/stored.go` (`Stored` feeds a joiner)
- Modify: `docs/superpowers/specs/2026-09-18-gcloud-input-config-design.md`
  (the 756c00f section: "only a re-groupable record may stay multi-line"
  now names YAML documents and joined stack traces)
- Test: `internal/ingest/roundtrip_test.go`, `internal/ingest/stored_test.go`, `e2e_test.go`

**Interfaces:**
- Consumes: Task 1's joiner (`quiet = 0`).
- Produces: `func Rejoins(rec []byte) bool` in `ingest` — "rec is plain
  text of several lines that a joiner, given its lines one by one, emits
  back as exactly rec". `CompactRecord` order becomes: no newline →
  unchanged; valid JSON → compacted; first line begins `--` → unchanged;
  `Rejoins(rec)` → unchanged; else collapse.
- `Stored(r, emit)` keeps its signature. Every record it would emit goes
  through a `NewJoiner(emit, 0)` closed at EOF or error; YAML documents are
  multi-line so they pass through.

- [ ] **Step 1: Write the failing tests**
  - In `TestCompactRecordCollapsesUnregroupableNewlines` keep the
    `Traceback:\n  at handler` case (it is no trace by the rules:
    `Traceback:` is not Python's header and `at handler` has no frame
    shape) and add a case that a real Python traceback stays unchanged.
  - `TestRejoins`: true for each joined fixture from Task 1 (reuse them by
    moving them to a shared `join_fixtures_test.go`); false for
    `"a\nb"`, for a trace followed by an unrelated line, and for a single
    line.
  - `TestStoredRegroupsJoinedTrace`: a stored file with `{"a":1}`, a
    multi-line Python traceback as written by `CompactRecord`, a YAML
    document, and `plain` → `Stored` emits four records, the traceback
    whole.
  - `TestTraceSurvivesTheLogFile` (next to
    `TestMultiLineRecordSurvivesTheLogFile`): frame + join live, write with
    `CompactRecord` + `\n`, read back with `Stored`: same records.
  - `e2e_test.go` `TestFilterSameLiveAndReplayed` (Review Focus 2): `run
    -filter` a child printing a Python traceback with `LOGHORN_SOCKET`
    pointing at nothing so the run writes its own log (see how
    `TestRunFilterStillLocal` finds the file); then `open -filter` that
    stored file; both print the same joined record.

- [ ] **Step 2: Run them to see them fail**

  Run: `go test ./internal/ingest -run 'Rejoins|Regroups|SurvivesTheLogFile|Collapses' -count=1`
  Expected: FAIL

- [ ] **Step 3: Implement** `Rejoins`, the `CompactRecord` order, `Stored`'s
  joiner, and the spec doc paragraph.

- [ ] **Step 4: Run the suite**

  Run: `go test ./... -count=1`
  Expected: `ok` everywhere (store import, `incoming` and `cmd_open` use
  `Stored` and must still pass).

- [ ] **Step 5: Commit**

  `git add -A internal/ingest docs/superpowers/specs/2026-09-18-gcloud-input-config-design.md e2e_test.go`
  `git commit -m "feat(ingest): keep joined traces whole in the log file"` (plus the trailer)

---

### Task 4: `GET /api/context`

**Review: full** (SQL built from record values).

**Files:**
- Modify: `internal/duckstore/read.go` (add `Engine.Context`)
- Modify: `internal/store/store.go` (add `Store.Context`)
- Modify: `internal/web/server.go` (route and handler `s.context`)
- Test: `internal/duckstore/read_test.go` (or the package's existing
  read tests), `internal/store/store_test.go`, `internal/web/server_test.go`

**Interfaces:**
- Produces:
  ```go
  // duckstore: the log records just before and after anchor in _id order
  // that share its run (runID != "") or else its service. before and after
  // are each newest-last; more* report whether a further record exists.
  func (e *Engine) Context(ctx context.Context, anchor int, runID, service string, nBefore, nAfter int) (before, after []record.Record, moreBefore, moreAfter bool, err error)

  // store: looks the anchor up; found is false for an unknown seq;
  // isSpan is true (and nothing else is returned) for a span record.
  func (s *Store) Context(seq, nBefore, nAfter int) (c ContextResult, found, isSpan bool, err error)
  type ContextResult struct {
      Scope string // "run" or "service"
      Before, After []record.Record
      MoreBefore, MoreAfter bool
  }
  ```
- HTTP: `GET /api/context?seq=N&before=K&after=K` →
  `{"scope":"run"|"service","before":[item…],"after":[item…],"moreBefore":bool,"moreAfter":bool}`,
  item = `{"seq":int,"time":RFC 3339 nano or "","severity":string,"message":string}`.
  `message` is `Fields["message"]` if a string, else the raw record's
  first line. `before`/`after` missing → 10; non-integer or < 0 → 400;
  > 200 → 200. Unknown seq → 404. Span → 400 "context is for log records".

SQL: run match on `json_extract_string(attributes, ` +
`lit(jsonPointer("loghorn.run.id"))` + `) = ?` (as `LatestRun` does); service
match on `_service = ?`; `_source = 'log'` (check in the test that a stored
JSON log row has that value; if logs store something else, match
`record.Record.Key().Source`'s value); `_id < ?` `ORDER BY _id DESC LIMIT
nBefore+1` and `_id > ?` `ORDER BY _id LIMIT nAfter+1`, reusing
`rowsToRecords`. Values as bind parameters only. If schema v2 has renamed
`_service` to `_app_key` on main by the time this runs, use the new name.

- [ ] **Step 1: Write the failing tests**
  - Engine/store: 30 log records of run `r1` interleaved with 30 of run
    `r2` (same service) and 5 spans; context of the 15th `r1` record with
    10/10 → 10 `r1` records before (ascending), 10 after, both `more`
    true; of the 2nd → 1 before, `moreBefore` false; of the last → 0
    after, `moreAfter` false. Records with no run id: scope `service`,
    neighbours from the same service only, never spans. Number fields as
    `json.Number`.
  - Handler (`httptest.NewServer`, as `server_test.go:39` builds it):
    default counts, cap at 200, 400 for `before=x`, 404 for an unknown
    seq, 400 for a span's seq, item shape including the first-line
    fallback for a record with no `message`.

- [ ] **Step 2: Run them to see them fail**

  Run: `go test ./internal/duckstore ./internal/store ./internal/web -run Context -count=1`
  Expected: FAIL (undefined)

- [ ] **Step 3: Implement** the three layers.

- [ ] **Step 4: Run the suite**

  Run: `go test ./... -count=1`
  Expected: `ok`

- [ ] **Step 5: Commit**

  `git add -A internal/duckstore internal/store internal/web/server.go internal/web/server_test.go`
  `git commit -m "feat(web): /api/context for the records around a record"` (plus the trailer)

---

### Task 5: Context section in a record's detail

**Files:**
- Modify: `internal/web/static/app.js` (`fillRecordDetail`, new `fillContext`)
- Modify: `internal/web/static/app.css`
- Test: browser check (below); no JS unit tests exist in this repo.

**Interfaces:**
- Consumes: `GET /api/context` (Task 4).
- `fillRecordDetail(container, seq, opts)` gains `opts.context` (default
  `true`); the context section's own nested details call it with
  `{ recordOpen: false, context: false }` so context doesn't nest.

Behaviour (spec "Page"): after the text sections and before the raw
`record` section, a `detailSection("context (same run)" | "context (same
service)", body, true)`. Rows: local time, severity, the message's first
line plus "+N lines" when multi-line (reuse the multiline visualizer's
renderer), the anchor row marked and highlighted. "▲ 10 more" above and
"▼ 10 more" below re-request with the count raised by 10 (max 200) and
redraw; hidden when `moreBefore`/`moreAfter` is false. Clicking a row
toggles its own detail underneath. A module-level `contextSeq` counter:
each `fillContext` call takes the next number and drops its answer if a
newer call for the same container started (store the number on the
container). Errors show inside the section; never call `clearError` or
`showError`. A 400 (span record) removes the section. Buttons
`preventDefault` on `mousedown`.

- [ ] **Step 1: Implement** the section and styles.

- [ ] **Step 2: Rebuild and check in a browser**

  Run: `go build -o /tmp/claude-501/s/960388306350/scratchpad/loghorn .`
  (use the session scratchpad), then the demo with a JSON log file of ~50
  records over two runs: `go run ./internal/web/demo <file>` with `HOME`
  pointing at a temp dir. Check the port is free first (`lsof -nP
  -iTCP:<port> -sTCP:LISTEN`). In Playwright (headless fallback if the
  shared browser is locked): open Logs mode (`"source":"log"`, `"service":"*"`),
  search for one record, expand it; the context section shows 10 + anchor
  + 10, "▲ 10 more" adds 10 above, the button hides at the run's start,
  clicking a context row opens its detail, and a span record's detail has
  no context section. Take one screenshot for the summary.

- [ ] **Step 3: Run the Go suite** (the page is embedded)

  Run: `go test ./internal/web -count=1`
  Expected: `ok`

- [ ] **Step 4: Commit**

  `git add internal/web/static/app.js internal/web/static/app.css`
  `git commit -m "feat(web): context section in a record's detail"` (plus the trailer)

---

## After the tasks

Final whole-branch review on Opus. Note for the summary to Jim: a web check
of a joined plain-text trace waits until schema v2 stores plain text.
