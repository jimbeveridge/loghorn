package query

import (
	"strconv"
	"strings"
	"time"

	"github.com/jimbeveridge/loghorn/internal/record"
)

// maxInList is the most instance ids in one IN list of Cond.
const maxInList = 1000

// focusCols names, for one relation, the columns a resolved focus's
// condition reads, and how it writes a value: Cond's binds parameters over
// all_records, ModelCond's writes literals over the model views.
type focusCols struct {
	// env is deployment.environment.name (a group row's facet); envKey is
	// the record's environment (_env), which an env focus cuts by.
	inst, pid, service, env, envKey, app, id, time string
	// ident is the expression of an identity attribute read resource
	// first, strings only, "" as NULL (record.Identity).
	ident func(attr string) string
	str   func(s string) (string, error)
	num   func(n int64) string
	// ts is a time value; up rounds a time a relation stores more coarsely
	// up instead of down, so an inclusive upper bound keeps its record.
	ts func(t time.Time, up bool) (string, error)
}

// recordsIdent reads attr from all_records' attributes JSON, resource first,
// as duckstore's rebuild does.
func recordsIdent(attr string) string {
	one := func(key string) string {
		p := sqlLit(jsonPointerOf(key))
		return "CASE WHEN json_type(attributes, " + p + ") = 'VARCHAR' THEN nullif(json_extract_string(attributes, " + p + "), '') END"
	}
	return "coalesce(" + one("otel.resource."+attr) + ", " + one(attr) + ")"
}

func jsonPointerOf(key string) string {
	return "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}

func sqlLit(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// Cond is the condition selecting r's records from all_records (and any
// relation with its columns), its values bound through bind, which records
// a parameter and returns its placeholder. It cuts by the overall time
// window first, then by the focus's environment when it has one (_env = ?),
// then by each row's kind:
//   - instance: "service.instance.id" IN (…);
//   - pid: the app, the _id bounds, the pid, service and host;
//   - launch: the app, the _id bounds, the service and the launch id;
//   - group: the app, the _id bounds, the UTC day and every facet, on
//     records with no instance id, pid or launch id.
//
// An empty focus, or one whose rows have no time, gives "false": untimed
// records are outside every focused selection.
//
// The instance disjunct has no app cut of its own: callers put Cond beside
// the relation's app condition (the focus's App).
func (r *Resolved) Cond(bind func(v any) string) string {
	ns := func(t time.Time) string { return "make_timestamp_ns(CAST(" + bind(t.UnixNano()) + " AS BIGINT))" }
	c := focusCols{
		inst: `"service.instance.id"`, pid: `"process.pid"`, service: `"service.name"`,
		env: `"deployment.environment.name"`, envKey: "_env", app: "_app_key", id: "_id", time: "_time",
		ident: recordsIdent,
		str:   func(s string) (string, error) { return bind(s), nil },
		num:   func(n int64) string { return bind(n) },
		ts:    func(t time.Time, _ bool) (string, error) { return ns(t), nil },
	}
	s, _ := r.cond(c) // binding never fails
	return s
}

// bound is r's Cond with its parameters, for a relation; "" and no
// arguments for a nil r (no focus).
func (r *Resolved) bound() (string, []any) {
	if r == nil {
		return "", nil
	}
	var args []any
	c := r.Cond(func(v any) string {
		args = append(args, v)
		return "?"
	})
	return c, args
}

// ModelCond is Cond over the model views (logs, spans), whose identity
// columns are read resource first, with literal values, for generated SQL.
// It fails only on a value no DuckDB literal can hold.
func (r *Resolved) ModelCond() (string, error) {
	c := focusCols{
		inst: `"service.instance.id"`, pid: `"process.pid"`, service: `"service.name"`,
		env: `"deployment.environment.name"`, envKey: "env_key", app: "app_key", id: "seq", time: `"time"`,
		ident: func(attr string) string { return `"` + strings.ReplaceAll(attr, `"`, `""`) + `"` },
		str:   quoteString,
		num:   func(n int64) string { return strconv.FormatInt(n, 10) },
		ts: func(t time.Time, up bool) (string, error) {
			// "time" holds microseconds.
			t = t.UTC()
			if tr := t.Truncate(time.Microsecond); up && !tr.Equal(t) {
				t = tr.Add(time.Microsecond)
			} else {
				t = tr
			}
			return timestampLit(t)
		},
	}
	return r.cond(c)
}

func (r *Resolved) cond(c focusCols) (string, error) {
	if r == nil || r.Empty || r.From.IsZero() || r.To.IsZero() {
		return "false", nil
	}
	from, err := c.ts(r.From, false)
	if err != nil {
		return "", err
	}
	to, err := c.ts(r.To, true)
	if err != nil {
		return "", err
	}
	window := c.time + " BETWEEN " + from + " AND " + to
	// The env cut binds right after the window, as the text reads.
	if e := r.Focus.Env(); e != "" {
		lit, err := c.str(e)
		if err != nil {
			return "", err
		}
		window += " AND " + c.envKey + " = " + lit
	}

	var ors []string
	var ids []string
	flushIDs := func() {
		if len(ids) > 0 {
			ors = append(ors, c.inst+" IN ("+strings.Join(ids, ", ")+")")
			ids = nil
		}
	}
	eq := func(col string, v *string) (string, error) {
		if v == nil {
			return col + " IS NULL", nil
		}
		s, err := c.str(*v)
		if err != nil {
			return "", err
		}
		return col + " IS NOT DISTINCT FROM " + s, nil
	}
	// Instance ids first, so the IN lists' parameters come before the
	// other rows' in bind order as in the text. A process split between
	// environments has a row per environment: its id is listed once.
	seen := map[string]bool{}
	for _, row := range r.Rows {
		if row.Kind != record.IndexInstance || seen[row.Key] {
			continue
		}
		seen[row.Key] = true
		s, err := c.str(row.Key)
		if err != nil {
			return "", err
		}
		if ids = append(ids, s); len(ids) == maxInList {
			flushIDs()
		}
	}
	flushIDs()
	noLaunch := c.ident(record.RunIDField)
	for _, row := range r.Rows {
		var parts []string
		add := func(s string, err error) error {
			if err != nil {
				return err
			}
			parts = append(parts, s)
			return nil
		}
		appIDs := func() error {
			app, err := c.str(row.App)
			if err != nil {
				return err
			}
			parts = append(parts, c.app+" = "+app, c.id+" BETWEEN "+c.num(row.FirstID)+" AND "+c.num(row.LastID))
			return nil
		}
		switch row.Kind {
		case record.IndexPid:
			if row.PID == nil {
				continue
			}
			if err := appIDs(); err != nil {
				return "", err
			}
			parts = append(parts, c.pid+" = "+c.num(*row.PID))
			if err := add(eq(c.service, row.Service)); err != nil {
				return "", err
			}
			parts = append(parts, c.inst+" IS NULL")
			if err := add(eq(c.ident(record.AttrHost), row.Host)); err != nil {
				return "", err
			}
		case record.IndexLaunch:
			if err := appIDs(); err != nil {
				return "", err
			}
			parts = append(parts, c.inst+" IS NULL", c.pid+" IS NULL")
			if err := add(eq(c.service, row.Service)); err != nil {
				return "", err
			}
			id, err := c.str(record.LaunchID(row.Key))
			if err != nil {
				return "", err
			}
			parts = append(parts, noLaunch+" = "+id)
		case record.IndexGroup:
			if row.Day == nil {
				continue // untimed records: outside every focus
			}
			if err := appIDs(); err != nil {
				return "", err
			}
			start := time.Unix(int64(*row.Day)*86400, 0).UTC()
			lo, err := c.ts(start, false)
			if err != nil {
				return "", err
			}
			hi, err := c.ts(start.Add(24*time.Hour), false)
			if err != nil {
				return "", err
			}
			parts = append(parts, c.time+" >= "+lo, c.time+" < "+hi)
			for _, f := range []struct {
				col string
				v   *string
			}{{c.env, row.Env}, {c.service, row.Service}} {
				if err := add(eq(f.col, f.v)); err != nil {
					return "", err
				}
			}
			parts = append(parts, c.inst+" IS NULL", c.pid+" IS NULL")
			for _, f := range []struct {
				attr string
				v    *string
			}{{record.AttrHost, row.Host}, {record.AttrRepo, row.Repo}, {record.AttrBranch, row.Branch}, {record.AttrCommit, row.Commit}} {
				if err := add(eq(c.ident(f.attr), f.v)); err != nil {
					return "", err
				}
			}
			parts = append(parts, noLaunch+" IS NULL")
		default:
			continue
		}
		ors = append(ors, "("+strings.Join(parts, " AND ")+")")
	}
	if len(ors) == 0 {
		return "false", nil
	}
	return "(" + window + " AND (" + strings.Join(ors, " OR ") + "))", nil
}
