package record

import (
	"reflect"
	"slices"
	"testing"
)

func TestStandardColumns(t *testing.T) {
	if n := len(StandardColumns); n != 54 {
		t.Errorf("%d standard columns, want 54", n)
	}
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
