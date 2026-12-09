package query

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/record"
)

// testInst is a test instance row of the fixtures' workspace with test run
// run ("" for none).
func testInst(key, run string, first, last time.Time) InstanceRow {
	r := inst(key, "shop-api", first, last)
	r.Test = true
	if run != "" {
		r.TestRun = sp(run)
	}
	return r
}

// TestRunKeyTestRun: a test row with a test run is in run test:<id>; a run
// attribute wins over it; a row that is not a test keeps its own key even
// with a test run (its loghorn run id).
func TestRunKeyTestRun(t *testing.T) {
	a := testInst("a", "T1", hm(9, 0), hm(9, 5))
	plain := inst("p", "shop-api", hm(9, 0), hm(9, 5))
	plain.TestRun = sp("R2")
	attr := testInst("x", "T1", hm(9, 0), hm(9, 5))
	attr.RunValue = sp("v")
	none := testInst("n", "", hm(9, 0), hm(9, 5))
	for _, c := range []struct {
		r    InstanceRow
		want string
	}{{a, "test:T1"}, {plain, "p"}, {attr, "run:v"}, {none, "n"}} {
		if got := c.r.RunKey(); got != c.want {
			t.Errorf("%s: RunKey %q, want %q", c.r.Key, got, c.want)
		}
	}
}

// envFocus is f with env constrained to env.
func envFocus(f Focus, env string) Focus {
	if f.Constraints == nil {
		f.Constraints = map[Facet]*string{}
	}
	f.Constraints[FacetEnv] = &env
	return f
}

// TestFocusOldKeys: tests=only reads as env dev/test unless an env is given;
// env= and env=* are no constraint; -focus refuses tests=; env is never
// NULL; tests is never written.
func TestFocusOldKeys(t *testing.T) {
	v, err := FocusFromValues(url.Values{"run": {"all"}, "tests": {"only"}})
	if err != nil || v == nil || v.Env() != record.EnvDevTest {
		t.Errorf("tests=only: %+v, %v", v, err)
	}
	v, err = FocusFromValues(url.Values{"run": {"all"}, "tests": {"only"}, "env": {"dev/app"}})
	if err != nil || v == nil || v.Env() != record.EnvDevApp {
		t.Errorf("tests=only with env: %+v, %v", v, err)
	}
	if v, _ = FocusFromValues(url.Values{"run": {"all"}, "tests": {"yes"}}); v == nil || v.Env() != "" {
		t.Errorf("tests=yes: %+v; want no env", v)
	}
	for _, e := range []string{"*", ""} {
		v, err = FocusFromValues(url.Values{"env": {e}})
		if _, has := v.Constraints[FacetEnv]; err != nil || v == nil || v.Env() != "" || has {
			t.Errorf("env=%q: %+v, %v; want no env constraint", e, v, err)
		}
	}
	for _, c := range []struct{ js, env string }{
		{`{"run":"all","tests":"only"}`, record.EnvDevTest},
		{`{"tests":"only","env":"dev/app"}`, record.EnvDevApp},
		{`{"tests":"all"}`, ""},
		{`{"env":"*"}`, ""},
		{`{"env":""}`, ""},
	} {
		var f Focus
		if err := json.Unmarshal([]byte(c.js), &f); err != nil || f.Env() != c.env || f.Validate() != nil {
			t.Errorf("%s: %+v, %v; want env %q", c.js, f, err, c.env)
		}
		if _, has := f.Constraints[FacetEnv]; has != (c.env != "") {
			t.Errorf("%s: constraints %v", c.js, f.Constraints)
		}
	}
	var null Focus
	if err := json.Unmarshal([]byte(`{"env":null}`), &null); err != nil {
		t.Fatal(err)
	}
	if err := null.Validate(); err == nil || !strings.Contains(err.Error(), "env: want an environment") {
		t.Errorf("env null: Validate %v", err)
	}
	if err := (Focus{Constraints: map[Facet]*string{FacetEnv: nil}}).Validate(); err == nil || !strings.Contains(err.Error(), "env: want an environment") {
		t.Errorf("FacetEnv nil: Validate %v", err)
	}
	if _, err := ParseFocusFlag("tests=only"); err == nil || !strings.Contains(err.Error(), "tests= was removed: use env=dev/test") {
		t.Errorf("-focus tests=only: %v", err)
	}
	fl, err := ParseFocusFlag("env=dev/test,branch=main")
	if err != nil || fl.Env() != record.EnvDevTest || *fl.Constraints[FacetBranch] != "main" {
		t.Errorf("-focus env=dev/test: %+v, %v", fl, err)
	}
	if s := fl.String(); s != "branch=main env=dev/test run=all" {
		t.Errorf("String %q", s)
	}
	for _, s := range []string{"env=*", "env=", "env=dev/app,env=*"} {
		fl, err := ParseFocusFlag(s)
		if _, has := fl.Constraints[FacetEnv]; err != nil || has {
			t.Errorf("-focus %s: %+v, %v; want no env constraint", s, fl, err)
		}
	}
	f := envFocus(Focus{Run: RunAll}, record.EnvDevTest)
	vals := f.Values()
	if vals.Get("env") != "dev/test" || vals.Has("tests") {
		t.Errorf("Values %v", vals)
	}
	if b, err := json.Marshal(f); err != nil || string(b) != `{"env":"dev/test","run":"all"}` {
		t.Errorf("marshal %s, %v", b, err)
	}
	if strings.Contains(f.Key(), "tests") || !strings.Contains(f.Key(), `env="dev/test"`) {
		t.Errorf("Key %q", f.Key())
	}
}

// TestRunsCondEnv: a runs query keeps its focus's env as a literal; no
// focus or no env keeps every run. OnlyEnv keeps the app and the env.
func TestRunsCondEnv(t *testing.T) {
	if c := (*Focus)(nil).RunsCond("env_key"); c != "" {
		t.Errorf("nil focus %q", c)
	}
	if c := (&Focus{App: "shop"}).RunsCond("env_key"); c != "" {
		t.Errorf("no env %q", c)
	}
	f := envFocus(Focus{App: "shop"}, "it's")
	if c := f.RunsCond("env_key"); c != `env_key = 'it''s'` {
		t.Errorf("env %q", c)
	}
	full := envFocus(WorkspaceFocus("shop", sp("h"), nil, sp("b")), record.EnvDevTest)
	full.Run = "run:x"
	if o := full.OnlyEnv(); o.App != "shop" || o.Run != RunAll || len(o.Constraints) != 1 || o.Env() != record.EnvDevTest {
		t.Errorf("OnlyEnv %+v", o)
	}
	if o := (Focus{App: "shop", Run: RunThis}).OnlyEnv(); o.Constraints != nil || o.Run != RunAll {
		t.Errorf("OnlyEnv without env %+v", o)
	}
	if FacetEnv.Column() != "env_key" || FacetEnv.Attr() != "" {
		t.Errorf("FacetEnv column %q attr %q", FacetEnv.Column(), FacetEnv.Attr())
	}
}

// envRows: I1 split between dev/app and dev/test (one key, a row per env),
// I2 only dev/test.
func envRows() []InstanceRow {
	i1a := inst("I1", "shop-api", hm(9, 0), hm(9, 30))
	i1a.EnvKey = record.EnvDevApp
	i1t := inst("I1", "shop-api", hm(9, 10), hm(9, 20))
	i1t.EnvKey, i1t.Test = record.EnvDevTest, true
	i2 := inst("I2", "shop-api", hm(9, 40), hm(9, 50))
	i2.EnvKey, i2.Test = record.EnvDevTest, true
	return []InstanceRow{i1a, i1t, i2}
}

// TestResolveEnv: an env keeps only its rows; none keeps all; the window is
// the kept rows' bounds; a split process is one run of one instance.
func TestResolveEnv(t *testing.T) {
	rows := envRows()
	now := hm(10, 0)
	r := Resolve(envFocus(Focus{App: "shop"}, record.EnvDevTest), rows, now)
	if len(r.Rows) != 2 || r.Rows[0].EnvKey != record.EnvDevTest || r.Rows[1].Key != "I2" {
		t.Errorf("dev/test rows %+v", r.Rows)
	}
	if !r.From.Equal(hm(9, 10)) || !r.To.Equal(hm(9, 50)) {
		t.Errorf("dev/test window %v..%v", r.From, r.To)
	}
	all := Resolve(Focus{App: "shop"}, rows, now)
	if len(all.Rows) != 3 || !all.From.Equal(hm(9, 0)) || !all.To.Equal(hm(9, 50)) {
		t.Errorf("all envs %+v", all)
	}
	for _, l := range Lanes(Focus{App: "shop"}, rows, now) {
		for _, run := range l.Runs {
			if run.Key == "I1" && (run.Instances != 1 || run.N != 20) {
				t.Errorf("split I1 run %+v; want 1 instance of 20 records", run)
			}
		}
	}
}

// TestCondEnv: an env focus cuts by _env right after the window, binding
// its value, and a split process's id is listed once; ModelCond writes the
// env as a literal over env_key.
func TestCondEnv(t *testing.T) {
	rows := envRows()
	f := envFocus(Focus{App: "shop"}, record.EnvDevTest)
	r := Resolve(f, rows, hm(10, 0))
	r.Rows = append(r.Rows, rows[0]) // as if both I1 rows matched
	var b binder
	got := r.Cond(b.bind)
	if !strings.Contains(got, " AND _env = ? AND (") || b.args[2] != record.EnvDevTest {
		t.Errorf("Cond %s %v", got, b.args)
	}
	if n := strings.Count(got, `"service.instance.id" IN (?, ?)`); n != 1 || len(b.args) != 5 || b.args[3] != "I1" || b.args[4] != "I2" {
		t.Errorf("Cond ids: %s %v", got, b.args)
	}
	mc, err := r.ModelCond()
	if err != nil || !strings.Contains(mc, "env_key = 'dev/test'") || strings.Count(mc, "'I1'") != 1 {
		t.Errorf("ModelCond %s, %v", mc, err)
	}
	b = binder{}
	if got := Resolve(Focus{App: "shop"}, rows, hm(10, 0)).Cond(b.bind); strings.Contains(got, "_env") {
		t.Errorf("no env: %s", got)
	}
}
