package duckstore

// Version 3 adds _ts, _time as the model's "time" shows it (tsExpr), so a
// filter on "time" prunes. It is a column step: no row is rewritten through
// its record, so the migration costs a copy of each archive and an ALTER of
// the DuckDB file's table.

// v2ColumnList is the version 2 records columns, written out: never derived
// from columns, which moves on with each version.
const v2ColumnList = `_id, _time, _time_inherited, _source, _app_key, "service.name", "service.namespace", "service.instance.id", "deployment.environment.name", "process.pid", "otel.scope.name", trace_id, span_id, parent_span_id, "span.kind", severity, message, duration_ms, attributes, _raw`

// addTsRows is the version 3 layout as a SELECT over version 2 rows.
func addTsRows(old string) string {
	return "SELECT " + v2ColumnList + ", " + tsExpr + " AS _ts FROM (" + old + ")"
}

// addTsAlter takes a version 2 records table to version 3 in place.
func addTsAlter(table string) []string {
	return []string{
		"ALTER TABLE " + table + " ADD COLUMN _ts TIMESTAMPTZ",
		"UPDATE " + table + " SET _ts = " + tsExpr,
	}
}
