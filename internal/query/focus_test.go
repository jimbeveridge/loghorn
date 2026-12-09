package query

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func sp(s string) *string { return &s }

func TestFocusJSON(t *testing.T) {
	f := Focus{App: "shop", Constraints: map[Facet]*string{
		FacetBranch: nil, FacetHost: sp("laptop"), FacetCommit: sp("abc"),
	}}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"host":"laptop","branch":null,"commit":"abc"}`
	if string(b) != want {
		t.Errorf("Marshal = %s; want %s", b, want)
	}
	var g Focus
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	f.App = "" // not in the JSON
	if !reflect.DeepEqual(g, f) {
		t.Errorf("round trip = %+v; want %+v", g, f)
	}
	if v, ok := g.Constraints[FacetBranch]; !ok || v != nil {
		t.Errorf("branch = %v, %v; want a NULL constraint", v, ok)
	}
	if _, ok := g.Constraints[FacetRepo]; ok {
		t.Error("repo is constrained; want absent")
	}

	// Key order is stable whatever the map order.
	for range 20 {
		if b2, _ := json.Marshal(f); string(b2) != want {
			t.Fatalf("unstable: %s", b2)
		}
	}

	if err := json.Unmarshal([]byte(`{"bogus":"x"}`), &g); err == nil || !strings.Contains(err.Error(), `focus: unknown facet "bogus"`) {
		t.Errorf("bogus: err = %v", err)
	}
	if err := json.Unmarshal([]byte(`{"host":1}`), &g); err == nil {
		t.Error("a number value decoded")
	}
	if b, _ := json.Marshal(Focus{}); string(b) != `{}` {
		t.Errorf("zero focus = %s", b)
	}

	// Inside a query.
	var q Query
	if err := json.Unmarshal([]byte(`{"app":"shop","focus":{"host":"laptop"}}`), &q); err != nil {
		t.Fatal(err)
	}
	if q.Focus == nil || *q.Focus.Constraints[FacetHost] != "laptop" {
		t.Errorf("query focus = %+v", q.Focus)
	}
	if err := json.Unmarshal([]byte(`{"focus":{"bogus":1}}`), &q); err == nil {
		t.Error("query with a bogus focus decoded")
	}
}

// TestFocusJSONIgnoresLegacyKeys: an old focus's run and at are skipped,
// not refused, and never written back.
func TestFocusJSONIgnoresLegacyKeys(t *testing.T) {
	var f Focus
	if err := json.Unmarshal([]byte(`{"run":"this","at":"2026-01-01T00:00:00Z","branch":"main"}`), &f); err != nil {
		t.Fatal(err)
	}
	want := Focus{Constraints: map[Facet]*string{FacetBranch: sp("main")}}
	if !reflect.DeepEqual(f, want) {
		t.Errorf("Unmarshal = %+v; want %+v", f, want)
	}
	if b, _ := json.Marshal(f); string(b) != `{"branch":"main"}` {
		t.Errorf("Marshal = %s; want {\"branch\":\"main\"}", b)
	}
	// A legacy value of any type is skipped too.
	if err := json.Unmarshal([]byte(`{"run":1,"at":null}`), &f); err != nil || f.Constraints != nil {
		t.Errorf("odd legacy values = %+v, %v", f, err)
	}
	for _, v := range []url.Values{
		{"run": {"this"}},
		{"run": {"all"}, "at": {"yesterday"}},
		{"run": {"this"}, "service": {"shop"}}, // service alone is the app alias
	} {
		if f, err := FocusFromValues(v); f != nil || err != nil {
			t.Errorf("FocusFromValues(%v) = %+v, %v; want nil, nil", v, f, err)
		}
	}
	f2, err := FocusFromValues(url.Values{"run": {"this"}, "at": {"x"}, "branch": {"main"}})
	if err != nil || f2 == nil || !reflect.DeepEqual(*f2, want) {
		t.Errorf("FocusFromValues with a branch = %+v, %v; want %+v", f2, err, want)
	}
	for _, k := range []string{"run", "at", "host", "service", "commit"} {
		found := false
		for _, l := range LegacyFocusKeys {
			found = found || l == k
		}
		if !found {
			t.Errorf("LegacyFocusKeys lacks %q", k)
		}
	}
}

func TestFocusFlagRefusesRun(t *testing.T) {
	for _, s := range []string{"run=this", "run=all", "at=2026-01-01T00:00:00Z", "branch=main,run=this"} {
		_, err := ParseFocusFlag(s)
		if err == nil || !strings.Contains(err.Error(), "was removed") {
			t.Errorf("ParseFocusFlag(%q) = %v; want a was removed error", s, err)
		}
	}
	if _, err := ParseFocusFlag("run=this"); err == nil || !strings.Contains(err.Error(), "loghorn.run.id") {
		t.Errorf("run= error = %v; want it to name loghorn.run.id", err)
	}
	if _, err := ParseFocusFlag("at=2026-01-01T00:00:00Z"); err == nil || !strings.Contains(err.Error(), "range") {
		t.Errorf("at= error = %v; want it to name the range", err)
	}
}

func TestFocusValidate(t *testing.T) {
	if err := (Focus{Constraints: map[Facet]*string{"bogus": nil}}).Validate(); err == nil {
		t.Error("an unknown facet validated")
	}
	if err := (Focus{Constraints: map[Facet]*string{FacetEnv: nil}}).Validate(); err == nil {
		t.Error("a NULL env validated")
	}
	q := Query{Focus: &Focus{Constraints: map[Facet]*string{FacetEnv: nil}}}
	if err := q.Validate(sch()); err == nil || !strings.Contains(err.Error(), "focus") {
		t.Errorf("Query.Validate = %v; want the focus error", err)
	}
}

func TestFocusValuesAndFlag(t *testing.T) {
	v, _ := url.ParseQuery("host=laptop&branch=")
	f, err := FocusFromValues(v)
	if err != nil {
		t.Fatal(err)
	}
	want := Focus{Constraints: map[Facet]*string{FacetHost: sp("laptop"), FacetBranch: nil}}
	if f == nil || !reflect.DeepEqual(*f, want) {
		t.Errorf("FocusFromValues = %+v; want %+v", f, want)
	}
	if f, err := FocusFromValues(url.Values{"app": {"shop"}, "q": {"{}"}}); f != nil || err != nil {
		t.Errorf("no focus parameters = %+v, %v; want nil, nil", f, err)
	}
	// service alone is still the legacy app alias.
	if f, err := FocusFromValues(url.Values{"service": {"shop"}}); f != nil || err != nil {
		t.Errorf("service alone = %+v, %v; want nil, nil", f, err)
	}
	if f, _ := FocusFromValues(url.Values{"service": {"shop-api"}, "branch": {"main"}}); f == nil || *f.Constraints[FacetService] != "shop-api" {
		t.Errorf("service with a branch = %+v", f)
	}

	flag, err := ParseFocusFlag("host=laptop,repo=git@github.com:me/shop.git")
	if err != nil {
		t.Fatal(err)
	}
	v, _ = url.ParseQuery("host=laptop&repo=git@github.com:me/shop.git")
	fv, _ := FocusFromValues(v)
	if !reflect.DeepEqual(flag, *fv) {
		t.Errorf("flag = %+v; values = %+v", flag, *fv)
	}
	if _, err := ParseFocusFlag("bogus=1"); err == nil {
		t.Error("bogus facet parsed")
	}
	if _, err := ParseFocusFlag("host"); err == nil {
		t.Error("a pair with no = parsed")
	}
	nb, _ := ParseFocusFlag("branch=")
	if v, ok := nb.Constraints[FacetBranch]; !ok || v != nil {
		t.Errorf("branch= is %v, %v; want NULL", v, ok)
	}

	full := Focus{Constraints: map[Facet]*string{FacetHost: sp("laptop"), FacetBranch: nil, FacetEnv: sp("dev")}}
	back, err := FocusFromValues(full.Values())
	if err != nil || !reflect.DeepEqual(*back, full) {
		t.Errorf("Values round trip = %+v, %v; want %+v", back, err, full)
	}
	if got := (Focus{}).Values(); len(got) != 0 {
		t.Errorf("zero Values = %v; want none", got)
	}
	if got, want := full.String(), "host=laptop branch=(none) env=dev"; got != want {
		t.Errorf("String = %q; want %q", got, want)
	}
	a := Focus{App: "shop", Constraints: map[Facet]*string{FacetHost: sp("laptop"), FacetBranch: nil}}
	b := Focus{App: "shop", Constraints: map[Facet]*string{FacetBranch: nil, FacetHost: sp("laptop")}}
	if a.Key() != b.Key() {
		t.Errorf("Key differs: %q vs %q", a.Key(), b.Key())
	}
	c := Focus{App: "shop", Constraints: map[Facet]*string{FacetHost: sp("laptop"), FacetBranch: sp("")}}
	if a.Key() == c.Key() {
		t.Error("NULL branch and empty branch share a key")
	}
	if a.Key() == (Focus{App: "other", Constraints: a.Constraints}).Key() {
		t.Error("the app is not in the key")
	}
}
