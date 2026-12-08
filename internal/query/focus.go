package query

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jimbeveridge/loghorn/internal/record"
)

// Facet is an identity attribute a focus can constrain: a column of the
// instance index (duckstore's _instances).
type Facet string

const (
	FacetHost    Facet = "host"
	FacetRepo    Facet = "repo"
	FacetBranch  Facet = "branch"
	FacetEnv     Facet = "env"
	FacetService Facet = "service"
	FacetCommit  Facet = "commit"
)

// Facets are every facet, in the order a focus writes them.
var Facets = []Facet{FacetHost, FacetRepo, FacetBranch, FacetEnv, FacetService, FacetCommit}

// WorkspaceFacets are the workspace preset's facets: one checkout on one
// machine.
var WorkspaceFacets = []Facet{FacetHost, FacetRepo, FacetBranch}

// LaneFacets are the facets whose values make a lane: every facet but
// commit, so a restart on a new commit replaces the run before it.
var LaneFacets = []Facet{FacetHost, FacetRepo, FacetBranch, FacetEnv, FacetService}

// Run choices of a focus besides a run key.
const (
	RunThis = "this"
	RunAll  = "all"
)

// TestsOnly is the Tests scope of a focus that reads only test instances
// (Focus.Tests); "" reads the app's own.
const TestsOnly = "only"

// QuietAfter is how long after a lane's latest run ended, measured back from
// the newest record of the focus, the lane drops out of This run.
// ActiveWithin is how recent a record must be for its workspace to count as
// active.
const (
	QuietAfter   = time.Hour
	ActiveWithin = 5 * time.Minute
)

// Attr is the record attribute the facet reads (resource first).
func (f Facet) Attr() string {
	switch f {
	case FacetHost:
		return record.AttrHost
	case FacetRepo:
		return record.AttrRepo
	case FacetBranch:
		return record.AttrBranch
	case FacetEnv:
		return "deployment.environment.name"
	case FacetService:
		return "service.name"
	case FacetCommit:
		return record.AttrCommit
	}
	return ""
}

// Column is the facet's _instances column, quoted when it is a keyword.
func (f Facet) Column() string {
	if f == FacetCommit {
		return `"commit"`
	}
	return string(f)
}

func knownFacet(s string) (Facet, bool) {
	for _, f := range Facets {
		if string(f) == s {
			return f, true
		}
	}
	return "", false
}

// Focus is what a request looks at: the records of App whose facets equal
// every constraint, narrowed to a run, as of At. A nil value is a NULL
// constraint ("(no branch)"); a facet absent from Constraints is
// unconstrained. Run "" means RunAll, and a zero At means now. Tests is
// the scope: "" the app (every row but test instances; a group of records
// with no identity counts as the app's) or TestsOnly (only test instances).
// App comes from the request, not the focus's JSON: a client sending a
// located focus must send its app with it, or the focus applies to the
// request's app.
//
// A new field must be threaded through MarshalJSON, UnmarshalJSON,
// Validate, FocusFromValues, Values, ParseFocusFlag, Key and String, the
// web's focusURL keys, and every setFocus call in focus.js (pickRun,
// pickWorkspace, focusRun, adoptDefault), or it is silently dropped.
type Focus struct {
	App         string
	Constraints map[Facet]*string
	Run         string
	Tests       string
	At          time.Time
}

// RunsCond is the condition a runs query keeps for f's Tests scope, over
// the boolean column isTest (a run with a test row): "" for a nil f (no
// focus: every run).
func (f *Focus) RunsCond(isTest string) string {
	switch {
	case f == nil:
		return ""
	case f.Tests == TestsOnly:
		return isTest
	}
	return "NOT " + isTest
}

// run is f.Run with "" read as RunAll: with no run named, a focus reads
// every run of its workspaces and the time range narrows it.
func (f Focus) run() string {
	if f.Run == "" {
		return RunAll
	}
	return f.Run
}

// MarshalJSON writes the constraints in Facets order, then run (always),
// then tests (when TestsOnly), then at (when set).
func (f Focus) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for _, fc := range Facets {
		v, ok := f.Constraints[fc]
		if !ok {
			continue
		}
		b.WriteString(strconv.Quote(string(fc)) + ":")
		if v == nil {
			b.WriteString("null")
		} else {
			s, err := json.Marshal(*v)
			if err != nil {
				return nil, err
			}
			b.Write(s)
		}
		b.WriteByte(',')
	}
	run, _ := json.Marshal(f.run())
	b.WriteString(`"run":`)
	b.Write(run)
	if f.Tests != "" {
		tests, _ := json.Marshal(f.Tests)
		b.WriteString(`,"tests":`)
		b.Write(tests)
	}
	if !f.At.IsZero() {
		b.WriteString(`,"at":` + strconv.Quote(f.At.UTC().Format(time.RFC3339Nano)))
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// UnmarshalJSON reads a focus; an unknown key fails, and an absent run is
// RunAll.
func (f *Focus) UnmarshalJSON(data []byte) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("focus: %w", err)
	}
	out := Focus{App: f.App, Run: RunAll}
	for k, raw := range m {
		switch k {
		case "run":
			if err := json.Unmarshal(raw, &out.Run); err != nil {
				return fmt.Errorf("focus: run: want a string")
			}
			if out.Run == "" {
				out.Run = RunAll
			}
		case "tests":
			if err := json.Unmarshal(raw, &out.Tests); err != nil {
				return fmt.Errorf("focus: tests: want a string")
			}
		case "at":
			var s string
			if err := json.Unmarshal(raw, &s); err != nil {
				return fmt.Errorf("focus: at: want an RFC 3339 time")
			}
			t, err := parseAt(s)
			if err != nil {
				return err
			}
			out.At = t
		default:
			fc, ok := knownFacet(k)
			if !ok {
				return fmt.Errorf("focus: unknown facet %q", k)
			}
			var v *string
			if err := json.Unmarshal(raw, &v); err != nil {
				return fmt.Errorf("focus: %s: want a string or null", k)
			}
			if out.Constraints == nil {
				out.Constraints = map[Facet]*string{}
			}
			out.Constraints[fc] = v
		}
	}
	*f = out
	return nil
}

func parseAt(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("focus: at %q: want an RFC 3339 time", s)
	}
	return t.UTC(), nil
}

// Validate checks that the constraints name known facets, that run is set
// sensibly, that tests is "" or TestsOnly, and that at is not in the future
// by more than a minute.
func (f Focus) Validate() error {
	for fc := range f.Constraints {
		if _, ok := knownFacet(string(fc)); !ok {
			return fmt.Errorf("focus: unknown facet %q", fc)
		}
	}
	if strings.TrimSpace(f.Run) != f.Run {
		return fmt.Errorf("focus: run %q has surrounding spaces", f.Run)
	}
	if f.Tests != "" && f.Tests != TestsOnly {
		return fmt.Errorf("focus: tests %q: want %q or nothing", f.Tests, TestsOnly)
	}
	if !f.At.IsZero() && f.At.After(time.Now().Add(time.Minute)) {
		return fmt.Errorf("focus: at %s is in the future", f.At.UTC().Format(time.RFC3339))
	}
	return nil
}

// FocusFromValues reads a focus from URL parameters: the facet names, run,
// tests and at. It returns nil, nil when none of run, tests, at or a facet other than
// service is present: service alone is still the legacy alias of app. An
// empty facet value is NULL, and no run is RunAll.
func FocusFromValues(v url.Values) (*Focus, error) {
	present := v.Has("run") || v.Has("at") || v.Has("tests")
	for _, fc := range Facets {
		if fc != FacetService && v.Has(string(fc)) {
			present = true
		}
	}
	if !present {
		return nil, nil
	}
	f := Focus{Run: RunAll}
	for _, fc := range Facets {
		if v.Has(string(fc)) {
			f.set(fc, v.Get(string(fc)))
		}
	}
	if r := v.Get("run"); r != "" {
		f.Run = r
	}
	f.Tests = v.Get("tests")
	at, err := parseAt(v.Get("at"))
	if err != nil {
		return nil, err
	}
	f.At = at
	return &f, nil
}

// set constrains fc to s, an empty s meaning NULL.
func (f *Focus) set(fc Facet, s string) {
	if f.Constraints == nil {
		f.Constraints = map[Facet]*string{}
	}
	if s == "" {
		f.Constraints[fc] = nil
		return
	}
	f.Constraints[fc] = &s
}

// Values is the focus as URL parameters, FocusFromValues' inverse: NULL is
// an empty value, run is always present and tests only when set.
func (f Focus) Values() url.Values {
	v := url.Values{}
	for _, fc := range Facets {
		c, ok := f.Constraints[fc]
		if !ok {
			continue
		}
		if c == nil {
			v.Set(string(fc), "")
		} else {
			v.Set(string(fc), *c)
		}
	}
	v.Set("run", f.run())
	if f.Tests != "" {
		v.Set("tests", f.Tests)
	}
	if !f.At.IsZero() {
		v.Set("at", f.At.UTC().Format(time.RFC3339Nano))
	}
	return v
}

// ParseFocusFlag reads the -focus flag's form: comma-separated key=value
// pairs of facets, run, tests and at, as in "host=laptop,branch=,run=this"
// or "tests=only". An
// empty facet value is NULL, and no run is RunAll.
func ParseFocusFlag(s string) (Focus, error) {
	f := Focus{Run: RunAll}
	if strings.TrimSpace(s) == "" {
		return f, fmt.Errorf("focus: empty")
	}
	for _, p := range strings.Split(s, ",") {
		k, val, ok := strings.Cut(p, "=")
		k = strings.TrimSpace(k)
		if !ok {
			return f, fmt.Errorf("focus: %q: want key=value", p)
		}
		switch k {
		case "run":
			if val != "" {
				f.Run = val
			}
		case "tests":
			f.Tests = val
		case "at":
			t, err := parseAt(val)
			if err != nil {
				return f, err
			}
			f.At = t
		default:
			fc, ok := knownFacet(k)
			if !ok {
				return f, fmt.Errorf("focus: unknown facet %q", k)
			}
			f.set(fc, val)
		}
	}
	return f, nil
}

// Key is the focus as canonical text, equal for equal focuses: the app, the
// constraints sorted by facet, the run, tests and at.
func (f Focus) Key() string {
	names := make([]string, 0, len(f.Constraints))
	for fc := range f.Constraints {
		names = append(names, string(fc))
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("app=" + strconv.Quote(f.App))
	for _, n := range names {
		b.WriteString(" " + n + "=")
		if v := f.Constraints[Facet(n)]; v == nil {
			b.WriteString("null")
		} else {
			b.WriteString(strconv.Quote(*v))
		}
	}
	b.WriteString(" run=" + strconv.Quote(f.run()))
	if f.Tests != "" {
		b.WriteString(" tests=" + strconv.Quote(f.Tests))
	}
	if !f.At.IsZero() {
		b.WriteString(" at=" + f.At.UTC().Format(time.RFC3339Nano))
	}
	return b.String()
}

// String is the focus for people: "host=laptop branch=(none) run=this".
func (f Focus) String() string {
	var parts []string
	for _, fc := range Facets {
		v, ok := f.Constraints[fc]
		if !ok {
			continue
		}
		if v == nil {
			parts = append(parts, string(fc)+"=(none)")
		} else {
			parts = append(parts, string(fc)+"="+*v)
		}
	}
	parts = append(parts, "run="+f.run())
	if f.Tests != "" {
		parts = append(parts, "tests="+f.Tests)
	}
	if !f.At.IsZero() {
		parts = append(parts, "at="+f.At.UTC().Format(time.RFC3339))
	}
	return strings.Join(parts, " ")
}

// WorkspaceFocus is the workspace preset: one checkout (host, repo, branch;
// a nil one is NULL) of app, all runs.
func WorkspaceFocus(app string, host, repo, branch *string) Focus {
	f := Focus{App: app, Run: RunAll, Constraints: map[Facet]*string{}}
	for fc, v := range map[Facet]*string{FacetHost: host, FacetRepo: repo, FacetBranch: branch} {
		if v != nil {
			s := *v
			v = &s
		}
		f.Constraints[fc] = v
	}
	return f
}

// Modes of a FacetRule.
const (
	RuleFollow = "follow"
	RuleAny    = "any"
	RuleFixed  = "fixed"
)

// FacetRule is how a rule treats one facet of the page's focus: follow it
// (keep the page's constraint), any (drop it), or fixed (constrain it to
// Value; nil is NULL).
type FacetRule struct {
	Mode  string  `json:"mode" toml:"mode"`
	Value *string `json:"value,omitempty" toml:"value,omitempty"`
}

// FocusRule is how something derived from the page's focus changes it. A
// facet missing from Facets follows, as does a Run of "" or "follow"; a nil
// Range follows the page's range.
type FocusRule struct {
	Facets map[Facet]FacetRule `json:"facets,omitempty" toml:"facets,omitempty"`
	Run    string              `json:"run,omitempty" toml:"run,omitempty"`
	Range  *Range              `json:"range,omitempty" toml:"range,omitempty"`
}

// Apply is the effective focus: page changed by the rule.
func (r FocusRule) Apply(page Focus) Focus {
	out := page
	if page.Constraints != nil {
		out.Constraints = make(map[Facet]*string, len(page.Constraints))
		for fc, v := range page.Constraints {
			out.Constraints[fc] = v
		}
	}
	for fc, fr := range r.Facets {
		switch fr.Mode {
		case RuleAny:
			delete(out.Constraints, fc)
		case RuleFixed:
			v := fr.Value
			if v != nil {
				s := *v
				v = &s
			}
			if out.Constraints == nil {
				out.Constraints = map[Facet]*string{}
			}
			out.Constraints[fc] = v
		}
	}
	if r.Run != "" && r.Run != RuleFollow {
		out.Run = r.Run
	}
	return out
}

// ApplyRange is the effective range: the rule's own, or page.
func (r FocusRule) ApplyRange(page Range) Range {
	if r.Range == nil {
		return page
	}
	return *r.Range
}
