package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/jimbeveridge/loghorn/internal/query"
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
	at := f.At
	if at.IsZero() {
		at = now
	}
	where := []string{"app_key = ?"}
	args := []any{f.App}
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
	rows, err := db.QueryContext(ctx, `SELECT kind, key, app_key, host, repo, branch, env, service, "commit", pid, run_value, day,
		first_time, last_time, first_id, last_id, n FROM `+sessionInstances+` WHERE `+strings.Join(where, " AND "), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	str := func(s sql.NullString) *string {
		if !s.Valid {
			return nil
		}
		return &s.String
	}
	var out []query.InstanceRow
	for rows.Next() {
		var r query.InstanceRow
		var app, host, repo, branch, env, service, commit, run sql.NullString
		var pid sql.NullInt64
		var day sql.NullInt32
		var first, last sql.NullTime
		if err := rows.Scan(&r.Kind, &r.Key, &app, &host, &repo, &branch, &env, &service, &commit, &pid, &run, &day,
			&first, &last, &r.FirstID, &r.LastID, &r.N); err != nil {
			return nil, err
		}
		r.App = app.String
		r.Host, r.Repo, r.Branch, r.Env, r.Service, r.Commit, r.RunValue = str(host), str(repo), str(branch), str(env), str(service), str(commit), str(run)
		if pid.Valid {
			r.PID = &pid.Int64
		}
		if day.Valid {
			d := int(day.Int32)
			r.Day = &d
		}
		if first.Valid {
			r.First = first.Time.UTC()
		}
		if last.Valid {
			r.Last = last.Time.UTC()
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return query.Resolve(f, out, now), nil
}

// sessionInstances is the index view over every part.
const sessionInstances = "memory.main.all_instances"
