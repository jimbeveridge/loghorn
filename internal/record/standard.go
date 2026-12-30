package record

// StandardColumn is an OpenTelemetry attribute the store keeps as a typed
// column of its own, named exactly as the attribute. The attribute stays in
// the attributes JSON too.
type StandardColumn struct {
	Name string
	// Int is a BIGINT column; else it is VARCHAR.
	Int bool
	// Resource is read resource first, strings only, as Identity reads it;
	// any other is the record's own field.
	Resource bool
}

// StandardColumns are the standard attributes, in column order. The list and
// its order are the stored layout: any change needs a new
// duckstore.SchemaVersion.
var StandardColumns = []StandardColumn{
	// HTTP, URL, network.
	{Name: "http.request.method"},
	{Name: "http.response.status_code", Int: true},
	{Name: "http.route"},
	{Name: "http.request.body.size", Int: true},
	{Name: "http.response.body.size", Int: true},
	{Name: "url.full"},
	{Name: "url.path"},
	{Name: "url.query"},
	{Name: "url.scheme"},
	{Name: "server.address"},
	{Name: "server.port", Int: true},
	{Name: "client.address"},
	{Name: "user_agent.original"},
	// Database.
	{Name: "db.system.name"},
	{Name: "db.namespace"},
	{Name: "db.collection.name"},
	{Name: "db.operation.name"},
	{Name: "db.query.summary"},
	{Name: "db.query.text"},
	{Name: "db.response.status_code"},
	{Name: "db.response.returned_rows", Int: true},
	{Name: "db.operation.batch.size", Int: true},
	{Name: "db.stored_procedure.name"},
	// Messaging.
	{Name: "messaging.system.name"},
	{Name: "messaging.operation.name"},
	{Name: "messaging.operation.type"},
	{Name: "messaging.destination.name"},
	{Name: "messaging.destination.template"},
	{Name: "messaging.message.id"},
	{Name: "messaging.consumer.group.name"},
	{Name: "messaging.batch.message_count", Int: true},
	// RPC.
	{Name: "rpc.system.name"},
	{Name: "rpc.method"},
	{Name: "rpc.status_code"},
	// Errors and code.
	{Name: "error.type"},
	{Name: "exception.type"},
	{Name: "exception.message"},
	{Name: "code.function.name"},
	{Name: "code.file.path"},
	{Name: "code.line.number", Int: true},
	// Events, users, tests.
	{Name: "event.name"},
	{Name: "user.id"},
	{Name: "test.case.name"},
	{Name: "test.case.result.status"},
	{Name: "test.suite.name"},
	{Name: "test.suite.run.status"},
	// GenAI.
	{Name: "gen_ai.operation.name"},
	{Name: "gen_ai.provider.name"},
	{Name: "gen_ai.request.model"},
	{Name: "gen_ai.response.model"},
	{Name: "gen_ai.usage.input_tokens", Int: true},
	{Name: "gen_ai.usage.output_tokens", Int: true},
	// Resource, resource value first.
	{Name: AttrHost, Resource: true},
	{Name: AttrCommit, Resource: true},
}

var standardByName = func() map[string]StandardColumn {
	m := make(map[string]StandardColumn, len(StandardColumns))
	for _, c := range StandardColumns {
		m[c.Name] = c
	}
	return m
}()

// Standard is the standard column for the field path, if it has one.
func Standard(path string) (StandardColumn, bool) {
	c, ok := standardByName[path]
	return c, ok
}
