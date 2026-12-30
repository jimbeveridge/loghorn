package record

import (
	"reflect"
	"slices"
	"testing"
)

func TestStandardColumns(t *testing.T) {
	first := PromotedColumns[:len(PromotedColumns)-len(StandardColumns)]
	seen := map[string]bool{}
	var names, ints, resource []string
	for _, c := range StandardColumns {
		if seen[c.Name] || slices.Contains(first, c.Name) {
			t.Errorf("%s is listed twice", c.Name)
		}
		seen[c.Name] = true
		names = append(names, c.Name)
		if c.Int {
			ints = append(ints, c.Name)
		}
		if c.Resource {
			resource = append(resource, c.Name)
		}
		if got, ok := Standard(c.Name); !ok || got != c {
			t.Errorf("Standard(%q) = %v, %v", c.Name, got, ok)
		}
	}
	// The appender is positional: a column added, dropped or moved needs a new
	// SchemaVersion, or an existing store takes values into the wrong columns.
	want := []string{
		"http.request.method", "http.response.status_code", "http.route", "http.request.body.size",
		"http.response.body.size", "url.full", "url.path", "url.query", "url.scheme", "server.address",
		"server.port", "client.address", "user_agent.original", "db.system.name", "db.namespace",
		"db.collection.name", "db.operation.name", "db.query.summary", "db.query.text",
		"db.response.status_code", "db.response.returned_rows", "db.operation.batch.size",
		"db.stored_procedure.name", "messaging.system.name", "messaging.operation.name",
		"messaging.operation.type", "messaging.destination.name", "messaging.destination.template",
		"messaging.message.id", "messaging.consumer.group.name", "messaging.batch.message_count",
		"rpc.system.name", "rpc.method", "rpc.status_code", "error.type", "exception.type",
		"exception.message", "code.function.name", "code.file.path", "code.line.number", "event.name",
		"user.id", "test.case.name", "test.case.result.status", "test.suite.name", "test.suite.run.status",
		"gen_ai.operation.name", "gen_ai.provider.name", "gen_ai.request.model", "gen_ai.response.model",
		"gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens", "host.name", "vcs.ref.head.revision",
	}
	if !slices.Equal(names, want) {
		t.Errorf("standard columns %q, want %q", names, want)
	}
	if !reflect.DeepEqual(PromotedColumns[len(first):], names) {
		t.Errorf("PromotedColumns end in %v, want the standard columns", PromotedColumns[len(first):])
	}
	if want := []string{"http.response.status_code", "http.request.body.size", "http.response.body.size", "server.port",
		"db.response.returned_rows", "db.operation.batch.size", "messaging.batch.message_count", "code.line.number",
		"gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens"}; !reflect.DeepEqual(ints, want) {
		t.Errorf("int columns %v, want %v", ints, want)
	}
	if want := []string{AttrHost, AttrCommit}; !reflect.DeepEqual(resource, want) {
		t.Errorf("resource columns %v, want %v", resource, want)
	}
	for _, p := range []string{"service.name", "HTTP.route", "http.method", ""} {
		if c, ok := Standard(p); ok {
			t.Errorf("Standard(%q) = %v", p, c)
		}
	}
}
