package query

import (
	"context"
	"strings"
	"time"

	"github.com/jimbeveridge/loghorn/internal/record"
	"github.com/jimbeveridge/loghorn/internal/schema"
)

// CountSpec is one count Counts answers: the records of App ("" or "*": every
// app) that match Search and every filter.
type CountSpec struct {
	App     string
	Filters []Filter
	Search  string
}

// CountResult is the answer to one CountSpec. Err is set, with N 0, when the
// spec does not fit the schema (a value that no longer parses, a regex that
// no longer compiles); the other specs still count.
type CountResult struct {
	N   int
	Err string
}

// Counts counts how many records of source in [from, to] match each spec,
// in one statement over one relation: the union of every valid spec's
// fields, the range in the WHERE and one count(*) FILTER per spec. A non-nil
// rf narrows the relation, and so every spec, to its focus (whose App is a
// single app). For runs no focus is resolved: a non-nil rf carries only
// its Focus's Tests scope (Focus.RunsCond). The error return is for engine
// failures only.
func Counts(ctx context.Context, b Backend, s schema.Schema, source string, specs []CountSpec, from, to time.Time, rf *Resolved) ([]CountResult, error) {
	out := make([]CountResult, len(specs))
	if len(specs) == 0 {
		return out, nil
	}
	src := source
	if src == "" {
		src = s.Source
	}
	src, _ = ParseQuerySource(src)
	x := &sqlRun{ctx: ctx, b: b, s: s, runs: src == record.SourceRuns}
	var sel []string
	var at []int // out index of each select column
	for i, sp := range specs {
		if err := (Query{Source: source, Filters: sp.Filters, Search: sp.Search}).Validate(s); err != nil {
			out[i].Err = err.Error()
			continue
		}
		var conds []string
		if sp.App != "" && sp.App != "*" {
			conds = append(conds, "_app_key = ?")
			x.args = append(x.args, sp.App)
		}
		if sp.Search != "" {
			conds = append(conds, "contains(lower(_text), ?)")
			x.args = append(x.args, strings.ToLower(sp.Search))
		}
		for _, c := range compileFilters(s, sp.Filters) {
			conds = append(conds, x.filter(c))
		}
		cond := "true"
		if len(conds) > 0 {
			cond = strings.Join(conds, " AND ")
		}
		sel = append(sel, "count(*) FILTER (WHERE "+cond+")")
		at = append(at, i)
	}
	if len(sel) == 0 {
		return out, nil
	}
	where := ""
	if rc := x.rangeConds(from, to); len(rc) > 0 {
		where = " WHERE " + strings.Join(rc, " AND ")
	}
	// A focus belongs to one app; its condition has no app cut on
	// instance ids, so the relation keeps that app.
	app := "*"
	var cond string
	var condArgs []any
	switch {
	case x.runs:
		if rf != nil {
			cond = rf.Focus.RunsCond(runsTestColumn)
		}
	case rf != nil:
		app = rf.Focus.App
		cond, condArgs = rf.bound()
	}
	rel, relArgs := b.Relation(src, app, x.cols, cond, condArgs)
	// `?` arguments bind in the order they appear in the SQL text, so the
	// relation goes first in a WITH clause and its arguments lead; selecting
	// FROM (rel) after the count list would put them out of order.
	args := append(relArgs, x.args...)
	rows, err := b.QueryContext(ctx, "WITH r AS ("+rel+") SELECT "+strings.Join(sel, ", ")+" FROM r"+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	n := make([]int64, len(sel))
	dest := make([]any, len(sel))
	for i := range n {
		dest[i] = &n[i]
	}
	if rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for j, i := range at {
		out[i].N = int(n[j])
	}
	return out, nil
}
