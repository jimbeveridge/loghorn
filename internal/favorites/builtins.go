package favorites

import (
	"strings"

	"github.com/jimbeveridge/loghorn/internal/query"
	"github.com/jimbeveridge/loghorn/internal/record"
)

// StackHeader matches the first line of a stack trace from Go, Python, Java
// or Node. It is matched on any line of the message, not only the first,
// because a joined trace starts with the log line before the exception (the
// multi-line joining design), so the header is often the second line. Until
// joining lands, a plain-text trace matches on its header line only, and its
// frames are the neighbouring records.
const StackHeader = "(?m)^(panic: |goroutine \\d+ \\[|Traceback \\(most recent call last\\)|Exception in thread |\\tat |    at )"

// Builtin is a favorite that lives in code. A global favorite with the same
// id overrides it until Reset.
type Builtin struct {
	Favorite
	// ShowEmpty lists the built-in even when its count is 0; the others
	// are listed only when they match something in the range.
	ShowEmpty bool
}

// Filter helpers for the table below.
func eq(field, v string) query.Filter {
	return query.Filter{Field: field, Op: "=", Values: []string{v}}
}
func empty(field string) query.Filter { return query.Filter{Field: field, Op: "empty"} }

// present matches when any of the fields is present (not-empty).
func present(fields ...string) query.Filter {
	f := query.Filter{Field: fields[0], Op: "not-empty"}
	for _, a := range fields[1:] {
		f.Or = append(f.Or, query.Filter{Field: a, Op: "not-empty"})
	}
	return f
}

var severeLevels = []string{"ERROR", "CRITICAL", "ALERT", "EMERGENCY"}

func severe() query.Filter {
	return query.Filter{Field: "severity", Op: "in", Values: append([]string(nil), severeLevels...)}
}

// httpFilters are the HTTP built-ins' filters after span.kind: an HTTP
// method is present, and no gen_ai key is (a gen_ai call over HTTP is Gen AI).
func httpFilters() []query.Filter {
	return []query.Filter{
		present("http.request.method", "http.method"),
		empty("gen_ai.operation.name"),
		empty("gen_ai.system"),
		empty("gen_ai.provider.name"),
	}
}

func builtin(id, name, desc, source string, showEmpty bool, filters ...query.Filter) Builtin {
	return Builtin{
		Favorite: Favorite{
			ID:          id,
			Name:        name,
			Description: desc,
			Query: query.Query{
				Source:  source,
				Range:   query.Range{From: "all", To: "now"},
				Filters: filters,
			},
		},
		ShowEmpty: showEmpty,
	}
}

// Builtins returns the built-in favorites in list order. Each call builds a
// fresh copy, so callers may change what they get.
func Builtins() []Builtin {
	otel, log := record.SourceOtel, record.SourceLog
	var out []Builtin
	for _, k := range []string{"server", "client", "internal", "producer", "consumer"} {
		up := strings.ToUpper(k)
		out = append(out, builtin("kind_"+k, up, "Spans of kind "+up+".", otel, true, eq("span.kind", k)))
	}
	out = append(out,
		builtin("server_http", "Server · HTTP", "Server spans of HTTP requests.", otel, true,
			append([]query.Filter{eq("span.kind", "server")}, httpFilters()...)...),
		builtin("client_db", "Client · DB", "Client spans of database calls.", otel, true,
			eq("span.kind", "client"), present("db.system.name", "db.system")),
		builtin("client_http", "Client · HTTP", "Client spans of outgoing HTTP requests.", otel, false,
			append([]query.Filter{eq("span.kind", "client")}, httpFilters()...)...),
		builtin("rpc", "RPC", "Spans of RPC calls.", otel, false,
			present("rpc.system.name", "rpc.system")),
		builtin("messaging", "Messaging", "Spans of messaging systems.", otel, false,
			present("messaging.system.name", "messaging.system")),
		// The waterfall colours a span Gen AI when it has any gen_ai.* key.
		// A filter can't say "any key with this prefix", so these three
		// keys stand in for the prefix.
		builtin("gen_ai", "Gen AI", "Spans of generative AI calls.", otel, false,
			present("gen_ai.operation.name", "gen_ai.system", "gen_ai.provider.name")),
		builtin("span_errors", "Errors", "Spans with error severity (error status included).", otel, true,
			severe()),
		// Exporters put exception.stacktrace on an exception event (the
		// OTel convention) or straight on the span's attributes.
		builtin("span_stack_dumps", "Stack dumps", "Spans carrying a stack trace, as an attribute or on an exception event.", otel, true,
			func() query.Filter {
				f := present("exception.stacktrace")
				f.Or = append(f.Or, query.Filter{Field: "events", Op: "contains", Values: []string{"exception.stacktrace"}})
				return f
			}()),
		builtin("log_errors", "Errors", "Logs at ERROR severity or above.", log, true,
			severe()),
		builtin("log_stack_dumps", "Stack dumps", "Logs carrying a stack trace.", log, true,
			func() query.Filter {
				f := present("exception.stacktrace", "stack", "stacktrace", "stack_trace", "err.stack", "error.stack")
				f.Or = append(f.Or, query.Filter{Field: "message", Op: "regex", Values: []string{StackHeader}})
				return f
			}()),
	)
	return out
}

// builtinByID returns the built-in with the given id.
func builtinByID(id string) (Builtin, bool) {
	for _, b := range Builtins() {
		if b.ID == id {
			return b, true
		}
	}
	return Builtin{}, false
}
