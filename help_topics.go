package main

import (
	"fmt"
	"strings"
)

// helpTopic is a 'loghorn help <topic>' page: guidance that is not one
// command's flags. topicList in queryUsage and topHelp names each one.
type helpTopic struct {
	name, summary, text string
}

// helpTopics are the topics in the order topicList lists them.
var helpTopics = []helpTopic{
	{"sql", "the tables and columns, quoting, wide columns and the output caps", sqlHelp},
	{"runs", "runs, instances and -focus: read one run's or worktree's records", runsHelp},
	{"favorites", "favorites and field statistics as SQL", favoritesHelp},
	{"incident", "investigating an incident in SQL, step by step", incidentHelp},
}

func findTopic(name string) (helpTopic, bool) {
	for _, t := range helpTopics {
		if t.name == name {
			return t, true
		}
	}
	return helpTopic{}, false
}

// topicList is the list of topics as queryUsage ends it.
func topicList() string {
	var b strings.Builder
	b.WriteString("More (loghorn help <topic>):\n")
	for _, t := range helpTopics {
		fmt.Fprintf(&b, "  %-10s %s\n", t.name, t.summary)
	}
	fmt.Fprintf(&b, "  %-10s %s\n", "all", "query's help and every topic, one after another (about 200 lines)")
	return b.String()
}

// helpAll is 'loghorn help all': query's help, flags included, then every
// topic, each under a rule.
func helpAll(env cliEnv) {
	cmdQuery([]string{"-h"}, env)
	for _, t := range helpTopics {
		fmt.Fprintf(env.stdout, "\n%s\n\n%s", strings.Repeat("─", 72), t.text)
	}
}

func topicNames() string {
	var names []string
	for _, t := range helpTopics {
		names = append(names, t.name)
	}
	return strings.Join(names, ", ")
}

const sqlHelp = `loghorn help sql: query the store with 'loghorn query -sql'

One read-only DuckDB query over the running serve's records; its rows print
as TSV (-format csv, md, json or jsonl). SQL string literals take single
quotes, so pass such SQL on stdin:
  loghorn query -sql @- <<'SQL'
  SELECT "time", message FROM logs WHERE severity = 'ERROR' ORDER BY seq DESC LIMIT 20
  SQL

Tables: logs for log records and spans for spans. Each has seq (store
order), "time" (TIMESTAMPTZ, printed in UTC), app_key, raw (the original
line), then the fixed columns "service.namespace", "otel.scope.name",
trace_id, span_id, parent_span_id, "span.kind", severity, message and
duration_ms, then one typed column per other field, named by its path, and
attributes (JSON, the stored object: attributes->>'a.b'). "span.kind" is client, server,
internal, producer or consumer (lower case) for spans. Both tables also have
identity columns, read from the resource first: "service.instance.id",
"process.pid", "service.name", "deployment.environment.name", "host.name",
"vcs.repository.url.full", "vcs.ref.head.name" and "vcs.ref.head.revision".
List every table with its columns, ready to paste, or one table's columns
(SHOW TABLES lists internal tables that -sql cannot read):
  loghorn query -sql 'SELECT * FROM loghorn.tables'
  loghorn query -sql 'DESCRIBE spans'
Count each app's log records:
  loghorn query -sql 'SELECT app_key, count(*) AS n FROM logs GROUP BY ALL'

Span columns: name (the span's name; message is NULL on spans), kind (as
"span.kind"), start and end (TIMESTAMPTZ; start is "time"), duration_ms
(DOUBLE, milliseconds), status ('error', 'ok', or NULL when unset: use
status IS DISTINCT FROM 'error' for the rest), status_message, trace_id, span_id,
parent_span_id (NULL at the root), events (JSON array) and
"span.event_count". severity on spans is made from status (ERROR or INFO),
not logged. timestamp is a copy of start, as logs have their own timestamp;
use "time" to line up logs and spans, and for time ranges: a "time" range
skips archived records outside it unread, where start, end and timestamp
are read from every record. A log written inside a span carries
its trace_id and span_id. One trace, root first:
  loghorn query -sql @- <<'SQL'
  SELECT span_id, parent_span_id, name, duration_ms, status FROM spans
  WHERE trace_id = (SELECT trace_id FROM spans ORDER BY seq DESC LIMIT 1) ORDER BY start
  SQL
TSV prints NULL as NULL, so an empty cell is the empty string.

Quote dotted names and keywords: "http.route", "time"; service.name unquoted
is table service. loghorn.attr(attributes, 'key') reads a flat dotted key of
attributes; attributes->>'$.a.b' reads the nested form, which is not stored.

Wide columns: raw and attributes each hold a whole record, often over a
kilobyte, as can events, exception.stacktrace and db.query.text: name the
columns you need instead of SELECT *. To see which attribute paths a query's
rows carry, in what share of rows, and how long their values run (biggest
first):
  loghorn query -sql @- <<'SQL'
  WITH r AS (SELECT attributes FROM spans WHERE "time" >= now() - INTERVAL 1 HOUR)
  SELECT k AS path, count(*) AS n, round(100.0 * count(*) / (SELECT count(*) FROM r), 1) AS pct,
         round(avg(length(CAST(loghorn.attr(attributes, k) AS VARCHAR)))) AS avg_len
  FROM (SELECT attributes, unnest(json_keys(attributes)) AS k FROM r)
  GROUP BY k ORDER BY avg_len * n DESC LIMIT 20
  SQL

Output caps: at most 1000 rows are printed unless -limit says more (at most
100000). Each value is cut to 500 bytes (-max-cell; a cut value ends
"…[+N bytes]") and rows past about 64 KiB of output are left out
(-max-bytes), so a stray raw or attributes column can't flood the terminal.
0 turns a cap off, and with -o both are off unless given; a note on stderr
says when rows or values were cut.

A query is stopped after 10 s; -timeout allows up to 60 s. While it runs it
holds up the day's archiving, and the page and other queries wait behind
that, so narrow a slow query before lengthening it: name fewer columns, and
bound seq, which skips older records unread. seq >> 32 is the day a record
arrived (seq counts from 0 each day), so this reads today's spans only;
subtract from the day to reach back further:
  loghorn query -sql 'SELECT name, count(*) AS n FROM spans WHERE seq >= ((SELECT max(seq) FROM spans) >> 32) << 32 GROUP BY ALL ORDER BY n DESC LIMIT 10'
A "time" range skips older records unread too.
`

const runsHelp = `loghorn help runs: read one run's or one worktree's records

query (and ui) read the focus of the git checkout they run in: inside one, a
URL with no focus (and -focus unset) reads the checkout's workspace, all
runs, and a note on stderr names it; -focus run=all reads every workspace.
-focus host=…,branch=…,run=<key> narrows a URL's query; -focus env=dev/test
reads only test records (those with a test.* key), env=dev/app the others,
env=* both.
'loghorn here' shows the focus of the current directory.

In SQL, loghorn.runs has one row per run, lane and environment (key, app_key,
env_key, service, env, host, repo, branch, "commit", pid, first_time,
last_time, duration_ms, records, instances, is_test, test_run, test_run_key),
as the page's Runs mode lists them; key is what -focus run= takes, and
is_test is true when one of the run's records has a test.* (or
otel.resource.test.*) key. A run's key is
run:<value> for an app's run attribute, else test:<test_run> for a test
process with a test run (the first of cicd.pipeline.run.id, test.run.id,
test.run_id and the id of the loghorn run it ran under), else the instance's
own key; test_run_key is test:<test_run> on every row that has one, else key.
loghorn.instances indexes the identity columns: one row per instance,
process, launch or group, with run_key, its first and last time and its
record count.

A worktree's runs other than test runs, a run's spans by its key, and the
spans of the worktree's latest run:
  loghorn query -sql 'SELECT key, service, "commit", first_time, records FROM loghorn.runs WHERE branch = '\''fix-bids'\'' AND NOT is_test ORDER BY last_time DESC LIMIT 10'
  loghorn query -focus run=<key> '/?q={"app":"shop","source":"otel","range":{"from":"all"}}'
  loghorn query -sql @- <<'SQL'
  SELECT s.seq, s."time", s.message FROM spans s
  WHERE s."service.instance.id" IN (SELECT key FROM loghorn.instances WHERE kind = 'instance' AND run_key = (SELECT run_key FROM loghorn.instances WHERE branch = 'fix-bids' ORDER BY last_time DESC LIMIT 1))
  SQL
The join covers instance rows only; 'loghorn query -focus … -to-sql URL'
prints the exact filter for a focus.
`

const favoritesHelp = `loghorn help favorites: favorites and field statistics in SQL

loghorn.favorites lists every favorite (id, name, description, scope, app_key,
source, where_sql, range_from, range_to, columns, url): source is the table to
query and where_sql the favorite's filter over it, ready to paste (NULL when
it cannot be written for every app).
  loghorn query -sql 'SELECT id, name, source, where_sql FROM loghorn.favorites'
favorites."<id>" is a view of each global favorite (built-ins included) with
pinned columns, its source filtered and cut to those columns; where OTel
renamed an attribute it holds both names, one of them empty. It has no range
and no focus, so add WHERE "time" ….

loghorn.fields counts each field path per arrival day, with its SQL name and
type. The most common span fields:
  loghorn query -sql @- <<'SQL'
  SELECT path, sum(n) AS n FROM loghorn.fields WHERE source = 'spans' GROUP BY ALL ORDER BY n DESC LIMIT 20
  SQL
`

const incidentHelp = `loghorn help incident: investigate an incident in SQL

Find the favorite, count by minute, break down, compare with a baseline,
then read samples. (loghorn help sql explains the tables.)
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
covers instance rows only; loghorn help runs):
  loghorn query -sql @- <<'SQL'
  SELECT f."time", f."http.route", f.duration_ms FROM favorites.slow_cart f
  WHERE f."time" >= now() - INTERVAL 1 DAY
    AND f."service.instance.id" IN (SELECT key FROM loghorn.instances WHERE kind = 'instance' AND run_key = (SELECT run_key FROM loghorn.instances WHERE branch = 'fix-bids' ORDER BY last_time DESC LIMIT 1))
  ORDER BY f.duration_ms DESC
  SQL
`
