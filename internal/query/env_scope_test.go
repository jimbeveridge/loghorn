package query

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/jimbeveridge/loghorn/internal/record"
)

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
	if s := fl.String(); s != "env=dev/test branch=main" {
		t.Errorf("String %q", s)
	}
	for _, s := range []string{"env=*", "env=", "env=dev/app,env=*"} {
		fl, err := ParseFocusFlag(s)
		if _, has := fl.Constraints[FacetEnv]; err != nil || has {
			t.Errorf("-focus %s: %+v, %v; want no env constraint", s, fl, err)
		}
	}
	f := envFocus(Focus{}, record.EnvDevTest)
	vals := f.Values()
	if vals.Get("env") != "dev/test" || vals.Has("tests") {
		t.Errorf("Values %v", vals)
	}
	if b, err := json.Marshal(f); err != nil || string(b) != `{"env":"dev/test"}` {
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
	full := envFocus(WorktreeFocus("shop", nil, nil, sp("b")), record.EnvDevTest)
	if o := full.OnlyEnv(); o.App != "shop" || len(o.Constraints) != 1 || o.Env() != record.EnvDevTest {
		t.Errorf("OnlyEnv %+v", o)
	}
	if o := (Focus{App: "shop"}).OnlyEnv(); o.Constraints != nil {
		t.Errorf("OnlyEnv without env %+v", o)
	}
	if FacetEnv.Column() != "env_key" || FacetEnv.Attr() != "" {
		t.Errorf("FacetEnv column %q attr %q", FacetEnv.Column(), FacetEnv.Attr())
	}
}
