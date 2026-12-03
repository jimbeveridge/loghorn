// Package record turns an entry.Entry into the canonical record the web query
// view stores, infers schemas over and queries: one field set whether the line
// came from pino locally or from Cloud Logging.
package record

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jimbeveridge/loghorn/internal/adapter"
	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/entry"
	"gopkg.in/yaml.v3"
)

// Record is one labelled log record in canonical form.
type Record struct {
	Seq           int            // assigned by store.Add, 1-based
	Time          time.Time      // effective time (store fills inherited ones)
	TimeInherited bool           // Time was not the record's own
	Stream        string         // labels.schema, or the span's kind
	AppKey        string         // app key; empty until the store fills it
	Source        string         // SourceLog or SourceOtel; empty means SourceLog, so compare sources with Key().Source
	Fields        map[string]any // canonical dotted path -> string | json.Number | bool | nil | []any
	Raw           []byte         // the line as searched/shown; GitHub prefix stripped
}

// HTTPRequestStream is the stream of a LogEntry that has an httpRequest object
// but no labels.schema, such as a Cloud Run request log
// (run.googleapis.com/requests), which carries no payload at all. Without it
// those records would be skipped and their httpRequest.* fields never get a
// schema.
const HTTPRequestStream = "http-request"

// OTLPSource is the loghorn.source value on a line mapped from an OTLP log
// record (otlp.Source). Such a line carries no stream label; its stream is
// derived by otlpStream.
const OTLPSource = "otlp"

// OTLPDefaultStream is the stream of an OTLP log record with neither an event
// name nor an instrumentation scope name.
const OTLPDefaultStream = "otel"

// otlpStream names an OTLP log line's stream from standard OTel fields only:
// event.name, then otel.scope.name, else OTLPDefaultStream.
func otlpStream(fields map[string]any) string {
	for _, k := range []string{"event.name", "otel.scope.name"} {
		if s, ok := fields[k].(string); ok && s != "" {
			return s
		}
	}
	return OTLPDefaultStream
}

// StreamText and StreamUnlabeled are the streams of a plain-text line and of a
// JSON log with no stream label. Temporary: they go when streams do.
const (
	StreamText      = "text"
	StreamUnlabeled = "log"
)

// Normalize builds the canonical record for e. A line with no JSON object is a
// plain-text record (stream StreamText) unless it is blank, and a JSON log with
// no stream label is a record of StreamUnlabeled, so nothing but a blank line
// is rejected.
//
// Rejection used to keep stray lines out of the store. Callers: the recorder
// (a run's own output: test runner noise, stack traces, and any line from the
// child now becomes a record, which is the point), store.Preload and
// store.openWriter's text import (stored text files hold every line, so lines
// once skipped are now imported), and duckstore's rebuild of a stored _raw
// (every stored row already normalized, so the same row normalizes again). No
// caller relied on rejection for correctness.
func Normalize(e entry.Entry, in config.Input) (Record, bool) {
	raw := bytes.TrimSpace(e.Raw)

	var obj map[string]any
	switch {
	case len(raw) > 0 && raw[0] == '{':
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&obj); err != nil || obj == nil {
			return plainText(e, raw)
		}
		if r, ok := spanRecord(obj, raw); ok {
			return r, true
		}
	case e.JSON != nil:
		// The adapter's map holds YAML integers as float64, which loses
		// 64-bit IDs; decode the document again so ints stay exact.
		var y map[string]any
		if yaml.Unmarshal(raw, &y) == nil && y != nil {
			obj = numberize(y).(map[string]any)
		} else {
			obj = numberize(e.JSON).(map[string]any)
		}
	default:
		return plainText(e, raw)
	}

	sev := e.Severity

	n := normalizer{obj: obj, naming: in.FieldNaming, fields: map[string]any{}, used: map[string]bool{}, top: map[string]bool{}}
	n.promote(sev)
	n.w = newPathWriter(n.fields)
	n.w.protected = map[string]bool{}
	for k := range n.fields {
		n.w.protected[k] = true
	}
	n.payload()

	stream, _ := n.fields["labels.schema"].(string)
	if stream == "" && n.fields["loghorn.source"] == OTLPSource {
		stream = otlpStream(n.fields)
	}
	if stream == "" && n.httpRequest {
		stream = HTTPRequestStream
	}
	if stream == "" {
		stream = StreamUnlabeled
	}
	r := Record{Stream: stream, Source: SourceLog, AppKey: AppKey(n.fields), Fields: n.fields, Raw: append([]byte(nil), raw...)}
	if ts, ok := n.fields["timestamp"].(string); ok {
		if t, err := time.Parse(time.RFC3339, ts); err == nil {
			r.Time = t
		}
	}
	if r.Time.IsZero() {
		// adapter.ParseLine already put a GitHub Actions line prefix's time
		// here when the JSON had none.
		r.Time = e.Timestamp
	}
	return r, true
}

// plainText builds the record of a line that is not a JSON object. Fields:
// message (the line without its line ending), severity when the adapter
// detected one, timestamp when it has the line's own time.
func plainText(e entry.Entry, raw []byte) (Record, bool) {
	// A GitHub Actions prefix is not part of the line: its time is the
	// record's when the adapter found none.
	ts := e.Timestamp
	if rest, pt, ok := adapter.StripActionsPrefix(raw); ok {
		raw = bytes.TrimSpace(rest)
		if ts.IsZero() {
			ts = pt
		}
	}
	if len(raw) == 0 {
		return Record{}, false
	}
	fields := map[string]any{"message": string(raw)}
	if e.Severity != entry.SevDefault {
		fields["severity"] = e.Severity.String()
	}
	if !ts.IsZero() {
		fields["timestamp"] = ts.UTC().Format(time.RFC3339Nano)
	}
	return Record{Stream: StreamText, Source: SourceLog, AppKey: AppKey(fields), Fields: fields,
		Raw: append([]byte(nil), raw...), Time: ts}, true
}

type normalizer struct {
	obj    map[string]any
	naming config.FieldNaming
	fields map[string]any
	used   map[string]bool // root keys consumed by promotion
	top    map[string]bool // first path segments written by promotion
	w      *pathWriter     // payload and root keys; literal dotted keys beat nested ones

	httpRequest bool // the LogEntry has an httpRequest object
}

// lookup finds the LogEntry key camel under the configured spelling, as
// adapter.field does. It returns the key actually present.
func (n *normalizer) lookup(camel string) (key string, v any, ok bool) {
	if n.naming != config.NamingSnake {
		if v, ok := n.obj[camel]; ok {
			return camel, v, true
		}
		if n.naming == config.NamingCamel {
			return "", nil, false
		}
	}
	k := snakeCase(camel)
	v, ok = n.obj[k]
	return k, v, ok
}

func snakeCase(camel string) string {
	var b strings.Builder
	for i := 0; i < len(camel); i++ {
		if c := camel[i]; c >= 'A' && c <= 'Z' {
			b.WriteByte('_')
			b.WriteByte(c + 'a' - 'A')
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// set stores v under the canonical name, flattening maps.
func (n *normalizer) set(name string, v any) {
	n.top[strings.SplitN(name, ".", 2)[0]] = true
	flatten(n.fields, name, v)
}

func (n *normalizer) promote(sev entry.Severity) {
	// timestamp <- timestamp | time
	for _, k := range []string{"timestamp", "time"} {
		if v, ok := n.obj[k]; ok {
			n.used[k] = true
			n.set("timestamp", v)
			break
		}
	}
	if _, ok := n.obj["severity"]; ok {
		n.used["severity"] = true
		n.set("severity", sev.String())
	}
	// labels <- labels | logging.googleapis.com/labels
	for _, k := range []string{"labels", "logging.googleapis.com/labels"} {
		if v, ok := n.obj[k]; ok {
			n.used[k] = true
			n.set("labels", v)
		}
	}
	for _, name := range []string{"trace", "spanId"} {
		if v, ok := n.obj["logging.googleapis.com/"+name]; ok {
			n.used["logging.googleapis.com/"+name] = true
			n.set(name, v)
		}
	}
	for _, name := range []string{"trace", "spanId", "httpRequest", "resource", "receiveTimestamp",
		"insertId", "logName", "sourceLocation", "operation", "traceSampled"} {
		if k, v, ok := n.lookup(name); ok {
			n.used[k] = true
			n.set(name, v)
			if name == "httpRequest" {
				_, n.httpRequest = v.(map[string]any)
			}
		}
	}
	if k, v, ok := n.lookup("textPayload"); ok {
		n.used[k] = true
		n.set("message", v)
	}
}

// payload flattens jsonPayload and every unconsumed root key. A payload path
// that starts with a promoted name keeps a jsonPayload. prefix so it cannot
// overwrite the promoted value.
func (n *normalizer) payload() {
	add := func(path string, v any) {
		lit := strings.Contains(path, ".")
		if n.top[strings.SplitN(path, ".", 2)[0]] {
			path = "jsonPayload." + path
		}
		n.w.flatten(path, v, lit)
	}
	if k, v, ok := n.lookup("jsonPayload"); ok {
		if m, isMap := v.(map[string]any); isMap {
			n.used[k] = true
			for _, key := range sortedKeys(m) {
				add(key, m[key])
			}
		}
	}
	for _, key := range sortedKeys(n.obj) {
		if !n.used[key] {
			// Root keys cannot collide with promotion: promoted keys are consumed.
			n.w.flatten(key, n.obj[key], strings.Contains(key, "."))
		}
	}
}

func sortedKeys(m map[string]any) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// flatten writes v at path, recursing into maps; arrays stay whole. An empty
// map is kept as a nil leaf so the field is not lost.
func flatten(out map[string]any, path string, v any) {
	m, ok := v.(map[string]any)
	if !ok {
		out[path] = v
		return
	}
	if len(m) == 0 {
		out[path] = nil
		return
	}
	for _, k := range sortedKeys(m) {
		flatten(out, path+"."+k, m[k])
	}
}

// numberize converts decoded YAML/JSON values to the canonical leaf types:
// float64 and the YAML integer types become json.Number.
func numberize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = numberize(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = numberize(x)
		}
		return out
	case float64:
		return json.Number(strconv.FormatFloat(t, 'f', -1, 64))
	case int:
		return json.Number(strconv.Itoa(t))
	case int64:
		return json.Number(strconv.FormatInt(t, 10))
	case uint64:
		return json.Number(strconv.FormatUint(t, 10))
	default:
		return v
	}
}
