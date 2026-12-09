package query

import (
	"sort"
	"strings"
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
	// is its test run's id (nil for none, and for a group).
	Test    bool
	TestRun *string
}

// RunKey is the key of the row's run: "run:" and its run attribute's value
// when it has one, else "test:" and its test run when it is a test row with
// one, else its own key. duckstore's runKeySQL is the same rule. A run
// attribute's value is shared by instances of different services, so its
// run spans several lanes; a loghorn.run.id launch's key is
// launch:<id>\x1f<app>\x1f<service>, so each service's launch is its own run.
func (r InstanceRow) RunKey() string {
	if r.RunValue != nil {
		return "run:" + *r.RunValue
	}
	if r.Test && r.TestRun != nil {
		return "test:" + *r.TestRun
	}
	return r.Key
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

// laneKey is the row's lane as text: its LaneFacets values, NULL distinct
// from every string.
func (r InstanceRow) laneKey() string {
	var b strings.Builder
	for _, f := range LaneFacets {
		if v := r.Facet(f); v == nil {
			b.WriteString("\x00")
		} else {
			b.WriteString("\x01" + *v)
		}
		b.WriteString("\x1f")
	}
	return b.String()
}

func (r InstanceRow) laneFacets() map[Facet]*string {
	m := make(map[Facet]*string, len(LaneFacets))
	for _, f := range LaneFacets {
		m[f] = r.Facet(f)
	}
	return m
}

// Run is one run of a lane: its instances' bounds and counts.
type Run struct {
	Key       string            `json:"key"`
	Lane      map[Facet]*string `json:"lane"`
	Commit    *string           `json:"commit"`
	First     time.Time         `json:"first"`
	Last      time.Time         `json:"last"`
	N         int64             `json:"n"`
	Instances int               `json:"instances"`
	// This is set on the runs This run picks.
	This bool `json:"this"`
}

// Lane is the runs that replace one another over time: the same values of
// every facet but commit.
type Lane struct {
	Facets map[Facet]*string `json:"facets"`
	Runs   []Run             `json:"runs"`
}

// at is the focus's as-of time: f.At, else now.
func (f Focus) at(now time.Time) time.Time {
	if f.At.IsZero() {
		return now
	}
	return f.At
}

// matching is the rows of f's app whose facets equal every constraint (NULL
// equals NULL; env is the row's EnvKey) and that started at or before at
// (or have no time).
func matching(f Focus, rows []InstanceRow, at time.Time) []InstanceRow {
	var out []InstanceRow
	for _, r := range rows {
		if r.App != f.App || (!r.First.IsZero() && r.First.After(at)) {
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

// laneRuns is the runs of the instance rows insts, by lane, and which of
// them This run picks. Lanes is the one place This run is decided: Resolve
// and Lanes both read it.
type laneRuns struct {
	lanes []Lane
	// chosen holds the run keys This run picks; since is the earliest of
	// their starts (zero when none has a time).
	chosen map[string]bool
	since  time.Time
}

// pickThis groups insts (instance, pid and launch rows) into runs and lanes,
// and picks This run as of at: for each lane, its latest run (by start,
// then key), with every run of the lane that overlaps it (its Last at or
// after the latest run's start), when the latest Last among them is no
// more than QuietAfter before the newest record of insts at or before at.
func pickThis(insts []InstanceRow, at time.Time) laneRuns {
	type runAcc struct {
		Run
		commitID int64 // first_id of the row Commit came from
		// keys are the run's row keys: a process split between
		// environments has a row per environment, and is one instance.
		keys map[string]bool
	}
	runs := map[string]*runAcc{}
	laneOf := map[string]map[Facet]*string{}
	laneRunKeys := map[string]map[string]bool{}
	var newest time.Time
	for _, r := range insts {
		k := r.RunKey()
		a := runs[k]
		if a == nil {
			a = &runAcc{Run: Run{Key: k}, keys: map[string]bool{}}
			runs[k] = a
		}
		a.N += r.N
		if !a.keys[r.Key] {
			a.keys[r.Key] = true
			a.Instances++
		}
		if !r.First.IsZero() && (a.First.IsZero() || r.First.Before(a.First)) {
			a.First = r.First
		}
		if r.Last.After(a.Last) {
			a.Last = r.Last
		}
		if r.Commit != nil && (a.Commit == nil || r.FirstID < a.commitID) {
			a.Commit, a.commitID = r.Commit, r.FirstID
		}
		if !r.Last.IsZero() {
			last := r.Last
			if last.After(at) {
				last = at
			}
			if last.After(newest) {
				newest = last
			}
		}
		lk := r.laneKey()
		if laneOf[lk] == nil {
			laneOf[lk] = r.laneFacets()
			laneRunKeys[lk] = map[string]bool{}
		}
		laneRunKeys[lk][k] = true
	}
	later := func(a, b *runAcc) bool { // a started after b
		if !a.First.Equal(b.First) {
			return a.First.After(b.First)
		}
		return a.Key > b.Key
	}
	out := laneRuns{chosen: map[string]bool{}}
	cut := newest.Add(-QuietAfter)
	for _, keys := range laneRunKeys {
		var latest *runAcc
		for k := range keys {
			if a := runs[k]; latest == nil || later(a, latest) {
				latest = a
			}
		}
		if latest == nil {
			continue
		}
		// Runs still going when the latest started run beside it (the
		// workers of a pre-fork server, replicas): they don't replace one
		// another, so they come and go together.
		var set []*runAcc
		last := latest.Last
		for k := range keys {
			if a := runs[k]; !a.Last.Before(latest.First) {
				set = append(set, a)
				if a.Last.After(last) {
					last = a.Last
				}
			}
		}
		if !last.Before(cut) {
			for _, a := range set {
				out.chosen[a.Key] = true
			}
		}
	}
	for k := range out.chosen {
		if f := runs[k].First; !f.IsZero() && (out.since.IsZero() || f.Before(out.since)) {
			out.since = f
		}
	}
	type laneAcc struct {
		key  string
		lane Lane
		last time.Time
	}
	lanes := make([]laneAcc, 0, len(laneOf))
	for lk, facets := range laneOf {
		l := laneAcc{key: lk, lane: Lane{Facets: facets}}
		var accs []*runAcc
		for k := range laneRunKeys[lk] {
			accs = append(accs, runs[k])
		}
		sort.Slice(accs, func(i, j int) bool { return later(accs[i], accs[j]) })
		for _, a := range accs {
			run := a.Run
			run.Lane = facets
			run.This = out.chosen[a.Key]
			l.lane.Runs = append(l.lane.Runs, run)
			if a.Last.After(l.last) {
				l.last = a.Last
			}
		}
		lanes = append(lanes, l)
	}
	sort.Slice(lanes, func(i, j int) bool {
		if !lanes[i].last.Equal(lanes[j].last) {
			return lanes[i].last.After(lanes[j].last)
		}
		return lanes[i].key < lanes[j].key
	})
	for _, l := range lanes {
		out.lanes = append(out.lanes, l.lane)
	}
	return out
}

func instancesOf(rows []InstanceRow) []InstanceRow {
	var out []InstanceRow
	for _, r := range rows {
		if r.isInstance() {
			out = append(out, r)
		}
	}
	return out
}

// Lanes is every run of every lane among the rows f matches (whatever f's
// run): lanes by latest activity, runs newest first, with This set on the
// runs This run picks.
func Lanes(f Focus, rows []InstanceRow, now time.Time) []Lane {
	at := f.at(now)
	return pickThis(instancesOf(matching(f, rows, at)), at).lanes
}

// Resolved is a focus resolved through the instance index: the rows it
// selects, and their overall time window.
type Resolved struct {
	Focus Focus
	Rows  []InstanceRow
	// From and To are the earliest First and latest Last of Rows, ignoring
	// rows with no time; zero when no row has one.
	From, To time.Time
	// Since is the start of This run's earliest run (zero for another run,
	// or when This run has no timed run).
	Since time.Time
	Empty bool
	// Now is the instant the focus was resolved at (generated SQL names it).
	Now time.Time
}

// Resolve selects the index rows of f among rows, as of f.At (else now).
// It keeps the rows of f's app that match every constraint and started at
// or before then. Run all keeps all of them; a run key keeps that run's
// instances; This run keeps the latest run of each lane that is not quiet
// (see pickThis), plus the launch and group rows active since the earliest
// of those runs started. With no instance rows at all, This run keeps every
// group row.
func Resolve(f Focus, rows []InstanceRow, now time.Time) *Resolved {
	at := f.at(now)
	kept := matching(f, rows, at)
	res := &Resolved{Focus: f, Now: now}
	switch run := f.run(); run {
	case RunAll:
		res.Rows = kept
	case RunThis:
		insts := instancesOf(kept)
		if len(insts) == 0 {
			res.Rows = kept
			break
		}
		p := pickThis(insts, at)
		if len(p.chosen) == 0 {
			break
		}
		res.Since = p.since
		for _, r := range kept {
			switch {
			case r.isInstance() && p.chosen[r.RunKey()]:
				res.Rows = append(res.Rows, r)
			case (r.Kind == record.IndexLaunch || r.Kind == record.IndexGroup) && !r.Last.Before(p.since):
				res.Rows = append(res.Rows, r)
			}
		}
	default:
		for _, r := range kept {
			if r.isInstance() && r.RunKey() == run {
				res.Rows = append(res.Rows, r)
			}
		}
	}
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

// FocusInfo is what a result says about its focus: the start of This run,
// and whether the focus selected nothing.
type FocusInfo struct {
	Since *time.Time `json:"since,omitempty"`
	Empty bool       `json:"empty,omitempty"`
}

// Info is r's FocusInfo; nil for a nil r.
func (r *Resolved) Info() *FocusInfo {
	if r == nil {
		return nil
	}
	info := &FocusInfo{Empty: r.Empty}
	if !r.Since.IsZero() {
		s := r.Since
		info.Since = &s
	}
	return info
}
