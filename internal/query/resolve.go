package query

import (
	"time"

	"github.com/jimbeveridge/loghorn/internal/record"
)

// InstanceRow is one row of the instance index (duckstore's all_instances):
// an instance, a pid session, a launch or a per-day group of records with
// no identity. A nil pointer is NULL, as is a zero First or Last. EnvKey
// is the row's environment (_env; FacetEnv), Env its
// deployment.environment.name. A process whose records split between
// environments has one row per environment, with the same Key.
type InstanceRow struct {
	Kind, Key, App, EnvKey                             string
	Host, Repo, Branch, Env, Service, Commit, RunValue *string
	PID                                                *int64
	Day                                                *int
	First, Last                                        time.Time
	FirstID, LastID, N                                 int64
	// Test is set when one of the row's records is a test record; TestRun
	// is its test run's id (nil for none, and for a group). RunValue is
	// its run attribute's value.
	Test    bool
	TestRun *string
}

// Facet is the row's value of f.
func (r InstanceRow) Facet(f Facet) *string {
	switch f {
	case FacetHost:
		return r.Host
	case FacetRepo:
		return r.Repo
	case FacetBranch:
		return r.Branch
	case FacetEnv:
		return &r.EnvKey
	case FacetService:
		return r.Service
	case FacetCommit:
		return r.Commit
	}
	return nil
}

// isInstance reports whether the row is a process or launch, which form
// runs; a group never does.
func (r InstanceRow) isInstance() bool {
	return r.Kind == record.IndexInstance || r.Kind == record.IndexPid || r.Kind == record.IndexLaunch
}

func eqStr(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// matching is the rows of f's app whose facets equal every constraint (NULL
// equals NULL; env is the row's EnvKey).
func matching(f Focus, rows []InstanceRow) []InstanceRow {
	var out []InstanceRow
	for _, r := range rows {
		if r.App != f.App {
			continue
		}
		ok := true
		for fc, v := range f.Constraints {
			if !eqStr(r.Facet(fc), v) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, r)
		}
	}
	return out
}

// Resolved is a focus resolved through the instance index: the rows it
// selects, and their overall time window.
type Resolved struct {
	Focus Focus
	Rows  []InstanceRow
	// From and To are the earliest First and latest Last of Rows, ignoring
	// rows with no time; zero when no row has one.
	From, To time.Time
	Empty    bool
	// Now is the instant the focus was resolved at (generated SQL names it).
	Now time.Time
}

// Resolve selects the index rows of f among rows: the rows of f's app that
// match every constraint.
func Resolve(f Focus, rows []InstanceRow, now time.Time) *Resolved {
	res := &Resolved{Focus: f, Now: now, Rows: matching(f, rows)}
	for _, r := range res.Rows {
		if !r.First.IsZero() && (res.From.IsZero() || r.First.Before(res.From)) {
			res.From = r.First
		}
		if r.Last.After(res.To) {
			res.To = r.Last
		}
	}
	res.Empty = len(res.Rows) == 0
	return res
}

// FocusInfo is what a result says about its focus: whether it selected
// nothing.
type FocusInfo struct {
	Empty bool `json:"empty,omitempty"`
}

// Info is r's FocusInfo; nil for a nil r.
func (r *Resolved) Info() *FocusInfo {
	if r == nil {
		return nil
	}
	return &FocusInfo{Empty: r.Empty}
}
