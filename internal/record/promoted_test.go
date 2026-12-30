package record

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestPromotedOf(t *testing.T) {
	num := func(s string) json.Number { return json.Number(s) }
	cases := []struct {
		name string
		r    Record
		chk  func(Promoted) bool
	}{
		{"resource beats record", Record{Fields: map[string]any{"otel.resource.service.name": "a", "service.name": "b"}},
			func(p Promoted) bool { return p.ServiceName == "a" }},
		{"record only", Record{Fields: map[string]any{"service.name": "b"}},
			func(p Promoted) bool { return p.ServiceName == "b" }},
		{"namespace instance env", Record{Fields: map[string]any{"service.namespace": "n", "otel.resource.service.instance.id": "i", "deployment.environment.name": "prod"}},
			func(p Promoted) bool {
				return p.ServiceNamespace == "n" && p.ServiceInstanceID == "i" && p.DeploymentEnvironmentName == "prod"
			}},
		{"pid", Record{Fields: map[string]any{"otel.resource.process.pid": num("50523")}},
			func(p Promoted) bool { return p.ProcessPID != nil && *p.ProcessPID == 50523 }},
		{"pid string", Record{Fields: map[string]any{"otel.resource.process.pid": "x"}},
			func(p Promoted) bool { return p.ProcessPID == nil }},
		{"pid float", Record{Fields: map[string]any{"process.pid": num("1.5")}},
			func(p Promoted) bool { return p.ProcessPID == nil }},
		{"scope", Record{Fields: map[string]any{"otel.scope.name": "lib"}},
			func(p Promoted) bool { return p.OtelScopeName == "lib" }},
		{"span kind", Record{Source: SourceOtel, Fields: map[string]any{"kind": "SERVER"}},
			func(p Promoted) bool { return p.SpanKind == "server" }},
		{"vcs resource first", Record{Fields: map[string]any{"otel.resource.vcs.ref.head.name": "main", "vcs.ref.head.name": "other", "vcs.repository.url.full": "https://example.com/shop"}},
			func(p Promoted) bool {
				return p.VCSRefHeadName == "main" && p.VCSRepositoryURLFull == "https://example.com/shop"
			}},
		{"vcs not a string", Record{Fields: map[string]any{"vcs.ref.head.name": num("7")}},
			func(p Promoted) bool { return p.VCSRefHeadName == "" }},
		{"log kind", Record{Source: SourceLog, Fields: map[string]any{"kind": "SERVER"}},
			func(p Promoted) bool { return p.SpanKind == "" }},
	}
	for _, c := range cases {
		if p := PromotedOf(c.r); !c.chk(p) {
			t.Errorf("%s: got %+v", c.name, p)
		}
	}
	want := []string{"service.name", "service.namespace", "service.instance.id", "deployment.environment.name", "process.pid", "otel.scope.name", "span.kind", "vcs.repository.url.full", "vcs.ref.head.name"}
	if got := PromotedColumns[:len(want)]; !reflect.DeepEqual(got, want) {
		t.Errorf("PromotedColumns start with %v, want %v", got, want)
	}
}
