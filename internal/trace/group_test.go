package trace

import "testing"

func TestSpanGroup(t *testing.T) {
	m := func(kv ...any) map[string]any {
		out := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i].(string)] = kv[i+1]
		}
		return out
	}
	cases := []struct {
		name  string
		kind  string
		attrs map[string]any
		want  string
	}{
		{"gen_ai", "client", m("gen_ai.operation.name", "chat"), "gen_ai"},
		{"messaging", "producer", m("messaging.system.name", "q"), "messaging"},
		{"messaging legacy", "producer", m("messaging.system", "q"), "messaging"},
		{"rpc", "client", m("rpc.system.name", "grpc"), "rpc"},
		{"rpc legacy", "client", m("rpc.system", "grpc"), "rpc"},
		{"db", "client", m("db.system.name", "sqlite"), "db"},
		{"db legacy", "client", m("db.system", "pg"), "db"},
		{"http.server", "server", m("http.request.method", "GET"), "http.server"},
		{"http.server legacy", "server", m("http.method", "GET"), "http.server"},
		{"http.client", "client", m("http.request.method", "GET"), "http.client"},
		{"http.client legacy", "client", m("http.method", "GET"), "http.client"},
		{"gen_ai over http", "client", m("gen_ai.request.model", "x", "http.request.method", "POST"), "gen_ai"},
		{"messaging over rpc", "producer", m("messaging.system.name", "q", "rpc.system.name", "grpc"), "messaging"},
		{"internal db", "internal", m("db.system.name", "sqlite"), "span"},
		{"server db", "server", m("db.system.name", "sqlite"), "span"},
		{"internal http", "internal", m("http.request.method", "GET"), "span"},
		{"nil attrs", "client", nil, "span"},
		{"nil value", "client", m("db.system.name", nil), "span"},
		{"collided attribute", "client", m("attributes.db.system.name", "pg"), "db"},
		{"collided gen_ai", "client", m("attributes.gen_ai.system", "x"), "gen_ai"},
	}
	for _, c := range cases {
		if got := spanGroup(c.kind, c.attrs); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
