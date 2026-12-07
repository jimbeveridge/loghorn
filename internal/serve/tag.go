package serve

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"

	"github.com/jimbeveridge/loghorn/internal/ingest"
)

// serviceKeys are the top-level keys a record may already name its service
// with (see record.AppKey); "resource" holds Cloud Logging's labels.
var serviceKeys = []string{"service.name", "service.namespace", "otel.resource.service.namespace", "resource"}

// tagRecord makes a run's JSON record name its service, run and identity
// (attrs: host.name, vcs.*), so the stored record carries them as fields. A
// record that already names a service keeps it, and one that has an attr's
// key (top-level or under otel.resource) keeps its value; non-JSON lines are
// returned as they are. Plain-text lines get the same identity another way,
// from their recorder's Options.Attrs (router.recorderFor, adopt.go): a new
// attribute that run adds must be threaded through both paths.
func tagRecord(rec []byte, service, runID string, attrs map[string]string) []byte {
	c := bytes.TrimSpace(ingest.CompactRecord(rec))
	if len(c) < 2 || c[0] != '{' {
		return rec
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(c, &m) != nil {
		return rec
	}
	var add [][]byte
	named := false
	for _, k := range serviceKeys {
		if _, ok := m[k]; ok {
			named = true
		}
	}
	if service != "" && !named {
		add = append(add, field("service.name", service))
	}
	if _, ok := m["loghorn.run.id"]; runID != "" && !ok {
		add = append(add, field("loghorn.run.id", runID))
	}
	if len(attrs) > 0 {
		var res map[string]json.RawMessage
		if r, ok := m["otel.resource"]; ok {
			_ = json.Unmarshal(r, &res)
		}
		for _, k := range slices.Sorted(maps.Keys(attrs)) {
			_, top := m[k]
			_, flat := m["otel.resource."+k]
			_, nested := res[k]
			if !top && !flat && !nested {
				add = append(add, field(k, attrs[k]))
			}
		}
	}
	if len(add) == 0 {
		return rec
	}
	out := []byte{'{'}
	out = append(out, bytes.Join(add, []byte{','})...)
	if len(m) > 0 {
		out = append(out, ',')
	}
	return append(out, c[1:]...)
}

func field(k, v string) []byte {
	kb, _ := json.Marshal(k)
	vb, _ := json.Marshal(v)
	return append(append(kb, ':'), vb...)
}
