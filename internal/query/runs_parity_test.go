package query

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/duckstore"
	"github.com/jimbeveridge/loghorn/internal/record"
)

// viewRun is one row of loghorn.runs.
type viewRun struct {
	key, app                                 string
	service, env, host, repo, branch, commit *string
	pid                                      *int64
	first, last                              time.Time
	duration                                 *float64
	records, instances                       int64
	testRunKey                               string
}

// laneRunKey is a (lane, run key) pair as text, NULL distinct from "".
func laneRunKey(facets map[Facet]*string, key string) string {
	var b strings.Builder
	for _, f := range LaneFacets {
		if v := facets[f]; v == nil {
			b.WriteString("<null>")
		} else {
			b.WriteString(fmt.Sprintf("%q", *v))
		}
		b.WriteString("|")
	}
	return b.String() + key
}

// TestRunsMatchLanes: loghorn.runs has one row per (lane, run) that
// query.Lanes lists, with the lane's own bounds and counts and the run's
// commit (over all its lanes, as pickThis picks it).
func TestRunsMatchLanes(t *testing.T) {
	e, err := duckstore.OpenMemory(config.Input{}, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	e.SetRunAttrs(map[string]string{"shop": "acme.run.id"})
	t0 := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	day := int(t0.Unix() / 86400)
	n := 0
	add := func(app string, at time.Duration, kv ...any) {
		f := map[string]any{"message": "m"}
		for i := 0; i < len(kv); i += 2 {
			v := kv[i+1]
			if p, ok := v.(int); ok {
				v = json.Number(fmt.Sprint(p))
			}
			f[kv[i].(string)] = v
		}
		n++
		e.Add(record.Record{Time: t0.Add(at), AppKey: app, Fields: f, Seq: day<<32 + n})
	}
	lane := func(service, branch string, more ...any) []any {
		kv := []any{"otel.resource.host.name", "laptop", "otel.resource.vcs.repository.url.full", "git@github.com:me/shop.git",
			"otel.resource.service.name", service}
		if branch != "" {
			kv = append(kv, "otel.resource.vcs.ref.head.name", branch, "otel.resource.deployment.environment.name", "dev")
		}
		return append(kv, more...)
	}
	inst := func(id, commit string) []any {
		kv := []any{"otel.resource.service.instance.id", id}
		if commit != "" {
			kv = append(kv, "otel.resource.vcs.ref.head.revision", commit)
		}
		return kv
	}
	// Two instance runs in one lane, on different commits.
	add("shop", 0, lane("shop-api", "fix-bids", inst("A", "c1")...)...)
	add("shop", time.Minute, lane("shop-api", "fix-bids", inst("A", "c1")...)...)
	add("shop", 5*time.Minute, lane("shop-api", "fix-bids", inst("B", "c2")...)...)
	// A pid session.
	add("shop", 2*time.Minute, lane("shop-api", "main", "process.pid", 101, "otel.resource.vcs.ref.head.revision", "c3")...)
	add("shop", 3*time.Minute, lane("shop-api", "main", "process.pid", 101)...)
	// A launch.
	add("shop", 4*time.Minute, lane("cli", "fix-bids", record.RunIDField, "R")...)
	// Run L across two lanes (services api and worker): its commit is c1,
	// from its lowest first_id, though the worker lane only has c9.
	add("shop", 6*time.Minute, lane("api", "fix-bids", append(inst("L-api", "c1"), "acme.run.id", "L")...)...)
	add("shop", 7*time.Minute, lane("worker", "fix-bids", append(inst("L-worker", "c9"), "acme.run.id", "L")...)...)
	add("shop", 8*time.Minute, lane("api", "fix-bids", append(inst("L-api2", ""), "acme.run.id", "L")...)...)
	add("shop", 9*time.Minute, lane("worker", "fix-bids", append(inst("L-worker", "c9"), "acme.run.id", "L")...)...)
	// NULL branch and env, and no commit.
	add("shop", 10*time.Minute, lane("shop-api", "", inst("N", "")...)...)
	// One test run (test:T1) of two processes, by test.run.id; a test
	// process with no test run (its own key); a process that is not a test
	// but has a loghorn run id (its own key, test_run_key test:R2).
	add("shop", 13*time.Minute, lane("shop-api", "fix-bids", append(inst("T-a", "c1"), "test.case.name", "TestA", "test.run.id", "T1")...)...)
	add("shop", 14*time.Minute, lane("shop-api", "fix-bids", append(inst("T-b", ""), "test.case.name", "TestB", "otel.resource.test.run.id", "T1")...)...)
	add("shop", 15*time.Minute, lane("shop-api", "main", append(inst("T-c", ""), "test.suite.name", "cart")...)...)
	add("shop", 16*time.Minute, lane("shop-api", "main", append(inst("NT", ""), record.RunIDField, "R2")...)...)
	// A group row (not a run), and another app's run.
	add("shop", 11*time.Minute, "otel.resource.host.name", "laptop")
	add("web", 12*time.Minute, lane("web", "fix-bids", inst("W", "c1")...)...)
	if !e.Sync(5 * time.Second) {
		t.Fatal("sync timed out")
	}

	rows := readInstanceRows(t, e.DB())
	if !hasKind(rows, record.IndexGroup) || !hasKind(rows, record.IndexPid) || !hasKind(rows, record.IndexLaunch) {
		t.Fatalf("the fixture lacks a group, pid or launch row: %+v", rows)
	}
	// The view lists every run, test or not: Lanes lists the app's runs
	// in the App scope and the test runs in the Tests scope.
	lanes := Lanes(Focus{App: "shop", Run: RunAll}, rows, t0.Add(time.Hour))
	lanes = append(lanes, Lanes(Focus{App: "shop", Run: RunAll, Tests: TestsOnly}, rows, t0.Add(time.Hour))...)

	var got map[string]viewRun
	core, views := duckstore.ModelDDL(duckstore.Model{})
	if err := e.WithModel(context.Background(), core, views, func() error {
		got = readRunsView(t, e.DB(), "shop")
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	want := map[string]Run{}
	multi := map[string]int{} // lanes per run key
	for _, l := range lanes {
		for _, r := range l.Runs {
			want[laneRunKey(l.Facets, r.Key)] = r
			multi[r.Key]++
		}
	}
	if multi["run:L"] != 2 {
		t.Fatalf("Lanes lists run:L in %d lanes, want 2", multi["run:L"])
	}
	if multi["test:T1"] != 1 || multi["T-c"] != 1 || multi["NT"] != 1 {
		t.Fatalf("Lanes lists test:T1 %d times, T-c %d, NT %d; want once each", multi["test:T1"], multi["T-c"], multi["NT"])
	}
	var gk, wk []string
	for k := range got {
		gk = append(gk, k)
	}
	for k := range want {
		wk = append(wk, k)
	}
	sort.Strings(gk)
	sort.Strings(wk)
	if strings.Join(gk, "\n") != strings.Join(wk, "\n") {
		t.Fatalf("(lane, key) pairs\n view  %q\n Lanes %q", gk, wk)
	}
	for k, w := range want {
		g := got[k]
		if !eqStr(g.commit, w.Commit) {
			t.Errorf("%s: commit %v, want %v", k, deref(g.commit), deref(w.Commit))
		}
		// The lane's own part of the run, from the index rows.
		var first, last time.Time
		var recs, insts int64
		for _, r := range instancesOf(rows) {
			if r.App != "shop" || r.RunKey() != w.Key || laneRunKey(r.laneFacets(), r.RunKey()) != k {
				continue
			}
			if !r.First.IsZero() && (first.IsZero() || r.First.Before(first)) {
				first = r.First
			}
			if r.Last.After(last) {
				last = r.Last
			}
			recs += r.N
			insts++
		}
		if !g.first.Equal(first) || !g.last.Equal(last) || g.records != recs || g.instances != insts {
			t.Errorf("%s: view %v..%v n=%d i=%d, lane part %v..%v n=%d i=%d", k, g.first, g.last, g.records, g.instances, first, last, recs, insts)
		}
		if multi[w.Key] == 1 && (!g.first.Equal(w.First) || !g.last.Equal(w.Last) || g.records != w.N || g.instances != int64(w.Instances)) {
			t.Errorf("%s: view %v..%v n=%d i=%d, Run %v..%v n=%d i=%d", k, g.first, g.last, g.records, g.instances, w.First, w.Last, w.N, w.Instances)
		}
		if g.duration == nil || *g.duration != float64(g.last.Sub(g.first).Milliseconds()) {
			t.Errorf("%s: duration_ms %v, want %v", k, g.duration, g.last.Sub(g.first).Milliseconds())
		}
	}
	// Spot checks: the run-wide commit of run:L in both lanes, NULL facets,
	// and the pid.
	for k, g := range got {
		switch {
		case g.key == "run:L" && deref(g.commit) != "c1":
			t.Errorf("%s: commit %s, want c1", k, deref(g.commit))
		case g.key == "N" && (g.branch != nil || g.env != nil || g.commit != nil):
			t.Errorf("N: branch %v env %v commit %v, want NULL", g.branch, g.env, g.commit)
		case g.key == "test:T1" && (g.instances != 2 || g.testRunKey != g.key || deref(g.commit) != "c1"):
			t.Errorf("%s: instances %d test_run_key %s commit %s, want 2, the key, c1", k, g.instances, g.testRunKey, deref(g.commit))
		case g.key == "NT" && g.testRunKey != "test:R2":
			t.Errorf("NT: test_run_key %s, want test:R2", g.testRunKey)
		case g.key == "T-c" && g.testRunKey != "T-c":
			t.Errorf("T-c: test_run_key %s, want its key", g.testRunKey)
		case strings.HasPrefix(g.key, "pid:") && (g.pid == nil || *g.pid != 101):
			t.Errorf("%s: pid %v, want 101", k, g.pid)
		case !strings.HasPrefix(g.key, "pid:") && g.pid != nil:
			t.Errorf("%s: pid %d, want NULL", k, *g.pid)
		}
	}
}

func deref(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func hasKind(rows []InstanceRow, kind string) bool {
	for _, r := range rows {
		if r.Kind == kind {
			return true
		}
	}
	return false
}

func nullS(s sql.NullString) *string {
	if !s.Valid {
		return nil
	}
	return &s.String
}

// readInstanceRows reads every row of the instance index.
func readInstanceRows(t *testing.T, db *sql.DB) []InstanceRow {
	t.Helper()
	rows, err := db.Query(`SELECT kind, key, app_key, host, repo, branch, env, service, "commit", pid, run_value, day,
		first_time, last_time, first_id, last_id, n, test, test_run FROM memory.main.all_instances`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []InstanceRow
	for rows.Next() {
		var r InstanceRow
		var app, host, repo, branch, env, service, commit, run, testRun sql.NullString
		var pid sql.NullInt64
		var day sql.NullInt32
		var first, last sql.NullTime
		if err := rows.Scan(&r.Kind, &r.Key, &app, &host, &repo, &branch, &env, &service, &commit, &pid, &run, &day,
			&first, &last, &r.FirstID, &r.LastID, &r.N, &r.Test, &testRun); err != nil {
			t.Fatal(err)
		}
		r.TestRun = nullS(testRun)
		r.App = app.String
		r.Host, r.Repo, r.Branch, r.Env, r.Service, r.Commit, r.RunValue = nullS(host), nullS(repo), nullS(branch), nullS(env), nullS(service), nullS(commit), nullS(run)
		if pid.Valid {
			r.PID = &pid.Int64
		}
		if day.Valid {
			d := int(day.Int32)
			r.Day = &d
		}
		if first.Valid {
			r.First = first.Time.UTC()
		}
		if last.Valid {
			r.Last = last.Time.UTC()
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// readRunsView reads app's rows of loghorn.runs, by (lane, key).
func readRunsView(t *testing.T, db *sql.DB, app string) map[string]viewRun {
	t.Helper()
	rows, err := db.Query(`SELECT key, app_key, service, env, host, repo, branch, "commit", pid, first_time, last_time,
		duration_ms, records, instances, test_run_key FROM loghorn.runs WHERE app_key = ?`, app)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]viewRun{}
	for rows.Next() {
		var r viewRun
		var service, env, host, repo, branch, commit sql.NullString
		var pid sql.NullInt64
		var first, last sql.NullTime
		var dur sql.NullFloat64
		if err := rows.Scan(&r.key, &r.app, &service, &env, &host, &repo, &branch, &commit, &pid, &first, &last,
			&dur, &r.records, &r.instances, &r.testRunKey); err != nil {
			t.Fatal(err)
		}
		r.service, r.env, r.host, r.repo, r.branch, r.commit = nullS(service), nullS(env), nullS(host), nullS(repo), nullS(branch), nullS(commit)
		if pid.Valid {
			r.pid = &pid.Int64
		}
		if first.Valid {
			r.first = first.Time.UTC()
		}
		if last.Valid {
			r.last = last.Time.UTC()
		}
		if dur.Valid {
			r.duration = &dur.Float64
		}
		facets := map[Facet]*string{FacetHost: r.host, FacetRepo: r.repo, FacetBranch: r.branch, FacetEnv: r.env, FacetService: r.service}
		k := laneRunKey(facets, r.key)
		if _, dup := out[k]; dup {
			t.Errorf("loghorn.runs has %s twice", k)
		}
		out[k] = r
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
