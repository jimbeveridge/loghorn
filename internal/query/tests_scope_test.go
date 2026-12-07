package query

import (
	"encoding/json"
	"net/url"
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

// TestResolveTestsScope: the App scope drops test instances (a group counts
// as the app's, test or not); Tests keeps only test instances; two test
// processes of one test run are one run, which run=test:<id> selects.
func TestResolveTestsScope(t *testing.T) {
	grp := kinded(inst("g", "shop-api", hm(9, 0), hm(9, 1)), record.IndexGroup, "g")
	grp.Test = true
	rows := []InstanceRow{
		inst("b1", "shop-api", hm(9, 0), hm(9, 55)),
		testInst("ta", "T1", hm(9, 10), hm(9, 20)),
		testInst("tb", "T1", hm(9, 12), hm(9, 25)),
		testInst("tc", "", hm(9, 30), hm(9, 31)),
		grp,
	}
	now := hm(10, 0)
	all := WorkspaceFocus("shop", sp(wsHost), sp(wsRepo), sp(wsBranch))
	wantKeys(t, "App", Resolve(all, rows, now).Rows, "b1", "g")
	tests := all
	tests.Tests = TestsOnly
	wantKeys(t, "Tests", Resolve(tests, rows, now).Rows, "ta", "tb", "tc")
	tests.Run = "test:T1"
	wantKeys(t, "run=test:T1", Resolve(tests, rows, now).Rows, "ta", "tb")
	app := all
	app.Run = "test:T1"
	if r := Resolve(app, rows, now); !r.Empty {
		t.Errorf("run=test:T1 in the App scope: %v, want empty", keys(r.Rows))
	}
	var runKeys []string
	for _, l := range Lanes(Focus{App: "shop", Run: RunAll, Tests: TestsOnly}, rows, now) {
		for _, r := range l.Runs {
			runKeys = append(runKeys, r.Key)
			if r.Key == "test:T1" && (r.Instances != 2 || !r.First.Equal(hm(9, 10)) || !r.Last.Equal(hm(9, 25))) {
				t.Errorf("test:T1 = %+v", r)
			}
		}
	}
	if len(runKeys) != 2 {
		t.Errorf("Tests lanes list runs %v, want test:T1 and tc", runKeys)
	}
}

// TestFocusTests: tests is written only when set, read from JSON, URL
// parameters and the -focus flag, and anything but "only" is refused.
func TestFocusTests(t *testing.T) {
	f := Focus{Run: RunAll, Tests: TestsOnly}
	b, err := json.Marshal(f)
	if err != nil || string(b) != `{"run":"all","tests":"only"}` {
		t.Errorf("marshal %s, %v", b, err)
	}
	if b, _ := json.Marshal(Focus{Run: RunAll}); string(b) != `{"run":"all"}` {
		t.Errorf("marshal without tests %s", b)
	}
	var back Focus
	if err := json.Unmarshal([]byte(`{"tests":"only"}`), &back); err != nil || back.Tests != TestsOnly || back.Run != RunAll {
		t.Errorf("unmarshal %+v, %v", back, err)
	}
	if err := (Focus{Tests: "yes"}).Validate(); err == nil {
		t.Error("tests=yes validated")
	}
	v, err := FocusFromValues(url.Values{"tests": {"only"}})
	if err != nil || v == nil || v.Tests != TestsOnly {
		t.Errorf("FocusFromValues %+v, %v", v, err)
	}
	if got := f.Values().Get("tests"); got != TestsOnly {
		t.Errorf("Values tests %q", got)
	}
	fl, err := ParseFocusFlag("branch=main,tests=only")
	if err != nil || fl.Tests != TestsOnly || fl.Key() == (Focus{Constraints: fl.Constraints, Run: RunAll}).Key() {
		t.Errorf("ParseFocusFlag %+v, %v", fl, err)
	}
	if s := fl.String(); s != "branch=main run=all tests=only" {
		t.Errorf("String %q", s)
	}
	if c := (*Focus)(nil).RunsCond("t"); c != "" {
		t.Errorf("nil focus RunsCond %q", c)
	}
	if c := (&Focus{}).RunsCond("t"); c != "NOT t" {
		t.Errorf("App RunsCond %q", c)
	}
	if c := f.RunsCond("t"); c != "t" {
		t.Errorf("Tests RunsCond %q", c)
	}
}
