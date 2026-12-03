package trace

import "strings"

// Span colour groups of the waterfall (Node.Type; trace.js typeGroup).
const (
	groupGenAI      = "gen_ai"
	groupMessaging  = "messaging"
	groupRPC        = "rpc"
	groupDB         = "db"
	groupHTTPServer = "http.server"
	groupHTTPClient = "http.client"
	groupSpan       = "span"
)

// attr is a span attribute's value in a span record's fields: stored under
// its own key, or under attributes.<key> when it collided with a span field.
func attr(f map[string]any, key string) any {
	if v := f[key]; v != nil {
		return v
	}
	return f["attributes."+key]
}

func hasAttr(f map[string]any, keys ...string) bool {
	for _, k := range keys {
		if attr(f, k) != nil {
			return true
		}
	}
	return false
}

var groupRules = []struct {
	group string
	match func(kind string, f map[string]any) bool
}{
	{groupGenAI, func(_ string, f map[string]any) bool {
		for k, v := range f {
			if v != nil && strings.HasPrefix(strings.TrimPrefix(k, "attributes."), "gen_ai.") {
				return true
			}
		}
		return false
	}},
	{groupMessaging, func(_ string, f map[string]any) bool { return hasAttr(f, "messaging.system.name", "messaging.system") }},
	{groupRPC, func(_ string, f map[string]any) bool { return hasAttr(f, "rpc.system.name", "rpc.system") }},
	{groupDB, func(k string, f map[string]any) bool {
		return k == "client" && hasAttr(f, "db.system.name", "db.system")
	}},
	{groupHTTPServer, func(k string, f map[string]any) bool {
		return k == "server" && hasAttr(f, "http.request.method", "http.method")
	}},
	{groupHTTPClient, func(k string, f map[string]any) bool {
		return k == "client" && hasAttr(f, "http.request.method", "http.method")
	}},
}

// spanGroup is a span's colour group in the waterfall, worked out when the
// trace is read from its kind (as written) and its record's fields: the
// first matching rule wins, else "span". An attribute is present when it
// has a non-nil value.
func spanGroup(kind string, f map[string]any) string {
	for _, r := range groupRules {
		if r.match(kind, f) {
			return r.group
		}
	}
	return groupSpan
}
