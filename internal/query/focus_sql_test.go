package query

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/record"
)

// binder collects Cond's parameters.
type binder struct{ args []any }

func (b *binder) bind(v any) string { b.args = append(b.args, v); return "?" }

func TestCondShapes(t *testing.T) {
	var b binder
	if got := (&Resolved{Empty: true}).Cond(b.bind); got != "false" || len(b.args) != 0 {
		t.Errorf("Empty: %q %v", got, b.args)
	}
	// Rows with no times select nothing.
	untimed := &Resolved{Rows: []InstanceRow{{Kind: record.IndexInstance, Key: "i", App: "shop"}}}
	if got := untimed.Cond(b.bind); got != "false" {
		t.Errorf("untimed: %q", got)
	}

	r := &Resolved{From: hm(9, 0), To: hm(10, 0)}
	for i := range 2500 {
		r.Rows = append(r.Rows, InstanceRow{Kind: record.IndexInstance, Key: "i" + strconv.Itoa(i), App: "shop"})
	}
	pid := int64(42)
	day := 20409
	r.Rows = append(r.Rows,
		InstanceRow{Kind: record.IndexPid, Key: "pid:laptop:shop-api:42:7", App: "shop", Host: sp("laptop"), PID: &pid, FirstID: 7, LastID: 9},
		InstanceRow{Kind: record.IndexLaunch, Key: record.LaunchKey("L1", "shop", ""), App: "shop", FirstID: 1, LastID: 3},
		InstanceRow{Kind: record.IndexGroup, Key: "group:x", App: "shop", Env: sp("dev"), Day: &day, FirstID: 4, LastID: 5},
		InstanceRow{Kind: record.IndexGroup, Key: "group:untimed", App: "shop"}, // no day: no disjunct
	)
	b = binder{}
	got := r.Cond(b.bind)
	if n := strings.Count(got, `"service.instance.id" IN (`); n != 3 {
		t.Errorf("IN lists = %d; want 3", n)
	}
	if q := strings.Count(got, "?"); q != len(b.args) {
		t.Errorf("%d placeholders, %d args", q, len(b.args))
	}
	// Parameters follow the text: the window's two times come first.
	if b.args[0] != hm(9, 0).UnixNano() || b.args[1] != hm(10, 0).UnixNano() || b.args[2] != "i0" {
		t.Errorf("first args = %v", b.args[:3])
	}
	if strings.Count(got, "_app_key = ?") != 3 {
		t.Errorf("want one app cut per pid, launch and group row:\n%s", got)
	}
	if !strings.HasPrefix(got, "(_time BETWEEN ") {
		t.Errorf("the window does not come first: %.80s", got)
	}

	m, err := r.ModelCond()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(m, "?") || !strings.Contains(m, `"host.name" IS NOT DISTINCT FROM 'laptop'`) ||
		!strings.Contains(m, `"loghorn.run.id" = 'L1'`) || !strings.Contains(m, "seq BETWEEN 7 AND 9") ||
		!strings.Contains(m, `"time" BETWEEN TIMESTAMPTZ '2026-11-17T09:00:00Z'`) {
		t.Errorf("ModelCond:\n%.600s", m)
	}
	sub := &Resolved{From: hm(9, 0).Add(500), To: hm(10, 0).Add(500), Rows: r.Rows[:1]}
	m, err = sub.ModelCond()
	if err != nil || !strings.Contains(m, "'2026-11-17T09:00:00Z' AND TIMESTAMPTZ '2026-11-17T10:00:00.000001Z'") {
		t.Errorf("sub-microsecond bounds: %v\n%s", err, m)
	}
	if m, err := (&Resolved{Empty: true}).ModelCond(); m != "false" || err != nil {
		t.Errorf("Empty ModelCond = %q, %v", m, err)
	}
}

// condRec is a record of app shop at h:m (a negative h: no time) with fields
// as key, value pairs.
func condRec(seq, h, m int, kv ...any) record.Record {
	f := map[string]any{"message": "m"}
	for i := 0; i < len(kv); i += 2 {
		v := kv[i+1]
		if n, ok := v.(int); ok {
			v = json.Number(strconv.Itoa(n))
		}
		f[kv[i].(string)] = v
	}
	var at time.Time
	if h >= 0 {
		at = hm(h, m)
	}
	return record.Record{Seq: seq, Time: at, AppKey: "shop", Fields: f, Raw: []byte("m")}
}

// instanceRows reads all_instances.
func instanceRows(t *testing.T, db *sql.DB) []InstanceRow {
	t.Helper()
	rows, err := db.Query(`SELECT kind, key, app_key, env_key, host, repo, branch, env, service, "commit", pid, run_value, day,
		first_time, last_time, first_id, last_id, n FROM memory.main.all_instances`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	str := func(s sql.NullString) *string {
		if !s.Valid {
			return nil
		}
		return &s.String
	}
	var out []InstanceRow
	for rows.Next() {
		var r InstanceRow
		var app, envKey, host, repo, branch, env, service, commit, run sql.NullString
		var pid sql.NullInt64
		var day sql.NullInt32
		var first, last sql.NullTime
		if err := rows.Scan(&r.Kind, &r.Key, &app, &envKey, &host, &repo, &branch, &env, &service, &commit, &pid, &run, &day,
			&first, &last, &r.FirstID, &r.LastID, &r.N); err != nil {
			t.Fatal(err)
		}
		r.App, r.EnvKey = app.String, envKey.String
		r.Host, r.Repo, r.Branch, r.Env, r.Service, r.Commit, r.RunValue = str(host), str(repo), str(branch), str(env), str(service), str(commit), str(run)
		if pid.Valid {
			r.PID = &pid.Int64
		}
		if day.Valid {
			d := int(day.Int32)
			r.Day = &d
		}
		if first.Valid {
			r.First, r.Last = first.Time.UTC(), last.Time.UTC()
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// condFixture is the records of TestCondSelects: instances, pids, a launch
// and groups of app shop.
func condFixture() []record.Record {
	const res = "otel.resource."
	ws := []any{res + "host.name", "laptop", res + "vcs.ref.head.name", "main"}
	with := func(kv ...any) []any { return append(append([]any{}, ws...), kv...) }
	recs := []record.Record{
		condRec(1, 10, 0, with(res+"service.instance.id", "I1", res+"service.name", "shop-api")...),
		condRec(2, 10, 1, with(res+"service.instance.id", "I2", res+"service.name", "shop-api")...),
		condRec(3, 10, 2, with(res+"process.pid", 101, res+"service.name", "shop-worker")...),
		condRec(4, 10, 3, with(res+"process.pid", 101, res+"service.name", "shop-worker")...),
		// The same pid and service on another host.
		condRec(5, 10, 2, res+"host.name", "other", res+"process.pid", 101, res+"service.name", "shop-worker"),
		condRec(6, 10, 4, with(record.RunIDField, "L1", res+"service.name", "shop-api")...),
		condRec(7, 10, 5, with(res+"deployment.environment.name", "staging")...),
		condRec(8, 10, 6, with(res+"deployment.environment.name", "dev")...),
		// A top-level host does not hide the resource's.
		condRec(9, 10, 7, res+"deployment.environment.name", "staging", "host.name", "x", res+"host.name", "laptop", res+"vcs.ref.head.name", "main"),
		// The next day.
		condRec(10, 34, 0, with(res+"deployment.environment.name", "staging")...),
		condRec(11, -1, 0, with(res+"deployment.environment.name", "staging")...), // untimed
	}
	return recs
}

func TestCondSelects(t *testing.T) {
	recs := condFixture()
	b := newBackend(t, recs)
	rows := instanceRows(t, b.DB())
	keyOf := func(kind, host string) string {
		for _, r := range rows {
			if r.Kind == kind && (host == "" || (r.Host != nil && *r.Host == host)) {
				return r.Key
			}
		}
		t.Fatalf("no %s row on %q in %+v", kind, host, rows)
		return ""
	}
	ids := func(r *Resolved) []int64 {
		t.Helper()
		var bd binder
		q := "SELECT _id FROM memory.main.all_records WHERE " + r.Cond(bd.bind) + " ORDER BY _id"
		rs, err := b.DB().Query(q, bd.args...)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		defer rs.Close()
		out := []int64{}
		for rs.Next() {
			var id int64
			if err := rs.Scan(&id); err != nil {
				t.Fatal(err)
			}
			out = append(out, id)
		}
		return out
	}
	now := hm(40, 0)
	cases := []struct {
		name string
		f    Focus
		want []int64
	}{
		{"instance", Focus{Run: "I1"}, []int64{1}},
		{"pid", Focus{Run: keyOf(record.IndexPid, "laptop")}, []int64{3, 4}},
		{"pid other host", Focus{Run: keyOf(record.IndexPid, "other")}, []int64{5}},
		{"launch", Focus{Run: record.LaunchKey("L1", "shop", "shop-api")}, []int64{6}},
		// Groups (no service): staging 7 and 9, dev 8, and the next day's 10.
		{"groups", Focus{Constraints: map[Facet]*string{FacetService: nil}, Run: RunAll}, []int64{7, 8, 9, 10}},
		{"groups dev/app", Focus{Constraints: map[Facet]*string{FacetService: nil, FacetEnv: sp(record.EnvDevApp)}, Run: RunAll}, []int64{7, 8, 9, 10}},
		{"groups dev/test", Focus{Constraints: map[Facet]*string{FacetService: nil, FacetEnv: sp(record.EnvDevTest)}, Run: RunAll}, []int64{}},
		{"workspace all", Focus{Constraints: map[Facet]*string{FacetHost: sp("laptop"), FacetBranch: sp("main")}, Run: RunAll},
			[]int64{1, 2, 3, 4, 6, 7, 8, 9, 10}},
		{"nothing", Focus{Constraints: map[Facet]*string{FacetHost: sp("nowhere")}, Run: RunAll}, []int64{}},
	}
	for _, c := range cases {
		c.f.App = "shop"
		r := Resolve(c.f, rows, now)
		if got := ids(r); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: ids %v; want %v (rows %s)", c.name, got, c.want, fmt.Sprint(keys(r.Rows)))
		}
	}
}
