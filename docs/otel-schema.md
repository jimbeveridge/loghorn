# OpenTelemetry semantic conventions: a display reference

A reference to the OpenTelemetry semantic conventions ("standard schemas") for
a tool that ingests OTLP traces, metrics and logs and must decide how to
**display** each attribute. For every attribute it records the wire type, the
requirement and stability level, the unit, and a *display semantic type* that
says how a viewer should render and group the value.

| | |
|---|---|
| Semantic-conventions version | **v1.45.0** (shown on opentelemetry.io; GitHub release published 2026-11-02) |
| Fetched | 2026-11-20 |
| GenAI conventions | Moved out of the main repo to `open-telemetry/semantic-conventions-genai` (no release version shown there; see section 3.6) |
| Unverified items | Listed in the "Unverified" section near the end; also marked `(unverified)` inline |

Everything below was taken from the pages listed in the Sources section. The
"Display semantic" and "Cardinality" columns are **recommendations for a
viewer**, derived from each attribute's meaning. They are not part of the
specification, except where the spec itself states a cardinality rule (for
example "low cardinality").

## Display semantic vocabulary

| Semantic type | Meaning | Rendering rule |
|---|---|---|
| `instant` | A point in time (ISO 8601 string, or epoch integer) | Absolute time, local-zone toggle; never a duration or a number with separators |
| `duration` | An elapsed time | Scale by unit (ns/us/ms/s/min/h); heatmap + percentiles |
| `count` | A dimensionless quantity, tally, or plain number | Thousands separators fine; sum/rate OK; also used for plain numeric settings such as sampling parameters |
| `bytes` | A size in bytes | Binary scaling (KiB, MiB, GiB) |
| `ratio` | A fraction, normally 0..1 (unit `1`) | Percent; do not scale as a count |
| `money` | A currency amount | No OpenTelemetry attribute is in this class (none found); present for completeness |
| `id` | An identifier | Never comma-format or scale; filter and drill-down only; never group-by when high cardinality |
| `enum` | A closed or semi-closed set of values | Group-by and color; low cardinality |
| `text` | Free text, names, paths, queries | Filter and search; group-by only when the spec says low cardinality |
| `bool` | true / false | Badge or toggle; group-by OK |

Cardinality column: `low` = a bounded set, safe to group by; `high` = unbounded,
filter only.

---

## 1. How the conventions work

### 1.1 Signals

| Signal | Where conventions apply |
|---|---|
| Traces | Span name, span kind, span status, span attributes, span events, span links |
| Metrics | Metric name, instrument, unit, attributes, advisory histogram buckets |
| Logs / events | Log record attributes; an *event* is a log record that has an event name |
| Resource | Attributes describing the entity producing the telemetry (service, host, container, cloud, ...) |
| Profiles | Listed in the overview as a signal area; not covered here |

A **semantic attribute** is defined once in the **attribute registry**
(`/docs/specs/semconv/registry/attributes/`) and *referenced* by the per-signal
conventions (HTTP spans, DB metrics, and so on). The per-signal convention
decides the requirement level of each attribute for that signal; the registry
decides the name, type, stability, description and examples.

### 1.2 Requirement levels

Defined in the YAML schema (`requirement_level`):

| Level | Meaning |
|---|---|
| Required | MUST be provided |
| Conditionally Required | MUST be provided when the stated condition holds (for example "if and only if the operation failed") |
| Recommended | SHOULD be provided (the default level) |
| Opt-In | Not collected by default; the user must enable it (large, sensitive, or high-cardinality values) |

### 1.3 Stability levels

| Level | Notes |
|---|---|
| Stable | No breaking changes to name or meaning |
| Release Candidate | Near-final |
| Beta / Alpha | Exist in the schema; Alpha appears on the registry page (for example `service.criticality`) |
| Development | May change or be removed; the default if no level is declared |
| Deprecated | Superseded; the registry names the replacement or says "no replacement" |

The schema defines five levels: `development`, `alpha`, `beta`,
`release_candidate`, `stable`. Deprecated is a separate marker. A group is
never removed once published; it is deprecated instead.

Stable instrumentations should not emit unstable telemetry by default. The
migration switch for the old HTTP/RPC names is the environment variable
`OTEL_SEMCONV_STABILITY_OPT_IN` (values such as `http`, `http/dup`, `rpc`,
`rpc/dup`). A viewer that ingests data from mixed-age instrumentation should
accept the **old names too** (see the "Renamed attributes" table).

### 1.4 Naming rules

- Lowercase letters, digits, underscores and dots only; start with a letter;
  no consecutive delimiters.
- Dots separate **namespaces** (`telemetry.sdk.name`); underscores separate
  words inside one component (`status_code`).
- Singular for a single entity (`host.name`); plural with an array value when
  it holds several (`process.command_args`).
- Metric names are not pluralized unless counting discrete instances; no
  `_total` suffix. Suffixes in use: `.limit`, `.usage`, `.utilization`,
  `.time`, `.duration`, `.io`.
- **Units do not appear in names** (units are metadata), except where the name
  would be ambiguous.
- `otel.*` is reserved for the OpenTelemetry specification itself.
- Custom attributes: prefix with a reverse domain (`com.acme.shopname`) or a
  unique application name; never reuse an existing convention namespace as a
  prefix.
- Template attributes such as `http.request.header.<key>` expand to one
  attribute per key (`http.request.header.content-type`); the value is a
  string array.

### 1.5 Units (UCUM)

- Use UCUM codes: `s` (seconds, **always** for durations), `ms`, `By` (bytes;
  prefer unprefixed), `1` (dimensionless ratio, for example a utilization).
- Counts use curly-brace annotations in the singular: `{request}`,
  `{connection}`, `{token}`, `{error}`. Never `{requests}`.
- Units apply to **metrics** and, by convention, to attributes whose
  description says so. Attribute units are not in a separate field: the
  attribute **description** carries them (for example "in bytes", "in seconds"),
  so a registry-driven viewer should parse the description or keep a table.

### 1.6 `schema_url` and renames

- A `schema_url` points to a **schema file** that describes the *changes*
  between versions (renames, and so on), not the full state. Schema files are
  immutable once published and are served at `/schemas/<version>`.
- OTLP carries `schema_url` on `ResourceSpans`/`ResourceMetrics`/`ResourceLogs`
  (applies to the Resource and its contents) and on the instrumentation-scope
  messages (applies to that scope's telemetry). When both are set, the scope's
  value wins.
- The last path segment is the version; OpenTelemetry schema versions equal
  semantic-conventions versions (for example `1.45.0`).
- A consumer compares each item's `schema_url` to the version it understands
  and applies the transformations between them (the Collector's Schema
  Translate Processor does this centrally). The page's worked example is a
  rename of `deployment.environment`.
- The exact transformation syntax (for example `rename_attributes`) is in the
  schema-file-format pages, which were not fetched `(unverified)`.

### 1.7 Machine-readable registry and Weaver

- Source of truth: the repository `github.com/open-telemetry/semantic-conventions`.
  Its **`model/`** directory holds the YAML definitions (one subdirectory per
  domain: `http`, `db`, `rpc`, `messaging`, `cicd`, `faas`, `k8s`, `cloud`,
  `process`, ...); `docs/` holds the human-readable Markdown, which is partly
  *generated* from the YAML.
- GenAI (and MCP, OpenAI) conventions now live in
  `github.com/open-telemetry/semantic-conventions-genai` with the same
  `model/` + `docs/` layout.
- YAML shape: `groups:` each with `id`, `type` (`span`, `metric`, `event`,
  `entity`, `attribute_group`), `stability`, `brief`, and `attributes:`
  (each a `ref` to a registry attribute with an optional `requirement_level`,
  and `sampling_relevant`). Spans add `span_kind`; metrics add `metric_name`,
  `instrument` (`counter`, `histogram`, `gauge`, `updowncounter`) and `unit`.
- Attribute fields: `id`, `type`, `stability`, `brief`, `note`, `examples`,
  `deprecated`. Type vocabulary: `string`, `int`, `double`, `boolean`, arrays
  of these (`string[]`, ...), `template[...]` (prefix dictionaries such as
  `http.request.header`), and enums via a `members` list. `any` appears in the
  published docs but its status in the grammar is unclear `(unverified)`.
- **Weaver** (`github.com/open-telemetry/weaver`) is the tool for developing,
  validating, documenting and deploying conventions. Commands: `registry
  check`, `registry resolve` (flatten a registry and its dependencies into one
  artifact), `registry diff`, `registry generate` (templates to code or docs),
  `registry live-check` (check an OTLP stream against a registry), `registry
  emit`.
- **Implication for Loghorn:** rather than hand-maintaining the tables below,
  load the resolved registry (`weaver registry resolve`, or the YAML under
  `model/`) at build time and generate a Go table of
  `name -> {type, unit, stability, deprecated->replacement, enum members}`.
  The registry gives type, stability, description and examples for every
  standard key. It does **not** give a display semantic or an explicit unit
  field for attributes, so keep a small hand-written overlay (this document's
  "Display semantic" column) keyed by attribute name, and derive metric units
  from the `unit` field of metric groups.

---

## 2. General and cross-cutting conventions

### 2.1 Span kinds

| Kind | Meaning |
|---|---|
| `CLIENT` | A request to a remote service where the caller awaits a response (outgoing, synchronous) |
| `SERVER` | Server-side handling of an incoming remote request |
| `PRODUCER` | Starting or scheduling an operation (outgoing, deferred; often ends before the consumer starts) |
| `CONSUMER` | Processing an operation a producer initiated (incoming, deferred; producer does not wait) |
| `INTERNAL` | Default; an operation inside the application |

Span status: `Unset` (default), `Ok` (explicitly validated by an application
developer or operator; final once set; outranks Error), `Error` (a description
is allowed only here). Instrumentation libraries should leave status `Unset`
unless there is an error. Analysis tools should suppress errors on `Ok`
spans.

### 2.2 Span naming rule of thumb

Names must be **low cardinality**. The common patterns:

| Domain | Pattern |
|---|---|
| HTTP | `{method} {http.route}` (server) or `{method} {url.template}` (client, if enabled); else `{method}`; never the raw path |
| Database | `{db.query.summary}`, else `{db.operation.name} {target}`, else `{target}`, else `{db.system.name}` |
| RPC | `{rpc.method}`, else `{rpc.system.name}` |
| Messaging | `{messaging.operation.name} {destination}` |
| GenAI | `{gen_ai.operation.name} {gen_ai.request.model}` |
| FaaS | the function name |

A viewer can therefore **group spans by name** safely when the instrumentation
follows these rules.

### 2.3 Recording errors

| Rule | Detail |
|---|---|
| Failed operation | Set span status `Error` and `error.type`; set `error.type` on the duration metric too (same value on span and metric) |
| Success | Leave status `Unset`; do **not** set `error.type` |
| Status description | Only if it adds non-sensitive information; do not repeat the status code or `error.type` |
| Retried or handled errors | Do not record them on the operation's span or metrics |
| Exceptions | Record an exception once; do not record exceptions the library handles itself; propagated exceptions are recorded (or logged) once |
| Metrics | Prefer one metric covering success and failure, with `error.type` as the discriminator, over separate "failed" metrics |
| `error.message` | Deprecated; not recommended on spans or metrics (unbounded cardinality, overlaps status) |

### 2.4 `error.type`, `exception.*`

| Attribute | Type | Requirement | Stability | Unit / example | Display semantic | Cardinality |
|---|---|---|---|---|---|---|
| `error.type` | string | Conditionally Required (on failure) | Stable | `timeout`, `500`, `java.net.UnknownHostException`; fallback `_OTHER` | enum | low (spec: "predictable and low cardinality") |
| `error.message` | string | (none) | Deprecated | "The user has exceeded their storage quota" | text | high |
| `exception.type` | string | Conditionally Required (required if `exception.message` absent) | Stable | `java.net.ConnectException`, `OSError` (fully qualified class) | enum | low |
| `exception.message` | string | Conditionally Required (required if `exception.type` absent) | Stable | `Division by zero`; may be sensitive | text | high |
| `exception.stacktrace` | string | Recommended | Stable | language-native format | text (multi-line, monospace) | high |
| `exception.escaped` | boolean | Recommended | Deprecated | | bool | low |

How exceptions are carried:

| Form | Status |
|---|---|
| Span event named `exception` | **Deprecated**; still the default for many instrumentations |
| Log record (event) with the `exception.*` attributes | Preferred. Event name: `<operation>.exception` (for example `http.client.request.exception`), or `exception` for global handlers (Development) |

Opt-in env var `OTEL_SEMCONV_EXCEPTION_SIGNAL_OPT_IN`: `logs` (logs only),
`logs/dup` (both). A viewer must therefore look for exceptions in **both**
span events and log records. Suggested severity for exception log records:
FATAL 21, ERROR 17 (unhandled; recommended for SERVER/CONSUMER spans), WARN 13
(handled; recommended for CLIENT/PRODUCER spans), INFO 9, DEBUG 5, TRACE 1.

### 2.5 server.*, client.*, network.*, url.*, user_agent.*

| Attribute | Type | Requirement (typical) | Stability | Unit / example | Display semantic | Cardinality |
|---|---|---|---|---|---|---|
| `server.address` | string | Required on HTTP client; Recommended elsewhere | Stable | `example.com`, `10.1.2.80`, `/tmp/my.sock` | text | low |
| `server.port` | int | Conditionally Required | Stable | `443` | id (never comma-format) | low |
| `client.address` | string | Recommended (server spans) | Stable | `83.164.160.102` | text (IP: group-by rarely useful) | high |
| `client.port` | int | Opt-In | Stable | `65123` | id | high |
| `network.peer.address` | string | Recommended | Stable | `10.1.2.80`, `/tmp/my.sock` | text | high |
| `network.peer.port` | int | Recommended | Stable | `65123` | id | high |
| `network.local.address` / `network.local.port` | string / int | Opt-In | Stable | | text / id | high |
| `network.transport` | string | Opt-In | Stable | `tcp`, `udp`, `pipe`, `quic`, `unix` | enum | low |
| `network.type` | string | | Stable | `ipv4`, `ipv6` | enum | low |
| `network.protocol.name` | string | Conditionally Required | Stable | `http`, `amqp`, `mqtt` (lowercase) | enum | low |
| `network.protocol.version` | string | Recommended | Stable | `1.1`, `2`, `3` | enum | low |
| `network.io.direction` | string | | Release Candidate | `receive`, `transmit` | enum | low |
| `network.connection.state` | string | | Release Candidate | `established`, `time_wait`, ... | enum | low |
| `url.full` | string | Required (HTTP client) | Stable | `https://www.foo.bar/search?q=OpenTelemetry#SemConv`; credentials redacted | text | high |
| `url.path` | string | Required (HTTP server) | Stable | `/search` | text | high |
| `url.query` | string | Conditionally Required | Stable | `q=OpenTelemetry` | text | high |
| `url.scheme` | string | Required (server spans) | Stable | `http`, `https` | enum | low |
| `url.template` | string | Opt-In | Development | `/users/{id}` | text (group-by OK) | low |
| `url.fragment` | string | | Stable | `SemConv` | text | high |
| `user_agent.original` | string | Recommended | Stable | `CERN-LineMode/2.15 libwww/2.17b3` | text | high |
| `user_agent.name` / `.version` | string | | Development | `Safari` / `14.1.2` | enum / text | low / medium |
| `user_agent.os.name` | string | | Development | `iOS`, `Android` | enum | low |
| `user_agent.synthetic.type` | string | Opt-In | Development | `bot`, `test` | enum | low |

Other network attributes (mobile carrier `network.carrier.*`,
`network.connection.type` `wifi`/`cell`/`wired`, ASN/prefix/MAC variants) exist
in the registry; MAC addresses and prefixes are marked sensitive.

### 2.6 Log record attributes and events

| Attribute | Type | Stability | Example | Display semantic | Cardinality |
|---|---|---|---|---|---|
| `log.iostream` | string | Development | `stdout`, `stderr` | enum | low |
| `log.file.name` | string | Development | `audit.log` | text | low |
| `log.file.path` | string | Development | `/var/log/mysql/audit.log` | text | low |
| `log.file.name_resolved` / `log.file.path_resolved` | string | Development | symlinks resolved | text | low |
| `log.record.original` | string | Development | the full original line (may be large) | text | high |
| `log.record.uid` | string | Development | ULID `01ARZ3NDEKTSV4RRFFQ69G5FAV` | id | high |

Events are log records that carry a **name** (the OTLP `event_name` field).
Rules: the name uniquely identifies the structure of the event and must not
contain dynamic values; timestamp is the time the event occurred; severity has
a default number; body is not defined except as a display string; attributes
are documented. Use an event for a point-in-time occurrence, a span for
something with a duration, and a span attribute for data about the whole
operation. Group-by `event.name` is safe (low cardinality by rule).

Log record top-level fields (`trace_id`, `span_id`, severity number/text,
`body`, timestamps) are part of the OTLP data model, not semantic conventions:
`trace_id`/`span_id` are `id`; timestamp is `instant`; severity is `enum`.

### 2.7 Renamed attributes (accept both)

| Old name | Current name |
|---|---|
| `http.method` | `http.request.method` |
| `http.status_code` | `http.response.status_code` |
| `http.url` | `url.full` |
| `http.target` | `url.path` + `url.query` |
| `http.scheme` | `url.scheme` |
| `http.user_agent` | `user_agent.original` |
| `http.host`, `http.server_name` | `server.address` (or `client.address`) |
| `http.client_ip` | `client.address` |
| `http.flavor` | `network.protocol.name` + `network.protocol.version` |
| `http.request_content_length_uncompressed` | `http.request.body.size` |
| `net.peer.name` | `server.address` (client spans) / `client.address` (server spans) |
| `net.peer.port` | `server.port` / `client.port` |
| `net.peer.ip`, `net.sock.peer.addr` | `network.peer.address` |
| `net.host.name` | `server.address` |
| `net.transport` | `network.transport` |
| `db.system` | `db.system.name` |
| `db.statement` | `db.query.text` |
| `db.name` | `db.namespace` |
| `db.operation` | `db.operation.name` |
| `db.sql.table`, `db.mongodb.collection`, `db.cassandra.table` | `db.collection.name` |
| `db.connection_string` | `server.address` + `server.port` |
| `rpc.system` | `rpc.system.name` |
| `rpc.grpc.status_code` (int) | `rpc.status_code` (string name) |
| `rpc.service` | folded into fully qualified `rpc.method` |
| `messaging.system` | `messaging.system.name` `(unverified: the spans page uses the new name; the deprecated mapping page was not fetched)` |
| `gen_ai.system` | `gen_ai.provider.name` |
| `gen_ai.usage.prompt_tokens` / `completion_tokens` | `gen_ai.usage.input_tokens` / `output_tokens` |
| `deployment.environment` | `deployment.environment.name` |
| `enduser.role` | `user.roles` |
| `service.peer.name` | `server.service.name` (client side) / `client.service.name` (server side) |
| `process.cpu.state`, `container.cpu.state` | `cpu.mode` |
| `container.runtime` | `container.runtime.name` |

---

## 3. Domains

Tables list only attributes a viewer would show. Requirement level is the
level on the main span (or metric) of that domain.

### 3.1 HTTP (server and client)

- **Span name:** `{http.request.method} {target}`, where target is `http.route`
  (server) or `url.template` (client, Development); `{method}` alone if no
  low-cardinality target; `HTTP` when the method is `_OTHER`. Never the raw
  path.
- **Span kind:** `SERVER` for incoming, `CLIENT` for outgoing.
- **Status mapping:**

| Condition | Status |
|---|---|
| 1xx, 2xx, 3xx | Unset (3xx with max redirects exceeded: Error) |
| 4xx on a **server** span | Unset |
| 4xx on a **client** span | Error |
| 5xx or unrecognized code | Error |
| Network failure before a complete response | Error, with `error.type` |
| Request intentionally cancelled | Unset, no `error.type` |

Do not put a status description when the status code already explains it. The
"Status" section of the span page is itself Development.

| Attribute | Type | Requirement | Stability | Unit / example | Display semantic | Cardinality |
|---|---|---|---|---|---|---|
| `http.request.method` | string | Required | Stable | `GET`, `POST`; `_OTHER` for unknown | enum | low |
| `http.response.status_code` | int | Conditionally Required | Stable | `200`, `503` | enum (show class 2xx/4xx/5xx; never scale) | low |
| `http.route` | string | Conditionally Required (server) | Stable | `/users/:userID?` | text, **group-by** | low |
| `url.path` | string | Required (server) | Stable | `/search` | text | high |
| `url.full` | string | Required (client) | Stable | full URL | text | high |
| `url.query` | string | Conditionally Required (server) | Stable | `q=OpenTelemetry` | text | high |
| `url.scheme` | string | Required (server) | Stable | `https` | enum | low |
| `url.template` | string | Opt-In (client) | Development | `/users/{id}` | text, group-by | low |
| `http.request.method_original` | string | Conditionally Required | Stable | `GeT` | text | low |
| `http.request.resend_count` | int | Recommended (if retried) | Stable | `3` | count | low |
| `http.request.body.size` | int | Opt-In | Development | bytes | bytes | high |
| `http.response.body.size` | int | Opt-In | Development | bytes | bytes | high |
| `http.request.size` / `http.response.size` | int | Opt-In | Development | bytes on the wire | bytes | high |
| `http.request.header.<key>` | string[] | Opt-In | Stable | `["application/json"]` | text (list) | varies |
| `http.response.header.<key>` | string[] | Opt-In | Stable | | text (list) | varies |
| `http.request.body.content` / `http.response.body.content` | any | Opt-In | Development | body text | text | high |
| `server.address`, `server.port`, `client.address`, `network.protocol.version`, `user_agent.original`, `error.type` | | | | see section 2.5 | | |

`http.request.method` well-known values: `CONNECT DELETE GET HEAD OPTIONS
PATCH POST PUT TRACE` (stable), `QUERY` (Development), `_OTHER`.
`http.connection.state` (metrics): `active`, `idle`.

**Metrics**

| Metric | Instrument | Unit | Stability | Buckets (s) |
|---|---|---|---|---|
| `http.server.request.duration` | Histogram | `s` | Stable | 0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10 |
| `http.client.request.duration` | Histogram | `s` | Stable | same as above |
| `http.server.active_requests` | UpDownCounter | `{request}` | Development | n/a |
| `http.server.request.body.size` | Histogram | `By` | Development | none specified |
| `http.server.response.body.size` | Histogram | `By` | Development | none specified |
| `http.client.request.body.size` | Histogram | `By` | Development | none specified |
| `http.client.response.body.size` | Histogram | `By` | Development | none specified |
| `http.client.open_connections` | UpDownCounter | `{connection}` | Development | n/a |
| `http.client.connection.duration` | Histogram | `s` | Development | 0.01, 0.02, 0.05, 0.1, 0.2, 0.5, 1, 2, 5, 10, 30, 60, 120, 300 |
| `http.client.active_requests` | UpDownCounter | `{request}` | Development | n/a |

Duration metric attributes: Required `http.request.method`, `url.scheme`
(server) or `server.address` + `server.port` (client); Conditionally Required
`error.type`, `http.response.status_code`, `http.route` (server),
`network.protocol.name`.

### 3.2 Database (general)

- **Span name:** `{db.query.summary}`; else `{db.operation.name} {target}`;
  else `{target}`; else `{db.system.name}`. `{target}` is the first available
  of `db.collection.name`, `db.stored_procedure.name`, `db.namespace`,
  `server.address[:server.port]`.
- **Span kind:** `CLIENT` (recommended); `INTERNAL` for in-memory databases.
- **Status:** per Recording Errors; each system defines which
  `db.response.status_code` values are errors.

| Attribute | Type | Requirement | Stability | Unit / example | Display semantic | Cardinality |
|---|---|---|---|---|---|---|
| `db.system.name` | string | Required | Stable | `postgresql`, `mysql`, `mongodb`, `redis`, `other_sql` | enum | low |
| `db.namespace` | string | Conditionally Required | Stable | `customers`, `test.users` | enum / text | low |
| `db.collection.name` | string | Conditionally Required | Stable | `public.users` (table or collection) | text, group-by | low |
| `db.operation.name` | string | Conditionally Required | Stable | `SELECT`, `HMSET`, `findAndModify` | enum, **group-by** | low |
| `db.query.summary` | string | Recommended | Stable | `SELECT wuser_table` (low-cardinality) | text, **group-by** | low |
| `db.query.text` | string | Recommended | Stable | `SELECT * FROM wuser_table where username = ?` (sanitized by default; may be large) | text (monospace, truncate) | high |
| `db.stored_procedure.name` | string | Recommended | Stable | `GetCustomer` | text | low |
| `db.response.status_code` | string | Conditionally Required (on failure) | Stable | `08P01`, `ORA-17002`, `1005` | enum (a string; not a number) | low |
| `db.operation.batch.size` | int | Recommended | Stable | `2` (set only for batches of 2 or more; `0` for empty) | count | low |
| `db.response.returned_rows` | int | Opt-In | Development | `1000` | count | high |
| `db.query.parameter.<key>` | string | Opt-In | Development | values may be sensitive | text | high |
| `error.type` | string | Conditionally Required | Stable | | enum | low |
| `server.address`, `server.port`, `network.peer.address`, `network.peer.port` | | | | see section 2.5 | | |

`db.system.name` has 41 well-known values (for example `postgresql`, `mysql`,
`mariadb`, `mongodb`, `redis`, `microsoft.sql_server`, `oracle.db`, `sqlite`,
`cassandra`, `elasticsearch`, `opensearch`, `clickhouse`, `cockroachdb`,
`aws.dynamodb`, `azure.cosmosdb`, `gcp.spanner`, `other_sql`). Treat the list
as open.

**Metrics**

| Metric | Instrument | Unit | Stability | Buckets |
|---|---|---|---|---|
| `db.client.operation.duration` | Histogram | `s` | Stable | 0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5, 10 |
| `db.client.response.returned_rows` | Histogram | `{row}` | Development | 1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, 2000, 5000, 10000 |
| `db.client.connection.count` | UpDownCounter | `{connection}` | Development | n/a; attribute `db.client.connection.state` = `idle`/`used` |
| `db.client.connection.idle.max` / `.idle.min` / `.limit` | UpDownCounter | `{connection}` | Development | n/a |
| `db.client.connection.pending_requests` | UpDownCounter | `{request}` | Development | n/a |
| `db.client.connection.timeouts` | Counter | `{timeout}` | Development | n/a |
| `db.client.connection.create_time` | Histogram | `s` | Development | not read |
| `db.client.connection.wait_time`, `.use_time` | Histogram | `s` | Development | `(unverified)` (page truncated) |

All pool metrics require `db.client.connection.pool.name` (a `text`, low
cardinality).

**System-specific notes**

| System | `db.system.name` | Notes |
|---|---|---|
| PostgreSQL | `postgresql` | `db.namespace` = `{database}\|{schema}`; `db.response.status_code` = SQLSTATE (classes `02` and above are errors); `db.collection.name` and `db.operation.name` must not be parsed from the query text |
| MySQL | `mysql` | `db.response.status_code` = MySQL error number (`1005`, `MY-010016`), not SQLSTATE; all error codes are errors; `db.namespace` may change with `USE` |
| MongoDB | `mongodb` | `db.collection.name` and `db.operation.name` are **Required**; operation is the command (`findAndModify`, `getMore`, `insertMany`); status code is the Mongo error code as a string; no `db.mongodb.*` attributes remain |
| Redis | `redis` | Span name is the command (`HMSET`), without namespace; `db.namespace` = database index (`0`..`15`); `db.operation.name` uses `MULTI <CMD>` / `PIPELINE <CMD>` for transactions; `db.response.status_code` = error prefix (`ERR`, `WRONGTYPE`); `db.query.text` must be sanitized; the whole Redis page is Development |
| Generic SQL | `other_sql` (or the specific system) | JDBC/ODBC style instrumentation; `db.query.summary` generated if not available; batches prefixed `BATCH `; `db.query.text` for batches joined with `; ` |

### 3.3 RPC (general and gRPC)

The RPC conventions are now **Stable** and use `rpc.system.name`
(renamed from `rpc.system`).

- **Span name:** `{rpc.method}` if available and not `_OTHER`; else
  `{rpc.system.name}`.
- **Span kind:** `CLIENT` / `SERVER`.
- **Status / `error.type`:** set `error.type` only when the call failed. If a
  status code is returned and indicates an error, `error.type` is that status
  code; if the call fails before a status is returned, use the exception type
  or a low-cardinality identifier.

| Attribute | Type | Requirement | Stability | Unit / example | Display semantic | Cardinality |
|---|---|---|---|---|---|---|
| `rpc.system.name` | string | Required | Stable | `grpc`, `dubbo`, `connectrpc`, `jsonrpc` | enum | low |
| `rpc.method` | string | Conditionally Required | Stable | `com.example.ExampleService/exampleMethod`; `_OTHER` for unknown | text, **group-by** | low |
| `rpc.method_original` | string | Conditionally Required (if different) | Stable | | text | high |
| `rpc.status_code` | string | Conditionally Required (gRPC: Required) | Stable | `OK`, `DEADLINE_EXCEEDED` (the status **name**, not the number) | enum | low |
| `error.type` | string | Conditionally Required (on failure) | Stable | `DEADLINE_EXCEEDED`, `-32602` | enum | low |
| `server.address` / `server.port` | string / int | Conditionally Required | Stable | | text / id | low |
| `network.peer.address` / `network.peer.port` | string / int | Recommended | Stable | | text / id | high |
| `rpc.request.header.<key>` / `rpc.response.header.<key>` / `rpc.response.trailer.<key>` | string[] | Opt-In | Release Candidate | | text | varies |

**gRPC specifics:** `rpc.system.name` must be `grpc`.
`rpc.status_code` is the string name; the numeric codes are
0 OK, 1 CANCELLED, 2 UNKNOWN, 3 INVALID_ARGUMENT, 4 DEADLINE_EXCEEDED,
5 NOT_FOUND, 6 ALREADY_EXISTS, 7 PERMISSION_DENIED, 8 RESOURCE_EXHAUSTED,
9 FAILED_PRECONDITION, 10 ABORTED, 11 OUT_OF_RANGE, 12 UNIMPLEMENTED,
13 INTERNAL, 14 UNAVAILABLE, 15 DATA_LOSS, 16 UNAUTHENTICATED.

| Side | Which gRPC codes are span errors |
|---|---|
| Client | every code except `OK` (instrumentation may customize) |
| Server | `UNKNOWN`, `DEADLINE_EXCEEDED`, `UNIMPLEMENTED`, `INTERNAL`, `UNAVAILABLE`, `DATA_LOSS` (instrumentation may customize); client mistakes such as `NOT_FOUND` or `INVALID_ARGUMENT` are **not** server errors |

Message events are not defined in the gRPC page. Old data may still carry
`rpc.grpc.status_code` (int) and `rpc.service`; map them (see section 2.7).
Non-gRPC `rpc.status_code` value sets (JSON-RPC, Dubbo) were not fetched
`(unverified)`.

**Metrics**

| Metric | Instrument | Unit | Stability | Buckets (s) |
|---|---|---|---|---|
| `rpc.server.call.duration` | Histogram | `s` | Stable | 0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60 |
| `rpc.client.call.duration` | Histogram | `s` | Stable | same |

Attributes: Required `rpc.system.name`; Conditionally Required `error.type`,
`rpc.method`, `rpc.status_code`; `server.address`/`server.port` Opt-In on the
server metric.

### 3.4 Messaging

Entire domain is **Development**, apart from the shared `error.type`,
`server.*`, `network.*`.

- **Span name:** `{messaging.operation.name} {destination}`; destination is
  `messaging.destination.template`, else `messaging.destination.name`, else
  `server.address:server.port`. Example: `publish shop.orders`.
- **Span kinds by operation type:**

| `messaging.operation.type` | Span kind |
|---|---|
| `create` | `PRODUCER` |
| `send` | `PRODUCER` if its context is the creation context; otherwise `CLIENT` |
| `receive` | `CLIENT` |
| `process` | `CONSUMER` |
| `settle` | `CLIENT` |

| Attribute | Type | Requirement | Stability | Unit / example | Display semantic | Cardinality |
|---|---|---|---|---|---|---|
| `messaging.system.name` | string | Required | Development | `kafka`, `rabbitmq`, `gcp.pubsub`, `aws.sqs`, `aws.sns`, `azure.servicebus`, `azure.eventhubs`, `azure.eventgrid`, `activemq`, `jms`, `pulsar`, `rocketmq` | enum | low |
| `messaging.operation.name` | string | Required | Development | `send`, `publish`, `receive`, `poll`, `process`, `ack`, `settle` | enum, group-by | low |
| `messaging.operation.type` | string | Conditionally Required | Development | `create`, `send`, `receive`, `process`, `settle` | enum | low |
| `messaging.destination.name` | string | Conditionally Required | Development | topic or queue name | text, group-by (only if bounded) | low to medium |
| `messaging.destination.template` | string | Conditionally Required | Development | `/customers/{customerId}` | text, group-by | low |
| `messaging.destination.partition.id` | string | Recommended | Development | `1` | id | low |
| `messaging.consumer.group.name` | string | Conditionally Required (metrics; Kafka) | Development | consumer group | text | low |
| `messaging.destination.subscription.name` | string | Conditionally Required (metrics) | Development | subscription | text | low |
| `messaging.message.id` | string | Recommended | Development | `452a7c7c7c7048c2f887f61572b18fc2` | id | high |
| `messaging.message.conversation_id` | string | Recommended | Development | correlation id | id | high |
| `messaging.batch.message_count` | int | Conditionally Required (batch) | Development | `2` | count | low |
| `messaging.message.body.size` | int | Opt-In | Development | bytes | bytes | high |
| `messaging.message.envelope.size` | int | Opt-In | Development | bytes (body + metadata) | bytes | high |
| `messaging.client.id` | string | Recommended | Development | `client-5` | id | low |
| `error.type`, `server.address`, `server.port`, `network.peer.*` | | | Stable | see section 2.5 | | |

**Metrics (all Development):**

| Metric | Instrument | Unit | Buckets (s) |
|---|---|---|---|
| `messaging.client.operation.duration` | Histogram | `s` | 0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10 |
| `messaging.process.duration` | Histogram | `s` | same |
| `messaging.client.sent.messages` | Counter | `{message}` | n/a |
| `messaging.client.consumed.messages` | Counter | `{message}` | n/a |

`messaging.client.operation.duration` must not be used for processing
duration; use `messaging.process.duration`. `messaging.destination.name` is
only on metrics when low cardinality.

**System-specific one-liners**

| System | Notes |
|---|---|
| Kafka | Adds `kafka.message.key` (string, Recommended, can be high cardinality), `kafka.offset` (int, an `id`-like position: do not scale or sum), `kafka.message.tombstone` (bool), `kafka.cluster.id`; `messaging.destination.name` = topic; partition in `messaging.destination.partition.id`; `messaging.consumer.group.name` on receive/process/settle; example span names `send T`, `poll T`, `process T`, `commit T` |
| RabbitMQ | `rabbitmq.destination.routing_key` (string), `rabbitmq.message.delivery_tag` (int); destination name built from exchange, routing key and queue (`{exchange}:{routing key}:{queue}`; default exchange is `amq.default`) |
| GCP Pub/Sub | `gcp.pubsub.message.ordering_key`, `.ack_id`, `.delivery_attempt` (int), `.ack_deadline` (int, seconds); process span `messaging.operation.name` = `subscribe`; examples `create T`, `send T`, `receive S`, `ack S`, `modack S` |
| AWS SQS | `aws.sqs.queue.url` exists in the registry (string); the SQS messaging page returned 404, so its span rules are `(unverified)` |
| Azure Service Bus / Event Hubs | `azure.servicebus.message.delivery_count` (int), `azure.servicebus.disposition_status` (`complete`, `abandon`, `dead_letter`, `defer`), `azure.eventhubs.message.enqueued_time` (int, **epoch seconds**) |

### 3.5 CI/CD and VCS

Release Candidate (spans and metrics). Pipeline runs are modelled as `SERVER`
spans, task runs as `INTERNAL` spans.

- **Pipeline run span name:** `{cicd.pipeline.action.name} {cicd.pipeline.name}`
  (or just the action when no low-cardinality pipeline name).
- **Task run span name:** not specified in the fetched content `(unverified)`.

| Attribute | Type | Requirement | Stability | Unit / example | Display semantic | Cardinality |
|---|---|---|---|---|---|---|
| `cicd.pipeline.name` | string | Required (metrics) | Release Candidate | pipeline name | text, group-by | low |
| `cicd.pipeline.result` | string | Required (span) | Release Candidate | `success`, `failure`, `timeout`, `skip`, `cancellation`, `error` | enum | low |
| `cicd.pipeline.run.state` | string | Required (metrics) | Release Candidate | run state | enum | low |
| `cicd.pipeline.action.name` | string | Opt-In | Release Candidate | `BUILD`, `RUN`, `SYNC` | enum | low |
| `cicd.pipeline.run.id` | string | (not in fetched table) | Release Candidate `(unverified)` | | id | high |
| `cicd.pipeline.task.name` | string | Required (task span) | Release Candidate | `go-test` | text | low |
| `cicd.pipeline.task.run.id` | string | Required (task span) | Release Candidate | `12097` | id | high |
| `cicd.pipeline.task.run.result` | string | Required (task span) | Release Candidate | same values as result | enum | low |
| `cicd.pipeline.task.run.url.full` | string | Required (task span) | Release Candidate | link | text (render as link) | high |
| `cicd.worker.state` | string | Required (metric) | Release Candidate | `available`, `busy`, `offline` | enum | low |
| `error.type` | string | Conditionally Required (result `failure` or `error`) | Stable | | enum | low |

**Metrics (Release Candidate unless noted):** `cicd.pipeline.run.duration`
(Histogram, `s`), `cicd.pipeline.run.active` (UpDownCounter, `{run}`),
`cicd.worker.count` (UpDownCounter, `{worker}`), `cicd.pipeline.run.errors`
(Counter, `{error}`), `cicd.system.errors` (Counter, `{error}`).
VCS metrics: `vcs.change.count` (`{change}`), `vcs.change.duration` (Gauge,
`s`), `vcs.change.time_to_approval` / `time_to_merge` (Gauge, `s`,
Development), `vcs.repository.count`, `vcs.ref.count`, `vcs.ref.lines_delta`
(`{line}`), `vcs.ref.revisions_delta` (`{revision}`), `vcs.ref.time` (`s`),
`vcs.contributor.count`. Key VCS attributes: `vcs.repository.url.full`
(text), `vcs.change.state` (enum), `vcs.ref.head.name` (text),
`vcs.provider.name` (enum), `vcs.owner.name`, `vcs.repository.name`.

### 3.6 Generative AI

**Location and stability.** The GenAI conventions **moved out of the main
semantic-conventions repository** to
`github.com/open-telemetry/semantic-conventions-genai` (docs under
`docs/gen-ai/`, YAML under `model/`; also MCP and provider pages for OpenAI,
Anthropic, AWS Bedrock, Azure AI Inference). The `opentelemetry.io` GenAI
pages are redirect notices, and the `gen_ai.*` registry page lists every
attribute as *Deprecated: moved*. Everything is **Development**, except the
shared `error.type`, `server.address`, `server.port` (Stable). No release
version for that repository was visible `(unverified)`.

- **Inference span name:** `{gen_ai.operation.name} {gen_ai.request.model}`;
  kind `CLIENT` (or `INTERNAL` for in-process models).
- **Tool execution span name:** `execute_tool {gen_ai.tool.name}`; kind
  `INTERNAL`.
- **Agent invocation span name:** `invoke_agent {gen_ai.agent.name}`
  (or `invoke_agent`); kind `CLIENT`. In-process agent frameworks use a
  `gen_ai.invoke_agent.internal` span `(unverified naming)`.
- **Memory spans:** `{gen_ai.operation.name}`; `CLIENT` or `INTERNAL`.
- **Embeddings and retrieval spans:** defined in `client-embeddings.md` and
  `retrieval.md`, not read `(unverified)`.
- **Status:** per Recording Errors; set `error.type`.

`gen_ai.operation.name` values (all Development): `chat`, `create_agent`,
`embeddings`, `execute_tool`, `generate_content`, `invoke_agent`,
`invoke_workflow`, `retrieval`, `text_completion` (memory operations add
`create_memory_store`, `search_memory`, `create_memory`, `update_memory`,
`upsert_memory`, `delete_memory`, `delete_memory_store`; `fetch_response` for
fetched responses).

`gen_ai.provider.name` values (Development): `anthropic`, `aws.bedrock`,
`azure.ai.inference`, `azure.ai.openai`, `cohere`, `deepseek`, `gcp.gemini`,
`gcp.gen_ai`, `gcp.vertex_ai`, `groq`, `ibm.watsonx.ai`, `mistral_ai`,
`openai`, `perplexity`, `x_ai`. (The deprecated `gen_ai.system` list spelled
xAI as `xai`: accept both.)

| Attribute | Type | Requirement | Stability | Unit / example | Display semantic | Cardinality |
|---|---|---|---|---|---|---|
| `gen_ai.operation.name` | string | Required | Development | `chat`, `embeddings` | enum | low |
| `gen_ai.provider.name` | string | Required | Development | `openai`, `anthropic` | enum | low |
| `gen_ai.request.model` | string | Conditionally Required | Development | `gpt-4` | enum, **group-by** | low |
| `gen_ai.response.model` | string | Recommended | Development | `gpt-4-0613` (the model that actually answered) | enum, group-by | low |
| `gen_ai.response.id` | string | Recommended | Development | `chatcmpl-123` | id | high |
| `gen_ai.response.finish_reasons` | string[] | Recommended | Development | `["stop"]`, `["stop","length"]` | enum (list) | low |
| `gen_ai.response.time_to_first_chunk` | double | Recommended (streaming) | Development | seconds | duration (s) | high |
| `gen_ai.usage.input_tokens` | int | Recommended | Development | `{token}`; total input including cached | count | high |
| `gen_ai.usage.output_tokens` | int | Recommended | Development | `{token}`; includes reasoning tokens | count | high |
| `gen_ai.usage.cache_read.input_tokens` | int | Recommended | Development | `{token}`; subset of input tokens | count | high |
| `gen_ai.usage.cache_write.input_tokens` | int | Recommended | Development | `{token}` | count | high |
| `gen_ai.usage.reasoning.output_tokens` | int | Recommended | Development | `{token}`; subset of output | count | high |
| `gen_ai.usage.{text,image,audio}.{input,output}_tokens` | int | Recommended (non-zero) | Development | per-modality tokens (also `.cache_read.input_tokens` variants) | count | high |
| `gen_ai.request.max_tokens` | int | Recommended | Development | limit | count | low |
| `gen_ai.request.temperature` | double | Recommended | Development | `0.0` | count (plain number) | low |
| `gen_ai.request.top_p` | double | Recommended | Development | `1.0` | count (plain number; fraction in 0..1) | low |
| `gen_ai.request.top_k` | int | Conditionally Required | Development | `40` | count | low |
| `gen_ai.request.frequency_penalty`, `presence_penalty` | double | Recommended | Development | `0.1` | count (plain number) | low |
| `gen_ai.request.seed` | int | Conditionally Required | Development | `100` | id (do not format) | high |
| `gen_ai.request.stop_sequences` | string[] | Recommended | Development | | text (list) | high |
| `gen_ai.request.stream` | boolean | Conditionally Required | Development | | bool | low |
| `gen_ai.request.choice.count` | int | Conditionally Required | Development | `3` | count | low |
| `gen_ai.request.reasoning.level` | string | Recommended | Development | `low`, `high` | enum | low |
| `gen_ai.output.type` | string | Conditionally Required | Development | `text`, `json`, `image` | enum | low |
| `gen_ai.conversation.id` | string | Conditionally Required | Development | `conv_5j66...` | id | high |
| `gen_ai.agent.name` / `.id` / `.version` / `.description` | string | Conditionally Required | Development | | text / id / text / text | low / high / low / low |
| `gen_ai.tool.name` | string | Required (execute_tool) | Development | `Flights` | text, group-by | low |
| `gen_ai.tool.type` | string | Recommended | Development | `function`, `extension`, `datastore` | enum | low |
| `gen_ai.tool.call.id` | string | Conditionally Required | Development | `call_mszu...` | id | high |
| `gen_ai.token.type` | string | | Development | `input`, `output` | enum | low |
| `gen_ai.token.modality` | string | Required (token metrics) | Development | values not fetched `(unverified)` | enum | low |

**Content capture is Opt-In.** These attributes hold prompts and outputs and
may contain PII: `gen_ai.input.messages`, `gen_ai.output.messages`,
`gen_ai.system_instructions`, `gen_ai.tool.definitions`,
`gen_ai.tool.call.arguments`, `gen_ai.tool.call.result`,
`gen_ai.prompt.variables`, `gen_ai.retrieval.query.text`,
`gen_ai.memory.query.text`. Type is `any` (structured JSON: arrays of
`{role, parts[]}` messages). `*_ref` variants (`gen_ai.input.messages_ref`
and so on) hold a URI to external storage instead. The setting
`OTEL_INSTRUMENTATION_GENAI_CAPTURE_CONTENT` defaults to `NO_CONTENT`. Display
semantic: `text` (render as a JSON/message tree, truncate, high cardinality,
never group-by).

**Metrics (all Development)**

| Metric | Instrument | Unit | Buckets |
|---|---|---|---|
| `gen_ai.client.operation.duration` | Histogram | `s` | 0.01, 0.02, 0.04, 0.08, 0.16, 0.32, 0.64, 1.28, 2.56, 5.12, 10.24, 20.48, 40.96, 81.92 (not reported for inference, embeddings, execute tool, invoke agent or retrieval; use the specific metrics) |
| `gen_ai.server.request.duration` | Histogram | `s` | same as above |
| `gen_ai.server.time_to_first_token` | Histogram | `s` | 0.001, 0.005, 0.01, 0.02, 0.04, 0.06, 0.08, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10 |
| `gen_ai.server.time_per_output_token` | Histogram | `s` | 0.01, 0.025, 0.05, 0.075, 0.1, 0.15, 0.2, 0.3, 0.4, 0.5, 0.75, 1, 2.5 |
| `gen_ai.client.inference.usage.input_tokens` | Counter | `{token}` | none (includes cached tokens) |
| `gen_ai.client.inference.usage.output_tokens` | Counter | `{token}` | none (includes reasoning tokens) |
| `gen_ai.client.inference.usage.cache_read.input_tokens` / `.cache_write.input_tokens` / `.reasoning.output_tokens` | Counter | `{token}` | none; subsets of input/output |
| `gen_ai.client.inference.operation.input_tokens` / `.output_tokens` | Histogram | `{token}` | 1, 4, 16, 64, 256, 1024, 4096, 16384, 65536, 262144, 1048576, 4194304, 16777216, 67108864 |
| `gen_ai.invoke_agent.duration` | Histogram | `s` | 0.1, 0.2, 0.4, 0.8, 1.6, 3.2, 6.4, 12.8, 25.6, 51.2, 102.4, 204.8, 409.6, 900, 1800, 3600, 7200, 14400, 43200, 86400 |
| `gen_ai.invoke_agent.inference_calls` | Histogram | `{inference_call}` | 1, 2, 4, 8, 16, 32, 64, 128 |
| `gen_ai.invoke_agent.tool_calls` | Histogram | `{tool_call}` | 1, 2, 4, 8, 16, 32, 64, 128 |

Older data may use `gen_ai.client.token.usage` (a single histogram with
`gen_ai.token.type`); that name was not verified in the current pages
`(unverified)`. Token usage metrics carry `gen_ai.operation.name`,
`gen_ai.provider.name`, `gen_ai.request.model`, `gen_ai.response.model`.

**MCP (Model Context Protocol)**, Development: span name
`{mcp.method.name} {target}` (example `tools/call get-weather`); kinds `CLIENT`
and `SERVER`; attributes `mcp.method.name` (enum, Required),
`mcp.protocol.version`, `mcp.session.id` (id, high), `mcp.resource.uri` (text,
can be high cardinality); metrics `mcp.{client,server}.operation.duration` and
`mcp.{client,server}.session.duration` (Histogram, `s`).

### 3.7 FaaS (Function as a Service)

All FaaS span and metric conventions are **Development**.

- **Span name:** the function name. **Kind:** `SERVER` for the invocation
  (including datasource and timer triggers); `CLIENT` for invoking another
  function. HTTP-triggered functions follow the HTTP server span conventions;
  Pub/Sub-triggered functions create a root span per message following
  messaging conventions.

| Attribute | Type | Requirement | Stability | Unit / example | Display semantic | Cardinality |
|---|---|---|---|---|---|---|
| `faas.trigger` | string | Required | Development | `datasource`, `http`, `other`, `pubsub`, `timer` | enum | low |
| `faas.invocation.id` | string | Recommended | Development | UUID | id | high |
| `faas.coldstart` | boolean | Recommended | Development | | bool | low |
| `faas.name` | string | (resource attribute) | Development | function name | text | low |
| `cloud.resource_id` | string | Recommended | Development | ARN / full resource name | id | low |
| `faas.document.collection` | string | Required (datasource) | Development | `myBucketName` | text | low |
| `faas.document.operation` | string | Required (datasource) | Development | `insert`, `edit`, `delete` | enum | low |
| `faas.document.name` | string | Recommended | Development | `myFile.txt` | text | high |
| `faas.document.time` | string | Recommended | Development | ISO 8601 UTC `2020-01-23T13:47:06Z` | instant | high |
| `faas.cron` | string | Recommended (timer) | Development | `0/5 * * * ? *` | text | low |
| `faas.invocation.start_time` | string | Recommended (timer) | Development | ISO 8601 UTC | instant | high |
| `faas.invoked_name` | string | Required (client span) | Development | `my-function` | text | low |
| `faas.invoked_provider` | string | Required (client span) | Development | `aws`, `gcp`, `azure`, `alibaba_cloud`, `tencent_cloud` | enum | low |
| `faas.invoked_region` | string | Conditionally Required | Development | `eu-central-1` | enum | low |

**Metrics (Development, attribute `faas.trigger`):** `faas.invoke_duration`
(Histogram, `s`), `faas.init_duration` (Histogram, `s`), `faas.cpu_usage`
(Histogram, `s`) all with buckets 0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25,
0.5, 0.75, 1, 2.5, 5, 7.5, 10; `faas.mem_usage` (Histogram, `By`);
`faas.net_io` (Histogram, `By`); `faas.coldstarts` (Counter, `{coldstart}`);
`faas.errors` (Counter, `{error}`); `faas.invocations` (Counter,
`{invocation}`, successful only); `faas.timeouts` (Counter, `{timeout}`).

### 3.8 Exceptions

Covered in section 2.4. Summary: attributes `exception.type`,
`exception.message`, `exception.stacktrace` (all Stable); carried in a
**log record** (preferred) or a **span event named `exception`**
(deprecated); a viewer should show the stack trace in monospace, group by
`exception.type`, and never group by message.

### 3.9 Feature flags

Release Candidate. Recorded as the event **`feature_flag.evaluation`**
(a log record).

| Attribute | Type | Requirement | Stability | Unit / example | Display semantic | Cardinality |
|---|---|---|---|---|---|---|
| `feature_flag.key` | string | Required | Release Candidate | `logo-color` | text, **group-by** | low |
| `feature_flag.result.variant` | string | Conditionally Required (if provider gives a variant) | Release Candidate | `red`, `on` | enum | low |
| `feature_flag.result.value` | any | Conditionally Required (if no variant) | Release Candidate | `#ff0000`, `true`, `3` | text (typed value) | low |
| `feature_flag.result.reason` | string | Recommended | Release Candidate | `static`, `targeting_match`, `error`, `default` | enum | low |
| `feature_flag.provider.name` | string | Recommended | Release Candidate | `Flag Manager` | text | low |
| `feature_flag.context.id` | string | Recommended | Release Candidate | evaluation-context id | id | high |
| `feature_flag.set.id` | string | Recommended | Release Candidate | `proj-1` | id | low |
| `feature_flag.version` | string | Recommended | Release Candidate | `1`, `01ABCDEF` | text | low |
| `error.type` | string | Conditionally Required | Stable | `provider_not_ready`, `targeting_key_missing`, `provider_fatal`, `general` | enum | low |
| `feature_flag.error.message` | string | Recommended (on error) | Release Candidate | free text | text | high |

### 3.10 GraphQL

Development. Span name `{graphql.operation.type}` (else `GraphQL
Operation`); including the client-supplied operation name in the span name is
discouraged (high cardinality). Kind `SERVER`.

| Attribute | Type | Requirement | Stability | Example | Display semantic | Cardinality |
|---|---|---|---|---|---|---|
| `graphql.operation.type` | string | Recommended | Development | `query`, `mutation`, `subscription` | enum | low |
| `graphql.operation.name` | string | Recommended | Development | `findBookById` | text | medium (client-supplied) |
| `graphql.document` | string | Opt-In | Development | the query text (redact) | text | high |

### 3.11 Cloud provider SDK spans (AWS SDK)

Development. Span name `Service.Operation` (for example `DynamoDB.GetItem`),
kind `CLIENT`. Attributes: `rpc.system.name`/`rpc.method` (the SDK operation),
`aws.request_id` (id, high), `aws.extended_request_id` (id, high),
`cloud.region` (enum, low). Service-specific (registry, Development):
`aws.s3.bucket` (text), `aws.s3.key` (text, high), `aws.s3.upload_id` (id),
`aws.sqs.queue.url` (text), `aws.dynamodb.*` (`aws.dynamodb.table_names`
string[], `aws.dynamodb.count` and `aws.dynamodb.scanned_count` int counts,
`aws.dynamodb.provisioned_read_capacity` double, `aws.dynamodb.index_name`,
`aws.dynamodb.consumed_capacity` JSON strings). The AWS page itself still
shows `rpc.system` as deprecated and `rpc.service` as deprecated.

### 3.12 Other domains listed on the site

| Domain | Status in this document |
|---|---|
| Browser, Mobile (Android, iOS), App | Not summarized (see skipped list) |
| Object stores | Page exists, not fetched |
| CloudEvents | Page exists, not fetched |
| DNS | Not fetched |
| Runtime environment (JVM, .NET, Go, Node.js, CPython) | Metrics only, skipped |
| System / hardware / NFS | Infrastructure metrics, skipped |

**Skipped domains (by name):** .NET, Apps, Azure resource logs, Browser, CLI
programs, CloudEvents, Configuration, DNS, hardware, Mobile platform, Network
(beyond the attributes in 2.5), NFS, object stores, OpenTelemetry SDK (`otel.*`
self-telemetry), runtime environment (JVM, Go, Node.js, CPython, Kestrel),
system (CPU, memory, disk, filesystem, OS metrics).

---

## 4. Resource conventions

Resource attributes describe *who produced* the telemetry. In OTLP they sit on
the Resource, not on individual spans, so show them as a per-source header or
filter facet. The cloud-provider-specific attributes are Development.

### 4.1 Service, deployment, SDK

| Attribute | Type | Requirement | Stability | Unit / example | Display semantic | Cardinality |
|---|---|---|---|---|---|---|
| `service.name` | string | Required (SDK default `unknown_service`) | Stable | `shoppingcart` | text, **group-by** | low |
| `service.namespace` | string | Recommended | Stable | `Shop` | text, group-by | low |
| `service.version` | string | Recommended | Stable | `2.0.0`, `a01dbef8a` (format undefined) | text | low |
| `service.instance.id` | string | Recommended | Stable | `627cc493-f310-47de-96bd-71410b7dec09` | id | high |
| `service.criticality` | string | | Alpha | `critical`, `high`, `medium`, `low` | enum | low |
| `service.instance.cost_center.id` / `.name` | string | | Development | | id / text | low |
| `deployment.environment.name` | string | Recommended | Stable | `staging`, `production` | enum, group-by | low |
| `deployment.id` / `deployment.name` / `deployment.status` | string | | Development | `failed`, `succeeded` | id / text / enum | varies |
| `telemetry.sdk.name` | string | Required | Stable | `opentelemetry` | enum | low |
| `telemetry.sdk.language` | string | Required | Stable | `go`, `java`, `python`, `nodejs`, `webjs`, `dotnet`, `rust`, ... | enum | low |
| `telemetry.sdk.version` | string | Required | Stable | `1.2.3` | text | low |
| `telemetry.distro.name` / `.version` | string | | Stable | auto-instrumentation distribution | text | low |

`service.name` is the primary grouping key for any trace or metric view.
(Requirement levels for the resource attributes above are from the resource
conventions, which were not fetched as a page; "Required" for `service.name`
and `telemetry.sdk.*` is stated here from the SDK behaviour `(unverified)`.)

### 4.2 Host, OS, process, container

| Attribute | Type | Stability | Unit / example | Display semantic | Cardinality |
|---|---|---|---|---|---|
| `host.name` | string | Development | `opentelemetry-test` | text, group-by | low |
| `host.id` | string | Development | `fdbf79e8af94cb7f9e8df36789187052` | id | high |
| `host.arch` | string | Development | `amd64`, `arm64`, `x86`, `s390x`, `ppc64` | enum | low |
| `host.type` | string | Development | `n1-standard-1` (machine type) | enum | low |
| `host.image.id` / `host.image.name` / `host.image.version` | string | Development | `ami-07b06b442921831e5` | id / text / text | low |
| `host.ip` / `host.mac` | string[] | Development | non-loopback addresses (MAC is sensitive) | text (list) | high |
| `host.cpu.model.name` | string | Development | `11th Gen Intel(R) Core(TM) i7-1185G7 @ 3.00GHz` | text | low |
| `host.cpu.cache.l2.size` | int | Development | bytes | bytes | low |
| `process.pid` | int | Release Candidate | `1234` | id (never comma-format) | high |
| `process.parent_pid` | int | Release Candidate | `111` | id | high |
| `process.executable.name` | string | Release Candidate | `otelcol` | text, group-by | low |
| `process.executable.path` | string | Release Candidate | `/usr/bin/cmd/otelcol` | text | low |
| `process.command_line` | string | Release Candidate | full command (may contain secrets) | text | high |
| `process.command_args` | string[] | Release Candidate | argv | text (list) | high |
| `process.owner` / `process.user.name` | string | Release Candidate | `root` | text | low |
| `process.creation.time` / `process.exit.time` | string | Release Candidate | ISO 8601 `2023-11-21T09:25:34.853Z` | instant | high |
| `process.exit.code` | int | Release Candidate | `127` | enum (code; 0 = success) | low |
| `process.runtime.name` / `.version` / `.description` | string | Release Candidate | `OpenJDK Runtime Environment` / `14.0.2` | text | low |
| `process.working_directory` | string | Release Candidate | `/root` | text | low |
| `container.id` | string | Stable | `a3bf90e006b2` | id | high |
| `container.name` | string | Development | runtime container name | text | medium |
| `container.image.name` | string | Stable | `gcr.io/opentelemetry/operator` | text, group-by | low |
| `container.image.tags` | string[] | Stable | `["v1.27.1"]` | text (list) | low |
| `container.image.id` | string | Development | `sha256:...` | id | low |
| `container.image.repo_digests` | string[] | Stable | `["example@sha256:..."]` | id (list) | low |
| `container.runtime.name` | string | Development | `docker`, `containerd` | enum | low |
| `container.label.<key>` | string | Development | | text | varies |

### 4.3 Kubernetes

Name and uid pairs exist for each kind. Names are `text` and group-by (low
cardinality); uids are `id` (high cardinality).

| Attribute | Type | Stability | Example | Display semantic | Cardinality |
|---|---|---|---|---|---|
| `k8s.cluster.name` | string | Stable | `opentelemetry-cluster` | text, group-by | low |
| `k8s.cluster.uid` | string | Stable | UID of `kube-system` namespace | id | low |
| `k8s.namespace.name` | string | Stable | `default` | text, group-by | low |
| `k8s.node.name` / `k8s.node.uid` | string | Stable | `node-1` | text / id | low / high |
| `k8s.pod.name` | string | Stable | `opentelemetry-pod-autoconf` | text | high |
| `k8s.pod.uid` | string | Stable | UUID | id | high |
| `k8s.pod.ip` | string | Stable | `172.18.0.2` | text | high |
| `k8s.pod.start_time` | string | Stable | ISO 8601 `2025-12-04T08:41:03Z` | instant | high |
| `k8s.pod.status.phase` | string | Development | `Pending`, `Running` | enum | low |
| `k8s.container.name` | string | Stable | `redis` | text | low |
| `k8s.container.restart_count` | int | Stable | count of restarts | count | low |
| `k8s.container.status.reason` | string | Development | `CrashLoopBackOff`, `OOMKilled` | enum | low |
| `k8s.{deployment,replicaset,statefulset,daemonset,job,cronjob}.name` | string | Stable | | text, group-by | low |
| `k8s.<kind>.uid` | string | Stable | | id | high |
| `k8s.<kind>.label.<key>` / `.annotation.<key>` | string | Stable | | text | varies |

### 4.4 Cloud

| Attribute | Type | Stability | Unit / example | Display semantic | Cardinality |
|---|---|---|---|---|---|
| `cloud.provider` | string | Development | `aws`, `azure`, `gcp`, `alibaba_cloud`, `akamai_cloud`, `heroku`, `hetzner`, `ibm_cloud`, `oracle_cloud`, `scaleway_cloud`, `tencent_cloud`, `vultr` | enum | low |
| `cloud.platform` | string | Development | `aws_lambda`, `aws_ecs`, `aws_eks`, `aws_ec2`, `azure.functions`, `azure.aks`, `gcp_cloud_run`, `gcp_cloud_functions`, `gcp_compute_engine`, `gcp_kubernetes_engine`, `gcp_app_engine` | enum | low |
| `cloud.region` | string | Development | `us-central1`, `us-east-1` | enum, group-by | low |
| `cloud.availability_zone` | string | Development | `us-east-1c` | enum | low |
| `cloud.account.id` | string | Development | `111111111111` (Azure: subscription id) | id (never numeric-format; may have leading zeros) | low |
| `cloud.resource_id` | string | Development | ARN, Azure resource id, GCP full resource name | id | high |

Provider-specific resource and span attributes (all Development):

| Provider | Key attributes (one line) |
|---|---|
| AWS | `aws.ecs.cluster.arn`, `aws.ecs.task.arn`, `aws.ecs.task.family`, `aws.ecs.task.revision`, `aws.ecs.launchtype` (`ec2`/`fargate`), `aws.eks.cluster.arn`, `aws.lambda.invoked_arn`, `aws.log.group.names[]`, `aws.log.stream.names[]`, `aws.request_id` |
| GCP | `gcp.cloud_run.job.execution`, `gcp.cloud_run.job.task_index` (int), `gcp.gce.instance.name`, `gcp.gce.instance.hostname`, `gcp.gce.instance_group_manager.name`, `gcp.client.service` (for example `run`, `spanner`), `gcp.apphub.*` (application, service, workload ids and criticality/environment types) |
| Azure | `azure.resource_group.name`, `azure.resource_provider.namespace`, `azure.service.request.id`, `azure.client.id`, `azure.cosmosdb.operation.request_charge` (double, request units), `azure.cosmosdb.consistency.level`, `azure.servicebus.*`, `azure.eventhubs.*` |

---

## 5. Display cheat sheet for a viewer

| Pattern | Examples | Default visualization | Notes |
|---|---|---|---|
| Duration metric (unit `s`) or attribute in seconds | `http.*.request.duration`, `db.client.operation.duration`, `rpc.*.call.duration`, `gen_ai.*.duration`, `messaging.*.duration`, `faas.*_duration`, `cicd.pipeline.run.duration` | Heatmap over time + p50/p95/p99 lines; scale unit to ms/s/min | OTLP histograms carry explicit bucket bounds: heatmap needs them; percentiles are interpolated estimates |
| Span duration (end minus start) | any span | Latency distribution, waterfall | Always from timestamps, never an attribute |
| Time-to-first-token style (`gen_ai.server.time_to_first_token`, `gen_ai.response.time_to_first_chunk`) | | Percentiles over time, by `gen_ai.request.model` | Value in seconds |
| Route / operation / method (low cardinality) | `http.route`, `url.template`, `db.operation.name`, `db.query.summary`, `db.collection.name`, `rpc.method`, `messaging.operation.name`, `messaging.destination.template`, `graphql.operation.type`, `faas.trigger` | **Group-by** breakdown (top-N bar, table); color by value | Safe because the spec requires low cardinality; still cap top-N and add "other" |
| Name-like with variable cardinality | `messaging.destination.name`, `graphql.operation.name`, `k8s.pod.name`, `container.name` | Group-by with cap and search | Cardinality depends on the deployment |
| `error.type`, `rpc.status_code`, `db.response.status_code`, `http.response.status_code` | | Error-rate breakdown (error spans / total) per route or service; stacked by value | Success has no `error.type`: rate = spans with `error.type` / all. HTTP status: group as 2xx/3xx/4xx/5xx, then drill to code |
| Span status Error | any span | Red marker; count over time | Status is not an attribute |
| Ids | `trace_id`, `span_id`, `parent_span_id`, `enduser.id`, `messaging.message.id`, `messaging.message.conversation_id`, `gen_ai.response.id`, `gen_ai.conversation.id`, `gen_ai.tool.call.id`, `faas.invocation.id`, `service.instance.id`, `host.id`, `container.id`, `process.pid`, `k8s.*.uid`, `log.record.uid`, `aws.request_id`, `cicd.pipeline.task.run.id` | **Filter / drill-down only**; monospace, copy button; never group-by, never numeric formatting or scaling, never sum | `process.pid`, `server.port`, `network.*.port`, `kafka.offset`, `gen_ai.request.seed`, `cloud.account.id` are numbers in OTLP but are identifiers |
| Token counts | `gen_ai.usage.*_tokens`, `gen_ai.client.inference.usage.*` | **Sum over time, by `gen_ai.request.model`** (stack input vs output); per-operation histograms for distribution | Cache-read, cache-write and reasoning tokens are *subsets* of input/output: never add them on top |
| Other counts | `db.response.returned_rows`, `http.request.resend_count`, `messaging.batch.message_count`, `k8s.container.restart_count`, `{request}`, `{connection}`, `{message}`, `{error}` | Counter: rate and sum over time; UpDownCounter / gauge: line of current value | Thousands separators are fine |
| Byte sizes | `http.*.body.size`, `messaging.message.body.size`, `faas.mem_usage`, `host.cpu.cache.l2.size`, unit `By` | **Binary scaling** (KiB, MiB, GiB); histogram or percentile | Prefer powers of 1024 |
| Ratios and utilization | unit `1` (for example `*.utilization`) | Percent axis 0 to 100 | Do not apply byte or count scaling |
| Instants | `faas.document.time`, `process.creation.time`, `k8s.pod.start_time`, `azure.*.enqueued_time` | Absolute timestamp with zone; relative age on hover | ISO 8601 strings *or* epoch integers (the Azure ones are epoch **seconds**; OTLP timestamps are epoch **nanoseconds**) |
| Booleans | `faas.coldstart`, `gen_ai.request.stream`, `kafka.message.tombstone` | Badge; group-by true/false | |
| Enums with well-known values | `network.transport`, `db.system.name`, `messaging.system.name`, `cloud.provider`, `telemetry.sdk.language` | Group-by; color or icon by value | Custom values are allowed; do not reject unknown values |
| Large or sensitive text | `db.query.text`, `url.full`, `url.query`, `exception.stacktrace`, `exception.message`, `process.command_line`, `gen_ai.*.messages`, `graphql.document`, `log.record.original` | Monospace, truncated, expandable; full-text filter | High cardinality: never group-by; treat as potentially sensitive |
| String-array attributes | `http.request.header.<key>`, `gen_ai.response.finish_reasons`, `host.ip`, `container.image.tags` | Chips; filter by membership | |
| Template (prefix) attributes | `http.request.header.*`, `container.label.*`, `k8s.pod.label.*` | One row per key | Match by prefix |
| Resource attributes | `service.name`, `deployment.environment.name`, `service.version`, `cloud.region`, `k8s.namespace.name` | Global facet filters; color-code by `service.name` | Per-source, not per-span |
| Deprecated / renamed | see section 2.7 | Normalize to the new name on ingest; keep the original visible | |

**Pitfall: the wire type does not reveal the meaning.** An OTLP `int64` can be
a timestamp in epoch nanoseconds, a duration, a byte size, a count, a port, a
process id or an opaque 64-bit identifier; they look identical by type alone.
Treating a large-looking integer as "a number to format" corrupts ids and
timestamps; treating it as an id loses scale on sizes. The semantic type must
come from the **registry** (name, description, unit text), or from the metric
`unit`, **not** from the value. For unknown (custom) attributes fall back to
`text` or a plain number with no scaling, and let the user override.

Related pitfalls:

- `db.response.status_code` and `rpc.status_code` are **strings** (they can be
  `08P01`, `ORA-17002`, `DEADLINE_EXCEEDED`); do not parse as numbers.
  `http.response.status_code` is an int.
- A metric's *unit* is in the metric metadata, not in the name, and not in
  datapoint attributes; `{request}`-style units mean "count".
- A histogram's *sum* and *count* give a mean; percentiles need the buckets.
- UpDownCounter values are current levels (sum across series), not rates.

---

## 6. Unverified items

1. SQS messaging page (`/messaging/sqs`) returned 404; SQS span rules not read.
2. Gen-AI embeddings and retrieval span pages (`client-embeddings.md`,
   `retrieval.md`) were not read; their attributes are not summarized.
3. `gen_ai.token.modality` well-known values not fetched.
4. `gen_ai.client.token.usage` (older single token histogram) not confirmed in
   the current pages.
5. The semantic-conventions-genai repository showed no release version, so its
   version could not be recorded.
6. `db.client.connection.wait_time` and `.use_time` (and the attribute list of
   `.create_time`): the page text was truncated.
7. Schema-file transformation syntax (`rename_attributes`): not fetched.
8. The `any` attribute type in the YAML grammar: documentation inconsistent.
9. `messaging.system` to `messaging.system.name` rename: the current name was
   confirmed on the spans page, but the deprecation mapping was not fetched.
10. Task-run span name and `cicd.pipeline.run.id` / `cicd.pipeline.run.state`
    attribute details in the CI/CD span page.
11. Non-gRPC `rpc.status_code` value sets (JSON-RPC, Dubbo, Connect).
12. Requirement levels of resource attributes (`service.name`,
    `telemetry.sdk.*`): the resource conventions page itself was not fetched.
13. The in-process agent span name `gen_ai.invoke_agent.internal`.

---

## 7. Sources

All fetched 2026-11-20.

Site and general:

- https://opentelemetry.io/docs/specs/semconv/ (version 1.45.0)
- https://opentelemetry.io/docs/specs/semconv/general/recording-errors/
- https://opentelemetry.io/docs/specs/semconv/general/trace/
- https://opentelemetry.io/docs/specs/semconv/general/naming/
- https://opentelemetry.io/docs/specs/semconv/general/metrics/
- https://opentelemetry.io/docs/specs/semconv/general/events/
- https://opentelemetry.io/docs/specs/semconv/general/semantic-convention-groups/
- https://opentelemetry.io/docs/specs/otel/trace/api/
- https://opentelemetry.io/docs/specs/otel/schemas/
- https://github.com/open-telemetry/semantic-conventions (and the GitHub API
  listing of `model/` and latest release `v1.45.0`, 2026-11-02)
- https://github.com/open-telemetry/weaver
- https://raw.githubusercontent.com/open-telemetry/weaver/main/schemas/semconv-syntax.md
- https://raw.githubusercontent.com/open-telemetry/semantic-conventions/main/model/http/spans.yaml

Registry:

- https://opentelemetry.io/docs/specs/semconv/registry/attributes/ error, server, client, network, url, user-agent, enduser, log, exception, http, db, rpc, gen-ai, service, deployment, telemetry, host, process, container, k8s, cloud, aws, gcp, azure (one page each, under `.../registry/attributes/<name>/`)

HTTP, database, RPC, messaging, FaaS, others:

- https://opentelemetry.io/docs/specs/semconv/http/http-spans/
- https://opentelemetry.io/docs/specs/semconv/http/http-metrics/
- https://opentelemetry.io/docs/specs/semconv/database/database-spans/
- https://opentelemetry.io/docs/specs/semconv/database/database-metrics/ (first 100000 characters only)
- https://opentelemetry.io/docs/specs/semconv/db/postgresql/
- https://opentelemetry.io/docs/specs/semconv/db/mysql/
- https://opentelemetry.io/docs/specs/semconv/db/mongodb/
- https://opentelemetry.io/docs/specs/semconv/db/redis/
- https://opentelemetry.io/docs/specs/semconv/db/sql/
- https://opentelemetry.io/docs/specs/semconv/rpc/rpc-spans/
- https://opentelemetry.io/docs/specs/semconv/rpc/grpc/
- https://opentelemetry.io/docs/specs/semconv/rpc/rpc-metrics/
- https://opentelemetry.io/docs/specs/semconv/messaging/messaging-spans/
- https://opentelemetry.io/docs/specs/semconv/messaging/messaging-metrics/
- https://opentelemetry.io/docs/specs/semconv/messaging/kafka/
- https://opentelemetry.io/docs/specs/semconv/messaging/rabbitmq/
- https://opentelemetry.io/docs/specs/semconv/messaging/gcp-pubsub/
- https://opentelemetry.io/docs/specs/semconv/messaging/aws-sqs/ (404)
- https://opentelemetry.io/docs/specs/semconv/faas/faas-spans/
- https://opentelemetry.io/docs/specs/semconv/faas/faas-metrics/
- https://opentelemetry.io/docs/specs/semconv/exceptions/exceptions-spans/
- https://opentelemetry.io/docs/specs/semconv/exceptions/exceptions-logs/
- https://opentelemetry.io/docs/specs/semconv/feature-flags/feature-flags-events/
- https://opentelemetry.io/docs/specs/semconv/cicd/cicd-spans/
- https://opentelemetry.io/docs/specs/semconv/cicd/cicd-metrics/
- https://opentelemetry.io/docs/specs/semconv/graphql/graphql-spans/
- https://opentelemetry.io/docs/specs/semconv/cloud-providers/
- https://opentelemetry.io/docs/specs/semconv/cloud-providers/aws-sdk/

Generative AI (redirect notices on opentelemetry.io; content from the new repository):

- https://opentelemetry.io/docs/specs/semconv/gen-ai/gen-ai-spans/ (moved notice)
- https://opentelemetry.io/docs/specs/semconv/gen-ai/gen-ai-metrics/ (moved notice)
- https://github.com/open-telemetry/semantic-conventions-genai
- https://github.com/open-telemetry/semantic-conventions-genai/tree/main/docs
- https://raw.githubusercontent.com/open-telemetry/semantic-conventions-genai/main/docs/gen-ai/gen-ai-spans.md
- https://raw.githubusercontent.com/open-telemetry/semantic-conventions-genai/main/docs/gen-ai/client-inference.md
- https://raw.githubusercontent.com/open-telemetry/semantic-conventions-genai/main/docs/gen-ai/gen-ai-metrics.md
- https://raw.githubusercontent.com/open-telemetry/semantic-conventions-genai/main/docs/gen-ai/gen-ai-token-metrics.md
- https://raw.githubusercontent.com/open-telemetry/semantic-conventions-genai/main/docs/gen-ai/execute-tool.md
- https://raw.githubusercontent.com/open-telemetry/semantic-conventions-genai/main/docs/gen-ai/client-invoke-agent.md
- https://raw.githubusercontent.com/open-telemetry/semantic-conventions-genai/main/docs/gen-ai/mcp.md
- https://api.github.com/repos/open-telemetry/semantic-conventions-genai/contents/docs/gen-ai (file listing)
