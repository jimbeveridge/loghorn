package duckstore

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/jimbeveridge/loghorn/internal/record"
	"github.com/jimbeveridge/loghorn/internal/schema"
)

// ModelTable is one table of the SQL table model (query.SQLHeader): the
// records of Source (logs for log records, spans for spans), with a typed
// column per field.
type ModelTable struct {
	Source string
	Fields []schema.Field
}

// modelColumns are the model's own columns; a field with one of these names
// (in any case) has no column.
var modelColumns = []string{"seq", "time", "app_key", "raw", "attributes"}

// FixedFields are the fields every model table has a column for, in column
// order, whether or not any record carries them. The type is the default,
// used only when the schema has no field of that path (see WithFixed).
var FixedFields = []schema.Field{
	{Path: "service.namespace", Type: schema.TString},
	{Path: "otel.scope.name", Type: schema.TString},
	{Path: "trace_id", Type: schema.TString},
	{Path: "span_id", Type: schema.TString},
	{Path: "parent_span_id", Type: schema.TString},
	{Path: "span.kind", Type: schema.TString},
	{Path: "severity", Type: schema.TString},
	{Path: "message", Type: schema.TString},
	{Path: "duration_ms", Type: schema.TFloat},
}

// WithFixed is a copy of s whose Fields hold every FixedFields path: the
// schema's own field when it has one, else the default.
func WithFixed(s schema.Schema) schema.Schema {
	out := s
	out.Fields = slices.Clone(s.Fields)
	for _, f := range FixedFields {
		if !slices.ContainsFunc(s.Fields, func(g schema.Field) bool { return g.Path == f.Path }) {
			out.Fields = append(out.Fields, f)
		}
	}
	return out
}

// ModelDDL is the statements that make the table model m. core makes views
// memory.main.logs and memory.main.spans over the records and their
// archives (one per table of m.Tables), and the schema loghorn with the
// views loghorn.tables, loghorn.instances and loghorn.favorites (m.Favorites).
// Everything is dropped and made again, so a table that is gone loses its
// view. views are statements applied after core, one by one; none yet.
func ModelDDL(m Model) (core, views []string) {
	core = []string{
		"DROP VIEW IF EXISTS memory.main.logs",
		"DROP VIEW IF EXISTS memory.main.spans",
		"DROP SCHEMA IF EXISTS memory.loghorn CASCADE",
		"CREATE SCHEMA memory.loghorn",
		instancesView,
	}
	seen := map[string]bool{}
	for _, t := range m.Tables {
		name := modelTable(t.Source)
		if !seen[name] {
			seen[name] = true
			core = append(core, "CREATE VIEW memory.main."+name+" AS "+modelSelect(t))
		}
	}
	return append(core, favoritesView(m.Favorites), tablesView), nil
}

// modelTable is the model's table name for source: spans for spans, logs
// for everything else.
func modelTable(source string) string {
	if source == record.SourceOtel {
		return "spans"
	}
	return "logs"
}

// instancesView is loghorn.instances: the instance index as the model shows
// it, times as TIMESTAMPTZ and run_key the key of the instance's run (its run
// attribute's value when it has one, else its own key).
const instancesView = `CREATE VIEW memory.loghorn.instances AS
SELECT kind, key, coalesce('run:' || run_value, key) AS run_key, app_key, host, repo, branch, env, service, "commit", pid, day,
  CAST(timezone('UTC', first_time) AS TIMESTAMPTZ) AS first_time, CAST(timezone('UTC', last_time) AS TIMESTAMPTZ) AS last_time,
  first_id, last_id, n
FROM ` + sessionSchema + `all_instances`

// identityColumn is the model's column for identity attribute attr: the
// promoted column where there is one, else the attributes' value read
// resource first, strings only, "" as NULL (record.Identity).
func identityColumn(attr string) string {
	if slices.Contains(record.PromotedColumns, attr) {
		return ident(attr)
	}
	one := func(key string) string {
		p := lit(jsonPointer(key))
		return "CASE WHEN json_type(attributes, " + p + ") = 'VARCHAR' THEN nullif(json_extract_string(attributes, " + p + "), '') END"
	}
	return "coalesce(" + one("otel.resource."+attr) + ", " + one(attr) + ")"
}

// promotedIdentity are the identity columns read from all_records' own
// columns, which relation passes through.
func promotedIdentity() []string {
	var out []string
	for _, a := range record.IdentityColumns {
		if slices.Contains(record.PromotedColumns, a) {
			out = append(out, ident(a))
		}
	}
	return out
}

// tablesView lists the model's tables for discovery: name, ready to paste,
// and columns, each as "name TYPE" with the name quoted where SQL needs it.
const tablesView = `CREATE VIEW memory.loghorn.tables AS
SELECT c.table_name AS name,
  string_agg(CASE WHEN regexp_full_match(c.column_name, '[a-z_][a-z0-9_]*')
      AND c.column_name NOT IN (SELECT keyword_name FROM duckdb_keywords() WHERE keyword_category <> 'unreserved')
    THEN c.column_name ELSE '"' || replace(c.column_name, '"', '""') || '"' END
    || ' ' || replace(c.data_type, 'TIMESTAMP WITH TIME ZONE', 'TIMESTAMPTZ'), ', ' ORDER BY c.column_index) AS columns
FROM duckdb_columns() c
WHERE c.database_name = 'memory' AND c.schema_name = 'main' AND c.table_name IN ('logs', 'spans')
GROUP BY c.table_name
ORDER BY c.table_name`

// modelSelect is the body of t's view.
func modelSelect(t ModelTable) string {
	// DuckDB names are case-insensitive: of fields whose names differ only
	// in case, the one with the most values gets the column.
	best := map[string]schema.Field{}
	for _, f := range t.Fields {
		k := strings.ToLower(f.Path)
		if b, ok := best[k]; !ok || f.Count > b.Count {
			best[k] = f
		}
	}
	for _, c := range modelColumns {
		delete(best, c)
	}
	// A fixed path wins a case clash with a tallied field, whatever the counts.
	for _, fx := range FixedFields {
		for _, f := range t.Fields {
			if f.Path == fx.Path {
				best[strings.ToLower(fx.Path)] = f
				break
			}
		}
	}
	for _, c := range record.IdentityColumns {
		delete(best, strings.ToLower(c))
	}
	// The fixed columns come first, in FixedFields order, then the others.
	var cols, rest []schema.Field
	for _, fx := range FixedFields {
		if b, ok := best[strings.ToLower(fx.Path)]; ok && b.Path == fx.Path {
			cols = append(cols, b)
		}
	}
	for _, f := range t.Fields {
		if b, ok := best[strings.ToLower(f.Path)]; ok && b.Path == f.Path && !slices.ContainsFunc(FixedFields, func(x schema.Field) bool { return x.Path == f.Path }) {
			rest = append(rest, f)
		}
	}
	cols = append(cols, rest...)
	out := []string{"_id AS seq", `CAST(timezone('UTC', _time) AS TIMESTAMPTZ) AS "time"`, "_app_key AS app_key", "_text AS raw"}
	for _, a := range record.IdentityColumns {
		out = append(out, identityColumn(a)+" AS "+ident(a))
	}
	for i, f := range cols {
		out = append(out, modelValue("v"+itoa(i), f.Type)+" AS "+ident(f.Path))
	}
	out = append(out, "attributes")
	return "SELECT " + strings.Join(out, ", ") + " FROM (" + relation(t.Source, "*", cols, "", promotedIdentity(), lit) + ")"
}

// modelValue is the model's value of v, Relation's value of a field of type
// t: durations in milliseconds rounded to 15 significant digits (as
// query.Round15), times as TIMESTAMPTZ, JSON as JSON.
func modelValue(v string, t schema.Type) string {
	switch norm(t) {
	case schema.TDuration:
		return "(CASE WHEN " + v + " IS NOT NULL THEN CAST(format('{:.15g}', " + v + " * 1000) AS DOUBLE) END)"
	case schema.TTimestamp:
		return "CAST(timezone('UTC', " + v + ") AS TIMESTAMPTZ)"
	case schema.TJSON:
		return "TRY_CAST(" + v + " AS JSON)"
	}
	return v
}

// ReadOnly runs fn on a connection of its own inside a read-only
// transaction, so nothing fn runs can write.
func (e *Engine) ReadOnly(ctx context.Context, fn func(conn *sql.Conn) error) error {
	conn, err := e.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN TRANSACTION READ ONLY"); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	return fn(conn)
}

// WithModel makes the table model of core and views (ModelDDL), unless it
// is what was made last, and runs fn while no other call can replace it.
// core runs in one transaction; views run after it, one statement each.
func (e *Engine) WithModel(ctx context.Context, core, views []string, fn func() error) error {
	text := strings.Join(core, ";\n") + ";\n-- views\n" + strings.Join(views, ";\n")
	e.modelMu.Lock()
	if text != e.model {
		if err := e.applyModel(ctx, core, views); err != nil {
			e.model = ""
			e.modelMu.Unlock()
			return err
		}
		e.model = text
	}
	e.modelMu.Unlock()
	e.modelMu.RLock()
	defer e.modelMu.RUnlock()
	return fn()
}

func (e *Engine) applyModel(ctx context.Context, core, views []string) error {
	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	for _, s := range core {
		if _, err := tx.ExecContext(ctx, s); err != nil {
			tx.Rollback()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, s := range views {
		if _, err := e.db.ExecContext(ctx, s); err != nil {
			return err
		}
	}
	return nil
}
