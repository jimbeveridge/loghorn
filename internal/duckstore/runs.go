package duckstore

import (
	"encoding/json"
	"strings"

	"github.com/jimbeveridge/loghorn/internal/record"
	"github.com/jimbeveridge/loghorn/internal/schema"
)

// RunsFields are the fields of the runs source: loghorn.runs's columns, in
// order, each with its default visualizer (times local, numbers formatted,
// pid plain). They are fixed, not inferred.
var RunsFields = runsFields(
	"key", schema.TString,
	"app_key", schema.TString,
	"env_key", schema.TString,
	"service", schema.TString,
	"env", schema.TString,
	"host", schema.TString,
	"repo", schema.TString,
	"branch", schema.TString,
	"commit", schema.TString,
	"pid", schema.TInt,
	"first_time", schema.TTimestamp,
	"last_time", schema.TTimestamp,
	"duration_ms", schema.TFloat,
	"records", schema.TInt,
	"instances", schema.TInt,
	"is_test", schema.TBool,
	"test_run", schema.TString,
	"test_run_key", schema.TString,
)

// ShortColumnWidth is the default width in px of the commit and key columns:
// 10 characters of the table's cell font (12.5px monospace, 7.526px each as
// measured in the browser) plus the cell's 10px right padding, so the
// 8-character short id fills the column. At this width the page shows the
// first 8 characters of the value.
const ShortColumnWidth = 86

// runsFields makes RunsFields from path, type pairs.
func runsFields(pt ...any) []schema.Field {
	fs := make([]schema.Field, 0, len(pt)/2)
	for i := 0; i+1 < len(pt); i += 2 {
		p, t := pt[i].(string), pt[i+1].(schema.Type)
		f := schema.Field{Path: p, Type: t, Visualizer: schema.DefaultVisualizer(p, t)}
		if p == "commit" || p == "key" {
			f.Width = ShortColumnWidth
		}
		fs = append(fs, f)
	}
	return fs
}

// runsSelect is the body of loghorn.runs: one row per app, run and lane
// (the run's instance, pid and launch rows grouped by query.LaneFacets,
// NULL a value of its own), as query.Lanes lists runs. A run whose rows lie
// in several lanes (a run attribute shared by several services) has a row
// in each, with that lane's bounds and counts. commit is the run's, over
// all its lanes: of its rows with a commit, the one with the lowest
// first_id (as query.pickThis). pid is the lane's pid when every row with
// one agrees, else NULL. is_test is true when any of the lane's rows is a
// test row (_instances.test). test_run is the lane's test run id (of its
// rows with one, the lowest first_id's), test or not, and test_run_key
// "test:" and it, else the run's key (never NULL), so grouping by it
// collapses one test invocation, or one loghorn run, to a row. Times are
// TIMESTAMPTZ and the run key is runKeySQL, as in loghorn.instances. The
// view is unordered; read it ORDER BY last_time DESC NULLS LAST, key.
const runsSelect = `SELECT key, app_key, env_key, service, env, host, repo, branch, "commit", pid,
  CAST(timezone('UTC', first_time) AS TIMESTAMPTZ) AS first_time, CAST(timezone('UTC', last_time) AS TIMESTAMPTZ) AS last_time,
  CAST(epoch_us(last_time) - epoch_us(first_time) AS DOUBLE) / 1000 AS duration_ms, records, instances, is_test,
  test_run, coalesce('test:' || test_run, key) AS test_run_key
FROM (
  SELECT run_key AS key, app_key, env_key, service, env, host, repo, branch, any_value(run_commit) AS "commit",
    CASE WHEN count(DISTINCT pid) = 1 THEN min(pid) END AS pid,
    min(first_time) AS first_time, max(last_time) AS last_time,
    CAST(sum(n) AS BIGINT) AS records, count(*) AS instances, coalesce(bool_or(test), false) AS is_test,
    min_by(test_run, first_id) FILTER (WHERE test_run IS NOT NULL) AS test_run
  FROM (
    SELECT ` + runKeySQL + ` AS run_key, app_key, env_key, host, repo, branch, env, service, pid, first_time, last_time, n, test, test_run, first_id,
      min_by("commit", first_id) FILTER (WHERE "commit" IS NOT NULL) OVER (PARTITION BY app_key, ` + runKeySQL + `) AS run_commit
    FROM ` + sessionSchema + `all_instances
    WHERE kind IN ('instance', 'pid', 'launch')
  )
  GROUP BY run_key, app_key, env_key, service, env, host, repo, branch
)`

// runsRelation is loghorn.runs (runsSelect) with all_records' columns, as
// Relation reads them for the runs source: _id numbers the rows in the
// order (last_time NULLS FIRST, key, app_key, then the lane's facets NULLS
// FIRST), stable within one statement; _time is last_time and _first
// first_time (TIMESTAMP_NS, UTC); _raw and attributes are the row as its
// JSON object (record.RunsJSONSQL). _test is is_test and _env env_key (the model's environment), for the cond of a
// focus's Tests scope (query.Focus.RunsCond).
const runsRelation = `SELECT row_number() OVER (ORDER BY last_time ASC NULLS FIRST, key ASC, app_key ASC, env_key ASC, service ASC NULLS FIRST, env ASC NULLS FIRST, host ASC NULLS FIRST, repo ASC NULLS FIRST, branch ASC NULLS FIRST) AS _id,
  CAST(timezone('UTC', last_time) AS TIMESTAMP_NS) AS _time, false AS _time_inherited, app_key AS _app_key, '` + record.SourceRuns + `' AS _source,
  encode(_j) AS _raw, CAST(_j AS JSON) AS attributes, CAST(timezone('UTC', first_time) AS TIMESTAMP_NS) AS _first,
  is_test AS _test, env_key AS _env
FROM (SELECT *, ` + record.RunsJSONSQL + ` AS _j FROM (` + runsSelect + `))`

// runsRecord is the record a runs row (its JSON object, raw) stands for:
// its columns as Fields, NULL left out, numbers as json.Number and times
// as their RFC 3339 text.
func runsRecord(raw string) record.Record {
	f := map[string]any{}
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	var m map[string]any
	if d.Decode(&m) == nil {
		for k, v := range m {
			if v != nil {
				f[k] = v
			}
		}
	}
	return record.Record{Source: record.SourceRuns, Fields: f, Raw: []byte(raw)}
}

// runsView is loghorn.runs (runsSelect).
const runsView = `CREATE VIEW memory.loghorn.runs AS
` + runsSelect
