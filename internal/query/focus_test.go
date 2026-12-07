package query

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func sp(s string) *string { return &s }

func TestFocusJSON(t *testing.T) {
	at := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	f := Focus{App: "shop", Constraints: map[Facet]*string{
		FacetBranch: nil, FacetHost: sp("laptop"), FacetCommit: sp("abc"),
	}, Run: RunThis, At: at}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"host":"laptop","branch":null,"commit":"abc","run":"this","at":"2026-11-17T10:00:00Z"}`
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
	var d Focus
	if err := json.Unmarshal([]byte(`{"env":"dev"}`), &d); err != nil {
		t.Fatal(err)
	}
	if d.Run != RunAll {
		t.Errorf("run = %q; want all", d.Run)
	}
	if b, _ := json.Marshal(Focus{}); string(b) != `{"run":"all"}` {
		t.Errorf("zero focus = %s", b)
	}

	// Inside a query.
	var q Query
	if err := json.Unmarshal([]byte(`{"app":"shop","focus":{"host":"laptop","run":"all"}}`), &q); err != nil {
		t.Fatal(err)
	}
	if q.Focus == nil || *q.Focus.Constraints[FacetHost] != "laptop" || q.Focus.Run != RunAll {
		t.Errorf("query focus = %+v", q.Focus)
	}
	if err := json.Unmarshal([]byte(`{"focus":{"bogus":1}}`), &q); err == nil {
		t.Error("query with a bogus focus decoded")
	}
}

func TestFocusValidate(t *testing.T) {
	if err := (Focus{At: time.Now().Add(time.Hour)}).Validate(); err == nil {
		t.Error("an hour ahead validated")
	}
	if err := (Focus{At: time.Now().Add(30 * time.Second)}).Validate(); err != nil {
		t.Errorf("30s ahead: %v", err)
	}
	if err := (Focus{Constraints: map[Facet]*string{"bogus": nil}}).Validate(); err == nil {
		t.Error("an unknown facet validated")
	}
	q := Query{Focus: &Focus{At: time.Now().Add(time.Hour)}}
	if err := q.Validate(sch()); err == nil || !strings.Contains(err.Error(), "focus") {
		t.Errorf("Query.Validate = %v; want the focus error", err)
	}
}

func TestFocusValuesAndFlag(t *testing.T) {
	v, _ := url.ParseQuery("host=laptop&branch=&run=this")
	f, err := FocusFromValues(v)
	if err != nil {
		t.Fatal(err)
	}
	want := Focus{Constraints: map[Facet]*string{FacetHost: sp("laptop"), FacetBranch: nil}, Run: RunThis}
	if f == nil || !reflect.DeepEqual(*f, want) {
		t.Errorf("FocusFromValues = %+v; want %+v", f, want)
	}
	// No run: all runs; run=this still asks for This run (above).
	if f, _ := FocusFromValues(url.Values{"host": {"laptop"}}); f == nil || f.Run != RunAll {
		t.Errorf("no run = %+v; want run all", f)
	}
	if f, _ := ParseFocusFlag("host=laptop"); f.Run != RunAll {
		t.Errorf("flag with no run = %+v; want run all", f)
	}
	if f, _ := ParseFocusFlag("host=laptop,run=this"); f.Run != RunThis {
		t.Errorf("flag run=this = %+v", f)
	}
	if f, err := FocusFromValues(url.Values{"app": {"shop"}, "q": {"{}"}}); f != nil || err != nil {
		t.Errorf("no focus parameters = %+v, %v; want nil, nil", f, err)
	}
	// service alone is still the legacy app alias.
	if f, err := FocusFromValues(url.Values{"service": {"shop"}}); f != nil || err != nil {
		t.Errorf("service alone = %+v, %v; want nil, nil", f, err)
	}
	if f, _ := FocusFromValues(url.Values{"service": {"shop-api"}, "run": {"all"}}); f == nil || *f.Constraints[FacetService] != "shop-api" {
		t.Errorf("service with run = %+v", f)
	}
	if _, err := FocusFromValues(url.Values{"at": {"yesterday"}}); err == nil {
		t.Error("a bad at parsed")
	}

	flag, err := ParseFocusFlag("host=laptop,repo=git@github.com:me/shop.git,run=all")
	if err != nil {
		t.Fatal(err)
	}
	v, _ = url.ParseQuery("host=laptop&repo=git@github.com:me/shop.git&run=all")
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

	at := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	full := Focus{Constraints: map[Facet]*string{FacetHost: sp("laptop"), FacetBranch: nil, FacetEnv: sp("dev")}, Run: "run:S1", At: at}
	back, err := FocusFromValues(full.Values())
	if err != nil || !reflect.DeepEqual(*back, full) {
		t.Errorf("Values round trip = %+v, %v; want %+v", back, err, full)
	}
	if got := (Focus{}).Values().Get("run"); got != RunAll {
		t.Errorf("Values run = %q; want all", got)
	}
	if got, want := full.String(), "host=laptop branch=(none) env=dev run=run:S1 at=2026-11-17T10:00:00Z"; got != want {
		t.Errorf("String = %q; want %q", got, want)
	}
	a := Focus{App: "shop", Constraints: map[Facet]*string{FacetHost: sp("laptop"), FacetBranch: nil}}
	b := Focus{App: "shop", Constraints: map[Facet]*string{FacetBranch: nil, FacetHost: sp("laptop")}, Run: RunAll}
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

func TestFocusRuleApply(t *testing.T) {
	page := WorkspaceFocus("shop", sp("laptop"), sp("git@github.com:me/shop.git"), sp("fix-bids"))
	page.Constraints[FacetEnv] = sp("dev")
	slowed := FocusRule{
		Facets: map[Facet]FacetRule{
			FacetService: {Mode: RuleFollow}, FacetEnv: {Mode: RuleFollow},
			FacetRepo: {Mode: RuleAny}, FacetBranch: {Mode: RuleAny}, FacetHost: {Mode: RuleAny},
		},
		Run:   RunAll,
		Range: &Range{From: "7d", To: "now"},
	}
	got := slowed.Apply(page)
	want := Focus{App: "shop", Constraints: map[Facet]*string{FacetEnv: sp("dev")}, Run: RunAll}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Apply = %+v; want %+v", got, want)
	}
	if page.Constraints[FacetHost] == nil || page.Run != RunAll {
		t.Error("Apply changed the page's focus")
	}
	if r := slowed.ApplyRange(Range{From: "all", To: "now"}); r.From != "7d" {
		t.Errorf("ApplyRange = %+v; want From 7d", r)
	}
	fixed := FocusRule{Facets: map[Facet]FacetRule{FacetBranch: {Mode: RuleFixed, Value: sp("main")}, FacetRepo: {Mode: RuleFixed}}}
	f := fixed.Apply(page)
	if *f.Constraints[FacetBranch] != "main" || f.Run != RunAll {
		t.Errorf("fixed = %+v", f)
	}
	if v, ok := f.Constraints[FacetRepo]; !ok || v != nil {
		t.Errorf("fixed NULL repo = %v, %v", v, ok)
	}
	var zero FocusRule
	if got := zero.Apply(page); !reflect.DeepEqual(got, page) {
		t.Errorf("zero rule = %+v; want %+v", got, page)
	}
	if got := zero.ApplyRange(Range{From: "1h"}); got.From != "1h" {
		t.Errorf("zero ApplyRange = %+v", got)
	}
	if got := (FocusRule{Run: RuleFollow}).Apply(Focus{Run: "run:S1"}); got.Run != "run:S1" {
		t.Errorf("run follow = %q", got.Run)
	}
	b, err := json.Marshal(slowed)
	if err != nil || !strings.Contains(string(b), `"facets"`) || !strings.Contains(string(b), `"range"`) {
		t.Errorf("rule JSON = %s, %v", b, err)
	}
	if b, _ := json.Marshal(zero); string(b) != `{}` {
		t.Errorf("zero rule JSON = %s", b)
	}
}
