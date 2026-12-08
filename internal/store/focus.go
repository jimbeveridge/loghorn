package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/jimbeveridge/loghorn/internal/query"
	"github.com/jimbeveridge/loghorn/internal/record"
)

// rowQuerier runs a read query: the engine, or one read-only connection.
type rowQuerier interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

// focusOf is f with App set to app, when f is set and app is a single app
// (not "" or "*"); ok is false otherwise, and the request is not narrowed.
// f itself is not changed: a focus is a request value.
func focusOf(f *query.Focus, app string) (query.Focus, bool) {
	if f == nil || app == "" || app == "*" {
		return query.Focus{}, false
	}
	out := *f
	out.App = app
	return out, true
}

// ResolveFocus resolves f (whose App is a single app) through the instance
// index as of now: it reads the candidate rows of all_instances under the
// read lock, then calls query.Resolve.
func (s *Store) ResolveFocus(ctx context.Context, f query.Focus) (*query.Resolved, error) {
	defer s.read()()
	return resolveFocus(ctx, s.e, f, s.now())
}

// resolveFocus reads the index rows of f's app that match every constraint
// and started at or before f's as-of time (or have no time), and resolves f
// over them.
func resolveFocus(ctx context.Context, db rowQuerier, f query.Focus, now time.Time) (*query.Resolved, error) {
	rows, err := focusRows(ctx, db, f, now)
	if err != nil {
		return nil, err
	}
	return query.Resolve(f, rows, now), nil
}

// focusWhere is the WHERE clause (and its arguments) on all_instances that
// keeps f's app, its Tests scope (as query's matching: test rows of a
// process or launch under TestsOnly, every other row otherwise), its
// constraints (NULL as IS NULL) and the rows that started at or before at
// (or have no time). Values are always bound. It must agree with query's Go
// matching (InstanceRow.inScope, Resolve, Lanes): the scope is applied in
// both.
func focusWhere(f query.Focus, at time.Time) (string, []any) {
	where := []string{"app_key = ?"}
	args := []any{f.App}
	testRow := "(coalesce(test, false) AND kind <> '" + record.IndexGroup + "')"
	if f.Tests == query.TestsOnly {
		where = append(where, testRow)
	} else {
		where = append(where, "NOT "+testRow)
	}
	for _, fc := range query.Facets {
		v, ok := f.Constraints[fc]
		if !ok {
			continue
		}
		if v == nil {
			where = append(where, fc.Column()+" IS NULL")
			continue
		}
		where = append(where, fc.Column()+" = ?")
		args = append(args, *v)
	}
	where = append(where, "(first_time IS NULL OR first_time <= make_timestamp_ns(CAST(? AS BIGINT)))")
	args = append(args, at.UnixNano())
	return strings.Join(where, " AND "), args
}

// asOf is f's as-of time: f.At, else now.
func asOf(f query.Focus, now time.Time) time.Time {
	if f.At.IsZero() {
		return now
	}
	return f.At
}

// focusRows is the index rows focusWhere keeps for f.
func focusRows(ctx context.Context, db rowQuerier, f query.Focus, now time.Time) ([]query.InstanceRow, error) {
	where, args := focusWhere(f, asOf(f, now))
	rows, err := db.QueryContext(ctx, `SELECT kind, key, app_key, host, repo, branch, env, service, "commit", pid, run_value, day,
		first_time, last_time, first_id, last_id, n, coalesce(test, false), test_run FROM `+sessionInstances+` WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []query.InstanceRow
	for rows.Next() {
		var r query.InstanceRow
		var app, host, repo, branch, env, service, commit, run, testRun sql.NullString
		var pid sql.NullInt64
		var day sql.NullInt32
		var first, last sql.NullTime
		if err := rows.Scan(&r.Kind, &r.Key, &app, &host, &repo, &branch, &env, &service, &commit, &pid, &run, &day,
			&first, &last, &r.FirstID, &r.LastID, &r.N, &r.Test, &testRun); err != nil {
			return nil, err
		}
		r.App = app.String
		r.Host, r.Repo, r.Branch, r.Env, r.Service, r.Commit, r.RunValue = nullStr(host), nullStr(repo), nullStr(branch), nullStr(env), nullStr(service), nullStr(commit), nullStr(run)
		if pid.Valid {
			r.PID = &pid.Int64
		}
		if day.Valid {
			d := int(day.Int32)
			r.Day = &d
		}
		r.First, r.Last = nullTime(first), nullTime(last)
		r.TestRun = nullStr(testRun)
		out = append(out, r)
	}
	return out, rows.Err()
}

// nullStr is s as a pointer, nil for NULL.
func nullStr(s sql.NullString) *string {
	if !s.Valid {
		return nil
	}
	return &s.String
}

// nullTime is t in UTC, zero for NULL.
func nullTime(t sql.NullTime) time.Time {
	if !t.Valid {
		return time.Time{}
	}
	return t.Time.UTC()
}

// sessionInstances is the index view over every part.
const sessionInstances = "memory.main.all_instances"
