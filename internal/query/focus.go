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

// Facet is an identity attribute a focus can constrain: the record's
// environment, then its worktree (repo and branch). FacetEnv is the record's
// environment (_env, env_key in the index and the model views), not
// deployment.environment.name.
type Facet string

const (
	FacetEnv    Facet = "env"
	FacetRepo   Facet = "repo"
	FacetBranch Facet = "branch"
)

// Facets are every facet, in the order a focus writes them: the
// environment, then the worktree.
var Facets = []Facet{FacetEnv, FacetRepo, FacetBranch}

// LegacyFocusKeys are keys an older focus carried. A focus's JSON and URL
// parameters still read them for one release and skip them; -focus refuses
// them.
var LegacyFocusKeys = []string{"run", "at", "host", "service", "commit"}

// legacyKey reports whether k is a legacy key that is no longer a facet.
func legacyKey(k string) bool {
	if _, ok := knownFacet(k); ok {
		return false
	}
	for _, l := range LegacyFocusKeys {
		if k == l {
			return true
		}
	}
	return false
}

// ActiveWithin is how recent a record must be for its workspace to count as
// active.
const ActiveWithin = 5 * time.Minute

// Attr is the record attribute the facet reads (resource first); "" for
// FacetEnv, which is derived (record.EnvOf), not read from an attribute.
func (f Facet) Attr() string {
	switch f {
	case FacetRepo:
		return record.AttrRepo
	case FacetBranch:
		return record.AttrBranch
	}
	return ""
}

// Column is the facet's all_instances column.
func (f Facet) Column() string {
	if f == FacetEnv {
		return "env_key"
	}
	return string(f)
}

// RecordColumn is the facet's column of the records relation (all_records):
// what Focus.Bound compares.
func (f Facet) RecordColumn() string {
	if f == FacetEnv {
		return "_env"
	}
	return `"` + f.Attr() + `"`
}

// ModelColumn is the facet's column of the model views (logs, spans): what
// Focus.ModelCond compares.
func (f Facet) ModelColumn() string {
	if f == FacetEnv {
		return "env_key"
	}
	return `"` + f.Attr() + `"`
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
// every constraint. A nil value is a NULL constraint ("(no branch)"); a
// facet absent from Constraints is unconstrained. The env constraint is never NULL (Validate): no env constraint is All
// environments. App comes from the request, not the focus's JSON: a client sending a
// located focus must send its app with it, or the focus applies to the
// request's app.
//
// A new field must be threaded through MarshalJSON, UnmarshalJSON,
// Validate, FocusFromValues, Values, ParseFocusFlag, Key and String, the
// web's focusURL keys, and every setFocus call in focus.js (pickRun,
// pickWorkspace, pickEnvBox, adoptDefault), or it is silently dropped.
type Focus struct {
	App         string
	Constraints map[Facet]*string
}

// Env is the focus's environment (an _env value such as record.EnvDevApp),
// "" when unconstrained: All environments.
func (f Focus) Env() string {
	if v := f.Constraints[FacetEnv]; v != nil {
		return *v
	}
	return ""
}

// OnlyEnv is what runs and their counts keep of f: its app and its env
// constraint when it has one.
func (f Focus) OnlyEnv() Focus {
	out := Focus{App: f.App}
	if e := f.Env(); e != "" {
		out.Constraints = map[Facet]*string{FacetEnv: &e}
	}
	return out
}

// RunsCond is the condition a runs query keeps for f's environment, over
// the runs relation's environment column envCol, its value a literal (no
// placeholders): "" for a nil f (no focus) or no env (every run).
func (f *Focus) RunsCond(envCol string) string {
	if f == nil || f.Env() == "" {
		return ""
	}
	return envCol + " = " + sqlLit(f.Env())
}

// sqlLit is s as a SQL string literal.
func sqlLit(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// Bound is the condition selecting f's records from all_records (and any
// relation with its columns) and its arguments: f's constraints in Facets
// order, "col = ?" or "col IS NULL", joined by AND. It is "" with no
// arguments for a nil f or one with no constraints. It reads only columns,
// never attributes or _raw, and has no app cut: the relation keeps f's app.
func (f *Focus) Bound() (string, []any) {
	if f == nil {
		return "", nil
	}
	var parts []string
	var args []any
	for _, fc := range Facets {
		v, ok := f.Constraints[fc]
		if !ok {
			continue
		}
		if v == nil {
			parts = append(parts, fc.RecordColumn()+" IS NULL")
			continue
		}
		parts = append(parts, fc.RecordColumn()+" = ?")
		args = append(args, *v)
	}
	return strings.Join(parts, " AND "), args
}

// ModelCond is Bound over the model views' columns (ModelColumn), its
// values literals, for generated SQL: "" for a nil f or no constraints. It
// fails only on a value no DuckDB literal can hold.
func (f *Focus) ModelCond() (string, error) {
	if f == nil {
		return "", nil
	}
	var parts []string
	for _, fc := range Facets {
		v, ok := f.Constraints[fc]
		if !ok {
			continue
		}
		if v == nil {
			parts = append(parts, fc.ModelColumn()+" IS NULL")
			continue
		}
		lit, err := quoteString(*v)
		if err != nil {
			return "", err
		}
		parts = append(parts, fc.ModelColumn()+" = "+lit)
	}
	return strings.Join(parts, " AND "), nil
}

// MarshalJSON writes the constraints in Facets order.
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
	if b.Len() > 1 {
		b.Truncate(b.Len() - 1)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// UnmarshalJSON reads a focus; an unknown key fails, and a LegacyFocusKeys
// key that is not a facet is skipped. An env of "" or "*" is no constraint
// (All environments). The old key "tests" is read for one release: "only"
// is env record.EnvDevTest when no env is given; any other value is
// ignored.
func (f *Focus) UnmarshalJSON(data []byte) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("focus: %w", err)
	}
	out := Focus{App: f.App}
	testsOnly := false
	for k, raw := range m {
		if legacyKey(k) {
			continue
		}
		switch k {
		case "tests":
			var s string
			if err := json.Unmarshal(raw, &s); err != nil {
				return fmt.Errorf("focus: tests: want a string")
			}
			testsOnly = s == oldTestsOnly
		default:
			fc, ok := knownFacet(k)
			if !ok {
				return fmt.Errorf("focus: unknown facet %q", k)
			}
			var v *string
			if err := json.Unmarshal(raw, &v); err != nil {
				return fmt.Errorf("focus: %s: want a string or null", k)
			}
			if fc == FacetEnv && v != nil && allEnvs(*v) {
				continue
			}
			if out.Constraints == nil {
				out.Constraints = map[Facet]*string{}
			}
			out.Constraints[fc] = v
		}
	}
	if testsOnly {
		out.oldTests()
	}
	*f = out
	return nil
}

// oldTestsOnly is the old "tests" key's value that read only test
// instances; it now means env record.EnvDevTest.
const oldTestsOnly = "only"

// allEnvs reports whether s, an env value, means All environments: "" or
// "*".
func allEnvs(s string) bool { return s == "" || s == "*" }

// oldTests applies the old tests=only: env record.EnvDevTest, unless f has
// an env constraint already.
func (f *Focus) oldTests() {
	if _, ok := f.Constraints[FacetEnv]; ok {
		return
	}
	f.set(FacetEnv, record.EnvDevTest)
}

// Validate checks that the constraints name known facets and that env is
// not NULL (every record has one).
func (f Focus) Validate() error {
	for fc, v := range f.Constraints {
		if _, ok := knownFacet(string(fc)); !ok {
			return fmt.Errorf("focus: unknown facet %q", fc)
		}
		if fc == FacetEnv && v == nil {
			return fmt.Errorf("focus: env: want an environment such as %s", record.EnvDevApp)
		}
	}
	return nil
}

// FocusFromValues reads a focus from URL parameters: the facet names and
// the old tests (only: env record.EnvDevTest when no env is given); a
// LegacyFocusKeys key is skipped. It returns nil, nil when neither tests nor
// a facet is present (service alone is still the page's alias of app). An
// empty facet value is NULL,
// but an env of "" or "*" is no constraint (All environments).
func FocusFromValues(v url.Values) (*Focus, error) {
	present := v.Has("tests")
	for _, fc := range Facets {
		if v.Has(string(fc)) {
			present = true
		}
	}
	if !present {
		return nil, nil
	}
	var f Focus
	for _, fc := range Facets {
		if v.Has(string(fc)) && !(fc == FacetEnv && allEnvs(v.Get(string(fc)))) {
			f.set(fc, v.Get(string(fc)))
		}
	}
	if v.Get("tests") == oldTestsOnly {
		f.oldTests()
	}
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
// an empty value.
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
	return v
}

// ParseFocusFlag reads the -focus flag's form: comma-separated key=value
// pairs of facets, as in "env=dev/test,branch=". An empty facet value is
// NULL, but env= and env=* are no constraint (All environments). The
// removed tests=, run=, at=, host=, service= and commit= are refused.
func ParseFocusFlag(s string) (Focus, error) {
	var f Focus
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
			return f, fmt.Errorf("focus: run= was removed: filter on loghorn.run.id or service.instance.id, or set the range")
		case "tests":
			return f, fmt.Errorf("focus: tests= was removed: use env=%s (or env=* for every environment)", record.EnvDevTest)
		case "at":
			return f, fmt.Errorf("focus: at= was removed: set the range")
		case "host":
			return f, fmt.Errorf("focus: host= was removed: filter on host.name")
		case "service":
			return f, fmt.Errorf("focus: service= was removed: filter on service.name, or name the app")
		case "commit":
			return f, fmt.Errorf("focus: commit= was removed: filter on vcs.ref.head.revision")
		default:
			fc, ok := knownFacet(k)
			if !ok {
				return f, fmt.Errorf("focus: unknown facet %q", k)
			}
			if fc == FacetEnv && allEnvs(val) {
				delete(f.Constraints, fc)
				continue
			}
			f.set(fc, val)
		}
	}
	return f, nil
}

// Key is the focus as canonical text, equal for equal focuses: the app, the
// constraints sorted by facet.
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
	return b.String()
}

// String is the focus for people: "env=dev/app branch=(none)".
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
	return strings.Join(parts, " ")
}

// WorktreeFocus is the focus on one worktree (repo and branch; a nil one is
// NULL) of app in env (nil: All environments). repo and branch both nil is
// no worktree: neither is constrained.
func WorktreeFocus(app string, env, repo, branch *string) Focus {
	f := Focus{App: app, Constraints: map[Facet]*string{}}
	cp := func(v *string) *string {
		if v == nil {
			return nil
		}
		s := *v
		return &s
	}
	if env != nil {
		f.Constraints[FacetEnv] = cp(env)
	}
	if repo != nil || branch != nil {
		f.Constraints[FacetRepo] = cp(repo)
		f.Constraints[FacetBranch] = cp(branch)
	}
	return f
}
