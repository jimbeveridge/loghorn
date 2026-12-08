package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jimbeveridge/loghorn/internal/export"
	"github.com/jimbeveridge/loghorn/internal/query"
	"github.com/jimbeveridge/loghorn/internal/sock"
	"github.com/jimbeveridge/loghorn/internal/web"
)

const queryUsage = `Usage: loghorn query [flags] <url | @file | @->
       loghorn query -sql <'SELECT …' | @file | @-> [flags]

Print the data of the web view a page URL names, as TSV (default), CSV,
Markdown, JSON, JSON lines, YAML or TOON, or its DuckDB SQL with -to-sql. The
URL is a loghorn page URL (http://127.0.0.1:PORT/?q=…), a host-less /?q=…
for the running serve, or @file / @- to read it from a file or stdin.

With -sql, run one read-only DuckDB query over the running serve's records
and print its rows (TSV by default; -format csv, md, json or jsonl). At most
1000 rows are printed unless -limit says more (at most 100000). Each value
is cut to 500 bytes (-max-cell; a cut value ends "…[+N bytes]") and rows
past about 64 KiB of output are left out (-max-bytes), so a stray raw or
attributes column can't flood the terminal. 0 turns a cap off, and with
-o both are off unless given; a note on stderr says when rows or values were
cut.

raw and attributes each hold a whole record, often over a kilobyte, as can
events, exception.stacktrace and db.query.text: name the columns you need
instead of SELECT *. To see which attribute paths a query's rows carry, in
what share of rows, and how long their values run (biggest first):
  loghorn query -sql @- <<'SQL'
  WITH r AS (SELECT attributes FROM spans WHERE "time" >= now() - INTERVAL 1 HOUR)
  SELECT k AS path, count(*) AS n, round(100.0 * count(*) / (SELECT count(*) FROM r), 1) AS pct,
         round(avg(length(CAST(loghorn.attr(attributes, k) AS VARCHAR)))) AS avg_len
  FROM (SELECT attributes, unnest(json_keys(attributes)) AS k FROM r)
  GROUP BY k ORDER BY avg_len * n DESC LIMIT 20
  SQL

Tables: logs for log records and spans for spans. Each has seq (store
order), "time" (TIMESTAMPTZ, printed in UTC), app_key, raw (the original
line), then the fixed columns "service.namespace", "otel.scope.name",
trace_id, span_id, parent_span_id, "span.kind", severity, message and
duration_ms, then one typed column per other field, named by its path, and
attributes (JSON, the stored object: attributes->>'a.b'). "span.kind" is
client, server, internal, producer or consumer (lower case) for spans.
Quote dotted names and keywords: "http.route", "time". List every table
with its columns, ready to paste, or one table's columns (SHOW TABLES lists
internal tables that -sql cannot read):
  loghorn query -sql 'SELECT * FROM loghorn.tables'
  loghorn query -sql 'DESCRIBE spans'
Count each app's log records:
  loghorn query -sql 'SELECT app_key, count(*) AS n FROM logs GROUP BY ALL'
Both tables also have identity columns, read from the resource first:
"service.instance.id", "process.pid", "service.name",
"deployment.environment.name", "host.name", "vcs.repository.url.full",
"vcs.ref.head.name" and "vcs.ref.head.revision".
loghorn.instances indexes them: one row per instance, process, launch or
group, with run_key, its first and last time and its record count.
loghorn.runs has one row per run and lane (key, app_key, service, env,
host, repo, branch, "commit", pid, first_time, last_time, duration_ms,
records, instances, is_test, test_run, test_run_key), as the page's Runs
mode lists them; key is what -focus run= takes, and is_test is true when one
of the run's records has a test.* (or otel.resource.test.*) key. A run's key
is run:<value> for an app's run attribute, else test:<test_run> for a test
process with a test run (the first of cicd.pipeline.run.id, test.run.id,
test.run_id and the id of the loghorn run it ran under), else the
instance's own key; test_run_key is
test:<test_run> on every row that has one, else key. -focus tests=only reads
only test processes' records (by default they are left out). A worktree's runs other than
test runs, a run's spans by its key, and the spans of the worktree's latest
run:
  loghorn query -sql 'SELECT key, service, "commit", first_time, records FROM loghorn.runs WHERE branch = '\''fix-bids'\'' AND NOT is_test ORDER BY last_time DESC LIMIT 10'
  loghorn query -focus run=<key> '/?q={"app":"shop","source":"otel","range":{"from":"all"}}'
  loghorn query -sql @- <<'SQL'
  SELECT s.seq, s."time", s.raw FROM spans s
  WHERE s."service.instance.id" IN (SELECT key FROM loghorn.instances WHERE kind = 'instance' AND run_key = (SELECT run_key FROM loghorn.instances WHERE branch = 'fix-bids' ORDER BY last_time DESC LIMIT 1))
  SQL
Inside a git checkout, a URL with no focus (and -focus unset) reads the
checkout's workspace, all runs, as ui opens it, and a note on stderr names
it; -focus run=all reads every workspace.

The join covers instance rows only; 'loghorn query -focus … -to-sql URL' prints
the exact filter for a focus.

loghorn.favorites lists every favorite (id, name, description, scope, app_key,
source, where_sql, range_from, range_to, columns, url): source is the table to
query and where_sql the favorite's filter over it, ready to paste (NULL when
it cannot be written for every app). favorites."<id>" is a view of each global
favorite with saved columns, its source filtered and cut to those columns; it
has no range and no focus, so add WHERE "time" …. loghorn.fields counts each
field path per arrival day, with its SQL name and type. loghorn.attr(attributes,
'key') reads a flat dotted key of attributes. attributes->>'$.a.b' reads the
nested form, which is not stored, and service.name unquoted is table service:
write "service.name".

Investigating an incident: find the favorite, count by minute, break down,
compare with a baseline, then read samples.
1. Which favorites are there, and what do they select?
  loghorn query -sql 'SELECT id, name, source, where_sql FROM loghorn.favorites'
2. The rate of what kind_server selects (its where_sql, pasted), per minute:
  loghorn query -sql @- <<'SQL'
  SELECT time_bucket(INTERVAL 1 MINUTE, "time") AS minute, count(*) AS n FROM spans
  WHERE "time" >= now() - INTERVAL 1 HOUR AND "span.kind" = 'server' GROUP BY ALL ORDER BY minute
  SQL
3. Which fields can break it down, then the breakdown:
  loghorn query -sql @- <<'SQL'
  SELECT path, sum(n) AS n FROM loghorn.fields WHERE source = 'spans' GROUP BY ALL ORDER BY n DESC LIMIT 20
  SQL
  loghorn query -sql @- <<'SQL'
  SELECT "http.route", count(*) AS n, avg(duration_ms) AS avg_ms FROM spans
  WHERE "time" >= now() - INTERVAL 1 HOUR AND "span.kind" = 'server' GROUP BY ALL ORDER BY n DESC
  SQL
4. The same breakdown for the hour a day earlier, as a baseline:
  loghorn query -sql @- <<'SQL'
  SELECT "http.route", count(*) AS n, avg(duration_ms) AS avg_ms FROM spans
  WHERE "time" >= now() - INTERVAL 25 HOUR AND "time" < now() - INTERVAL 24 HOUR AND "span.kind" = 'server' GROUP BY ALL ORDER BY n DESC
  SQL
5. The slowest samples of the hour:
  loghorn query -sql @- <<'SQL'
  SELECT "time", trace_id, "http.route", duration_ms, message FROM spans
  WHERE "time" >= now() - INTERVAL 1 HOUR AND "span.kind" = 'server' ORDER BY duration_ms DESC LIMIT 20
  SQL
6. A favorite view (here favorites.slow_cart), narrowed to the latest run of a
worktree by joining loghorn.instances on "service.instance.id" (the join
covers instance rows only, as above):
  loghorn query -sql @- <<'SQL'
  SELECT f."time", f."http.route", f.duration_ms FROM favorites.slow_cart f
  WHERE f."time" >= now() - INTERVAL 1 DAY
    AND f."service.instance.id" IN (SELECT key FROM loghorn.instances WHERE kind = 'instance' AND run_key = (SELECT run_key FROM loghorn.instances WHERE branch = 'fix-bids' ORDER BY last_time DESC LIMIT 1))
  ORDER BY f.duration_ms DESC
  SQL

SQL string literals take single quotes, so pass such SQL on stdin:
  loghorn query -sql @- <<'SQL'
  SELECT "time", message FROM logs WHERE severity = 'ERROR' ORDER BY seq DESC LIMIT 20
  SQL
`

func cmdQuery(args []string, env cliEnv) int {
	fs := newFlagSet("query", queryUsage, env)
	var o opts
	fs.StringVar(&o.out, "o", "", "write the output to this file; its extension picks the format")
	fs.StringVar(&o.format, "format", "", "output format: csv, tsv, md, json, jsonl, yaml, toon or sql (default tsv, or -o's extension)")
	fs.IntVar(&o.limit, "limit", 0, "rows: overrides the URL's limit (samples) or top (table, graph)")
	fs.BoolVar(&o.toSQL, "to-sql", false, "print the DuckDB SQL of the URL's query instead of its data")
	fs.StringVar(&o.focus, "focus", "", "narrow the URL's query to a focus, e.g. host=laptop,branch=main,run=this; tests=only reads only test processes (wins over the URL's own focus)")
	fs.StringVar(&o.sql, "sql", "", "run this read-only DuckDB query (or @file, @-) over serve's records instead of a URL")
	fs.IntVar(&o.maxCell, "max-cell", web.DefaultSQLMaxCell, "-sql: cut each value to this many bytes (0: whole; default none with -o)")
	fs.IntVar(&o.maxBytes, "max-bytes", web.DefaultSQLMaxBytes, "-sql: leave out rows past about this many bytes of output (0: all; default none with -o)")
	pos, code, ok := parseCmd(fs, args, true)
	if !ok {
		return code
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "limit":
			o.limitSet = true
		case "max-cell":
			o.maxCellSet = true
		case "max-bytes":
			o.maxBytesSet = true
		}
	})
	switch {
	case o.sql == "" && (o.maxCellSet || o.maxBytesSet):
		return usageError(env, "-max-cell and -max-bytes apply to -sql only; run 'loghorn help query'")
	case o.sql != "" && len(pos) > 0:
		return usageError(env, "-sql takes no URL; run 'loghorn help query'")
	case o.sql != "":
	case len(pos) != 1:
		return usageError(env, "query takes one URL (or @file, @-), or -sql; run 'loghorn help query'")
	default:
		o.url = pos[0]
	}
	cwd, _ := os.Getwd()
	return runQuery(o, queryEnv{stdin: env.stdin, stdout: env.stdout, stderr: env.stderr, socket: sock.DefaultPath(), cwd: cwd})
}

// queryEnv is what query reads and writes, injectable for tests. stdin is read
// only for @-; socket is serve's, for a host-less URL.
type queryEnv struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	socket         string
	// cwd is where the command ran; "" never locates a focus.
	cwd string
}

// maxURLArg bounds what @- and @file read.
const maxURLArg = 1 << 20

// isQueryURL reports whether a positional argument is a loghorn page URL
// rather than a command: it starts with http://127.0.0.1 or http://localhost.
// The host is checked exactly later, so http://localhost.example.com is a
// refused query, never a command to launch.
func isQueryURL(s string) bool {
	return strings.HasPrefix(s, "http://127.0.0.1") || strings.HasPrefix(s, "http://localhost")
}

// readURLArg resolves query's argument: @- reads stdin, @path reads the file, both
// trimmed of surrounding whitespace; anything else is the URL itself.
func readURLArg(v string, stdin io.Reader) (string, error) {
	var b []byte
	var err error
	switch {
	case v == "@-":
		b, err = io.ReadAll(io.LimitReader(stdin, maxURLArg))
	case strings.HasPrefix(v, "@"):
		var f *os.File
		if f, err = os.Open(v[1:]); err == nil {
			b, err = io.ReadAll(io.LimitReader(f, maxURLArg))
			f.Close()
		}
	default:
		return v, nil
	}
	return strings.TrimSpace(string(b)), err
}

// runQuery sends the view a page URL names to that loghorn view's /api/query in an export format and writes the answer to -o
// or stdout. It never launches anything and reads stdin only for @-.
// Exit codes: 2 for usage errors, 1 for a failed query, 0 otherwise.
func runQuery(o opts, env queryEnv) int {
	if o.sql != "" {
		return runSQL(o, env)
	}
	usage := func(format string, a ...any) int {
		fmt.Fprintf(env.stderr, "loghorn: "+format+"\n", a...)
		return 2
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(env.stderr, "loghorn: "+format+"\n", a...)
		return 1
	}
	raw, err := readURLArg(o.url, env.stdin)
	if err != nil {
		return usage("%s: %v", o.url, err)
	}
	if raw == "" {
		return usage("%s: no URL in it", o.url)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return usage("bad URL: %v", err)
	}
	viaSocket := u.Scheme == "" && u.Host == ""
	if !viaSocket {
		if u.Scheme != "http" {
			return usage("loghorn serves only http://127.0.0.1 and http://localhost; refusing %s", u.Scheme+"://"+u.Host)
		}
		if h := u.Hostname(); h != "127.0.0.1" && h != "localhost" {
			return usage("loghorn serves only 127.0.0.1 and localhost; refusing host %q", h)
		}
	}

	params := u.Query()
	if params.Get("trace") != "" || params.Get("span") != "" {
		fmt.Fprintln(env.stderr, "loghorn: the URL's trace view is not exported; exporting the main view")
	}
	if params.Get("agg") != "" {
		fmt.Fprintln(env.stderr, "loghorn: the URL's aggregate view is not exported; exporting the main view")
	}
	q, err := decodeQ(params.Get("q"))
	if err != nil {
		return usage("%v", err)
	}
	if o.focus != "" {
		f, err := query.ParseFocusFlag(o.focus)
		if err != nil {
			return usage("%v", err)
		}
		q.Focus = &f
	} else {
		f, err := query.FocusFromValues(params)
		if err != nil {
			return usage("%v", err)
		}
		if f != nil {
			q.Focus = f
		}
	}

	f, err := queryFormat(o)
	if err != nil {
		return usage("%v", err)
	}
	q.Format = string(f)
	if o.limitSet {
		if o.limit < 1 {
			return usage("-limit must be at least 1")
		}
		switch q.View {
		case "heatmap":
			return usage("-limit does not apply to the heatmap, which has no row limit")
		case "table", "graph":
			q.Top = o.limit
		default:
			q.Limit = o.limit
		}
	}

	client, endpoint, where, base := (*http.Client)(nil), "", "", ""
	var sess sock.Session
	if viaSocket {
		sess, err = sock.Probe(env.socket)
		if err != nil {
			if errors.Is(err, sock.ErrNotRunning) {
				return fail("%s", downMessage(env.socket))
			}
			return fail("%v", err)
		}
		client, base, where = sock.Client(env.socket), "http://loghorn", "serve on "+env.socket
	} else {
		client = &http.Client{Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			DisableKeepAlives:     true,
			ResponseHeaderTimeout: sock.ResponseTimeout,
		}}
		base, where = "http://"+u.Host, u.Host
	}
	endpoint = base + "/api/query"

	// No focus from the URL or -focus: inside a git repo, open on that
	// checkout's workspace, as ui does.
	// The focus belongs to the located app: a query for another app, or for
	// All apps, keeps no focus; one naming no app is for the located one.
	if q.Focus == nil && env.cwd != "" && q.App != "*" {
		l, _, inGit, err := repoFocus(client, base, sess, env.cwd)
		switch {
		case err != nil:
			fmt.Fprintf(env.stderr, "loghorn: can't place %s on its checkout (%v); querying without a focus\n", env.cwd, err)
		case inGit && (q.App == "" || q.App == l.App):
			q.App = l.App
			q.Focus = &l.Focus
			fmt.Fprintf(env.stderr, "loghorn: focus %s (this checkout; -focus run=all for every workspace)\n", l.Focus)
		}
	}
	body, err := json.Marshal(q)
	if err != nil {
		return fail("%v", err)
	}

	return post(o, env, client, endpoint, where, body)
}

// post sends a query body to endpoint and writes the answer to -o or stdout,
// and its note to stderr. Exit codes as runQuery's.
func post(o opts, env queryEnv, client *http.Client, endpoint, where string, body []byte) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(env.stderr, "loghorn: "+format+"\n", a...)
		return 1
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fail("%v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return fail("can't reach loghorn at %s: %v\nloghorn: is it still running? 'loghorn status' shows whether serve is", where, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			return fail("%s", e.Error)
		}
		return fail("%s answered %s: %s", where, resp.Status, strings.TrimSpace(string(b)))
	}

	if o.out != "" {
		// Created only now, so a failed query leaves an existing file alone.
		out, err := os.Create(o.out)
		if err != nil {
			return fail("%v", err)
		}
		_, err = io.Copy(out, resp.Body)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return fail("%s: %v", o.out, err)
		}
	} else if _, err := io.Copy(env.stdout, resp.Body); err != nil {
		return fail("%v", err)
	}
	if note := resp.Header.Get("X-Loghorn-Note"); note != "" {
		fmt.Fprintln(env.stderr, "loghorn:", note)
	}
	return 0
}

// runSQL sends -sql's query to the running serve's /api/sql and writes the
// rows like runQuery. It talks only to serve's socket: SQL is not answered
// over TCP.
func runSQL(o opts, env queryEnv) int {
	usage := func(format string, a ...any) int {
		fmt.Fprintf(env.stderr, "loghorn: "+format+"\n", a...)
		return 2
	}
	switch {
	case o.url != "":
		return usage("-sql takes no URL; run 'loghorn help query'")
	case o.toSQL:
		return usage("-to-sql prints a URL's SQL; it can't be combined with -sql")
	case o.focus != "":
		return usage("-focus doesn't apply to -sql; filter on loghorn.instances instead")
	case o.limitSet && o.limit < 1:
		return usage("-limit must be at least 1")
	case o.limitSet && o.limit > web.MaxSQLLimit:
		return usage("-limit must be at most %d", web.MaxSQLLimit)
	case o.maxCellSet && o.maxCell < 0:
		return usage("-max-cell must be at least 0 (0: whole values)")
	case o.maxBytesSet && o.maxBytes < 0:
		return usage("-max-bytes must be at least 0 (0: every row)")
	}
	text, err := readURLArg(o.sql, env.stdin)
	if err != nil {
		return usage("%s: %v", o.sql, err)
	}
	if text == "" {
		return usage("%s: no SQL in it", o.sql)
	}
	f, err := queryFormat(o)
	if err != nil {
		return usage("%v", err)
	}
	switch f {
	case export.TSV, export.CSV, export.MD, export.JSON, export.JSONL:
	default:
		return usage("-sql prints tsv, csv, md, json or jsonl, not %s", f)
	}
	req := struct {
		SQL      string `json:"sql"`
		Format   string `json:"format"`
		Limit    int    `json:"limit,omitempty"`
		MaxCell  *int   `json:"max_cell,omitempty"`
		MaxBytes *int   `json:"max_bytes,omitempty"`
	}{SQL: text, Format: string(f)}
	if o.limitSet {
		req.Limit = o.limit
	}
	// The caps keep a terminal (or an agent's context) from filling up; a
	// file written with -o gets every byte unless a cap is given.
	none := 0
	switch {
	case o.maxCellSet:
		req.MaxCell = &o.maxCell
	case o.out != "":
		req.MaxCell = &none
	}
	switch {
	case o.maxBytesSet:
		req.MaxBytes = &o.maxBytes
	case o.out != "":
		req.MaxBytes = &none
	}
	body, err := json.Marshal(req)
	if err != nil {
		fmt.Fprintf(env.stderr, "loghorn: %v\n", err)
		return 1
	}
	if _, err := sock.Probe(env.socket); err != nil {
		if errors.Is(err, sock.ErrNotRunning) {
			fmt.Fprintf(env.stderr, "loghorn: %s\n", downMessage(env.socket))
		} else {
			fmt.Fprintf(env.stderr, "loghorn: %v\n", err)
		}
		return 1
	}
	return post(o, env, sock.Client(env.socket), "http://loghorn/api/sql", "serve on "+env.socket, body)
}

// decodeQ decodes the URL's q parameter as the page does: JSON, unknown
// fields ignored, a missing range end defaulting as in the page, and no
// batch offset.
func decodeQ(s string) (query.Query, error) {
	var q query.Query
	if s == "" {
		return q, errors.New("the URL has no ?q= query; copy it from the page's address bar")
	}
	if err := json.Unmarshal([]byte(s), &q); err != nil {
		return q, fmt.Errorf("the URL's q is not a loghorn query: %v", err)
	}
	if q.Range.From == "" {
		q.Range.From = "all"
	}
	if q.Range.To == "" {
		q.Range.To = "now"
	}
	q.Offset = 0
	return q, nil
}

// queryFormat picks the output format: -format, else -to-sql's sql, else -o's
// extension, else tsv.
func queryFormat(o opts) (export.Format, error) {
	switch {
	case o.format != "":
		f, err := export.ParseFormat(o.format)
		if err != nil {
			return "", err
		}
		if o.toSQL && f != export.SQL {
			return "", fmt.Errorf("-to-sql prints SQL; it can't be combined with -format %s", f)
		}
		return f, nil
	case o.toSQL:
		return export.SQL, nil
	case o.out != "":
		if f, ok := export.FormatFromPath(o.out); ok {
			return f, nil
		}
	}
	return export.TSV, nil
}
