package duckstore

import "github.com/jimbeveridge/loghorn/internal/schema"

// RunsFields are the fields of the runs source: loghorn.runs's columns, in
// order. They are fixed, not inferred.
var RunsFields = []schema.Field{
	{Path: "key", Type: schema.TString},
	{Path: "app_key", Type: schema.TString},
	{Path: "service", Type: schema.TString},
	{Path: "env", Type: schema.TString},
	{Path: "host", Type: schema.TString},
	{Path: "repo", Type: schema.TString},
	{Path: "branch", Type: schema.TString},
	{Path: "commit", Type: schema.TString},
	{Path: "pid", Type: schema.TInt},
	{Path: "first_time", Type: schema.TTimestamp},
	{Path: "last_time", Type: schema.TTimestamp},
	{Path: "duration_ms", Type: schema.TFloat},
	{Path: "records", Type: schema.TInt},
	{Path: "instances", Type: schema.TInt},
}

// runsSelect is the body of loghorn.runs: one row per app, run and lane
// (the run's instance, pid and launch rows grouped by query.LaneFacets,
// NULL a value of its own), as query.Lanes lists runs. A run whose rows lie
// in several lanes (a run attribute shared by several services) has a row
// in each, with that lane's bounds and counts. commit is the run's, over
// all its lanes: of its rows with a commit, the one with the lowest
// first_id (as query.pickThis). pid is the lane's pid when every row with
// one agrees, else NULL. Times are TIMESTAMPTZ and run_key is computed as
// in loghorn.instances. The view is unordered; read it ORDER BY last_time
// DESC NULLS LAST, key.
const runsSelect = `SELECT key, app_key, service, env, host, repo, branch, "commit", pid,
  CAST(timezone('UTC', first_time) AS TIMESTAMPTZ) AS first_time, CAST(timezone('UTC', last_time) AS TIMESTAMPTZ) AS last_time,
  CAST(epoch_us(last_time) - epoch_us(first_time) AS DOUBLE) / 1000 AS duration_ms, records, instances
FROM (
  SELECT run_key AS key, app_key, service, env, host, repo, branch, any_value(run_commit) AS "commit",
    CASE WHEN count(DISTINCT pid) = 1 THEN min(pid) END AS pid,
    min(first_time) AS first_time, max(last_time) AS last_time,
    CAST(sum(n) AS BIGINT) AS records, count(*) AS instances
  FROM (
    SELECT coalesce('run:' || run_value, key) AS run_key, app_key, host, repo, branch, env, service, pid, first_time, last_time, n,
      min_by("commit", first_id) FILTER (WHERE "commit" IS NOT NULL) OVER (PARTITION BY app_key, coalesce('run:' || run_value, key)) AS run_commit
    FROM ` + sessionSchema + `all_instances
    WHERE kind IN ('instance', 'pid', 'launch')
  )
  GROUP BY run_key, app_key, service, env, host, repo, branch
)`

// runsView is loghorn.runs (runsSelect).
const runsView = `CREATE VIEW memory.loghorn.runs AS
` + runsSelect
