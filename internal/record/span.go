package record

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// Sources of a record: the log file's records, or spans from -otel.
const (
	SourceLog  = "log"
	SourceOtel = "otel"
)

// SourceOrLog returns the record's source; an empty Source means SourceLog.
func (r Record) SourceOrLog() string {
	if r.Source == "" {
		return SourceLog
	}
	return r.Source
}

// SourceRuns is the source of a query over loghorn.runs, one row per run
// (query.ParseQuerySource). No record has it: ParseSource refuses it, so it
// never names field settings, an ingest path or a stored record's source.
const SourceRuns = "runs"

// RunsJSONSQL is the SQL of a loghorn.runs row as its JSON object's text,
// over the view's column names: every column, NULL as null, times as
// RFC 3339 UTC strings. It is what a runs query's search matches (RunSQL's
// _text, ToSQL's search) and what a runs row is rebuilt from.
const RunsJSONSQL = `CAST(json_object('key', key, 'app_key', app_key, 'env_key', env_key, 'service', service, 'env', env, 'host', host, 'repo', repo, 'branch', branch, 'commit', "commit", 'pid', pid, 'first_time', strftime(timezone('UTC', first_time), '%Y-%m-%dT%H:%M:%S.%fZ'), 'last_time', strftime(timezone('UTC', last_time), '%Y-%m-%dT%H:%M:%S.%fZ'), 'duration_ms', duration_ms, 'records', records, 'instances', instances, 'is_test', is_test, 'test_run', test_run, 'test_run_key', test_run_key) AS VARCHAR)`

// ParseSource validates a source value; "" means SourceLog.
func ParseSource(s string) (string, bool) {
	switch s {
	case "", SourceLog:
		return SourceLog, true
	case SourceOtel:
		return SourceOtel, true
	}
	return "", false
}

// DefaultApp is the app key of a record that names none, until the store
// is given another fallback.
const DefaultApp = "default"

// AppKey returns the app a record belongs to: the first non-empty
// string among the service namespace, service name and GCP service_name
// fields, else "".
func AppKey(fields map[string]any) string {
	for _, k := range []string{"otel.resource.service.namespace", "service.namespace", "service.name", "resource.labels.service_name"} {
		if v, _ := fields[k].(string); v != "" {
			return v
		}
	}
	return ""
}

// isSpan reports whether obj has span shape: string span_id and start, and no
// labels.schema in any spelling (such a line is a log line).
func isSpan(obj map[string]any) bool {
	if _, ok := obj["span_id"].(string); !ok {
		return false
	}
	if _, ok := obj["start"].(string); !ok {
		return false
	}
	if _, ok := obj["labels.schema"]; ok {
		return false
	}
	for _, k := range []string{"labels", "logging.googleapis.com/labels"} {
		if m, ok := obj[k].(map[string]any); ok {
			if _, ok := m["schema"]; ok {
				return false
			}
		}
	}
	return true
}

// NormalizeSpan builds the record for a span line. It returns false unless the
// line is a JSON object of span shape.
func NormalizeSpan(line []byte) (Record, bool) {
	raw := bytes.TrimSpace(line)
	if len(raw) == 0 || raw[0] != '{' {
		return Record{}, false
	}
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return Record{}, false
	}
	return spanRecord(obj, raw)
}

// spanRecord converts an already decoded span-shaped object.
func spanRecord(obj map[string]any, raw []byte) (Record, bool) {
	if !isSpan(obj) {
		return Record{}, false
	}
	fields := map[string]any{}
	for _, k := range sortedKeys(obj) {
		if k != "attributes" {
			flatten(fields, k, obj[k])
		}
	}
	start, _ := obj["start"].(string)
	attrs, isMap := obj["attributes"].(map[string]any)
	// span.event_count makes the number of span events a column.
	evs, _ := obj["events"].([]any)
	fields["span.event_count"] = json.Number(strconv.Itoa(len(evs)))
	fields["timestamp"] = start
	if s, _ := obj["status"].(string); s == "error" {
		fields["severity"] = "ERROR"
	} else {
		fields["severity"] = "INFO"
	}
	if !isMap {
		if v, ok := obj["attributes"]; ok {
			fields["attributes"] = v
		}
	}
	// Attributes go through their own writer: a literal dotted key beats a
	// nested expansion of the same path (the loser moves to _nested.), while a
	// path that meets one of the span's own fields, or sits above or beneath
	// another attribute's path, is moved whole to attributes.<key>.
	aw := newPathWriter(map[string]any{})
	for _, k := range sortedKeys(attrs) {
		// Flatten into a scratch map first: a map-valued attribute expands to
		// dotted keys that can collide with a span key even when k itself
		// does not.
		scratch := newPathWriter(map[string]any{})
		scratch.flatten(k, attrs[k], strings.Contains(k, "."))
		collides := false
		for sk := range scratch.fields {
			if spanKeyTaken(fields, sk) || pathKinTaken(aw.fields, sk) {
				collides = true
				break
			}
		}
		if collides {
			aw.flatten("attributes."+k, attrs[k], strings.Contains(k, "."))
			continue
		}
		for sk, v := range scratch.fields {
			aw.put(sk, v, scratch.literal[sk])
		}
	}
	for k, v := range aw.fields {
		fields[k] = v
	}
	r := Record{Source: SourceOtel, AppKey: AppKey(fields), Fields: fields, Raw: append([]byte(nil), raw...)}
	if t, err := time.Parse(time.RFC3339Nano, start); err == nil {
		r.Time = t
	}
	return r, true
}

// spanOwnFields are the span record fields that are not span attributes: the
// span line's own keys and those spanRecord adds.
var spanOwnFields = map[string]bool{
	"trace_id": true, "span_id": true, "parent_span_id": true, "name": true, "kind": true,
	"start": true, "end": true, "duration_ms": true, "status": true, "status_message": true,
	"events": true, "links": true, "service.name": true, "loghorn.run.id": true,
	"span.event_count": true, "timestamp": true, "severity": true, "attributes": true,
}

// IsSpanAttribute reports whether a span record field came from the span's
// attributes. Attributes are flattened to top-level paths, or under
// attributes. when they collide with a span field.
func IsSpanAttribute(path string) bool {
	if strings.HasPrefix(path, "attributes.") {
		return true
	}
	if spanOwnFields[path] || strings.HasPrefix(path, "otel.resource.") || strings.HasPrefix(path, "otel.scope.") {
		return false
	}
	for _, p := range []string{"events.", "links."} {
		if strings.HasPrefix(path, p) {
			return false
		}
	}
	return true
}

// pathKinTaken reports whether an ancestor path of key, or a path beneath it,
// is a field of m. The key itself does not count: pathWriter settles that.
func pathKinTaken(m map[string]any, key string) bool {
	for i := 0; i < len(key); i++ {
		if key[i] == '.' {
			if _, ok := m[key[:i]]; ok {
				return true
			}
		}
	}
	for k := range m {
		if strings.HasPrefix(k, key+".") {
			return true
		}
	}
	return false
}

// spanKeyTaken reports whether key, an ancestor path of it, or a key beneath
// it is already a field.
func spanKeyTaken(fields map[string]any, key string) bool {
	if _, ok := fields[key]; ok {
		return true
	}
	for i := 0; i < len(key); i++ {
		if key[i] == '.' {
			if _, ok := fields[key[:i]]; ok {
				return true
			}
		}
	}
	for k := range fields {
		if strings.HasPrefix(k, key+".") {
			return true
		}
	}
	return false
}
