# OTLP over gRPC — design

Date: 2026-11-27
Supersedes: `2026-11-19-otlp-grpc-design.md` (written for the removed `-otel`
flag; its one-port plan is dropped here).

## Intent

`serve` receives OTLP over HTTP only, on 4318. Nearly every comparable tool
also listens on 4317 for OTLP/gRPC (`COMPETITORS.md`, gap 3), and several
SDKs default to gRPC. An app that sends gRPC to `localhost:4317` by default,
or that builds a gRPC exporter in code, can't reach loghorn today, and its
SDK drops the data silently.

This adds a gRPC receiver to `serve` on 4317, a `run -grpc` switch for
commands whose code builds a gRPC exporter, and a hint when a gRPC client
hits the HTTP port by mistake.

## Goals

- `serve` accepts OTLP/gRPC on 4317 for logs, traces and metrics. Logs and
  spans are mapped, stored and routed exactly as the HTTP receiver does
  (same mapping, same run-line split, same files and store); metrics are
  validated and discarded.
- `loghorn run -grpc -- <cmd>` points the command's SDK at gRPC, so an app
  whose code builds a gRPC exporter is recorded with no other setup.
- A gRPC client that reaches an OTLP/HTTP port produces a visible hint
  instead of silent loss.

## Non-goals

- gRPC on the HTTP port (4318) or one port for both transports. Considered
  and deferred (see Approaches); can be added later on top of this.
- TLS, auth, or gRPC streaming.
- A config key for `-grpc` (user- or repo-level). Whether an app hard-codes
  gRPC is a property of the app; wait until someone needs it saved.
- `http/json` as a `run` choice: the HTTP receiver already takes both HTTP
  encodings at the same endpoint, so it changes nothing for loghorn.

## Anti-goals

- Changing anything for existing HTTP clients: `run` without `-grpc`, the
  shipper, `status -env`, and the 4318 receiver's behaviour all stay as
  they are.
- Breaking the startup rules in `CLAUDE.md`: every listener is bound before
  serving, and a bind failure undoes what came before it.

## Approaches

- **A. A separate native gRPC listener (chosen).** `grpc.Server.Serve` on
  its own port. Stable APIs, nothing on the HTTP path changes. A command
  under `run` that hard-codes gRPC needs `run -grpc`.
- **B. A, plus gRPC on 4318 and on `run`'s private port.** Split each
  incoming connection on the HTTP/2 preface: preface → the native gRPC
  server through an in-process listener, anything else → the existing HTTP
  server. Any exporter under `run` works with no flag. Rejected for now: it
  isn't needed yet, and it adds a connection sniffer (slow clients, short
  reads, deadlines) and more drain paths to test. A's gRPC server is what B
  would reuse, so B stays open.
- **One port via `grpc.Server.ServeHTTP` + h2c** (the Nov 19 plan).
  Dropped: the CLI design already fixed 4317 as a separate port, and it
  turns on HTTP/2 for the HTTP receiver.

The user chose A, with `run -grpc` as a plain switch.

## Design

### The gRPC receiver (`internal/otlp`)

The existing `Receiver` gains a gRPC side, so both transports share one
delivery path and one drain:

- `(*Receiver).ServeGRPC(ln net.Listener)` starts a `grpc.Server` on `ln`
  in a goroutine. It may be called alongside `Serve` (HTTP) on the same
  receiver.
- Registers the three collector services from
  `go.opentelemetry.io/proto/otlp/collector/{logs,trace,metrics}/v1`:
  - `LogsService.Export` → `SplitRunLines` (when `runLines` is set) then
    `MapLogs`, delivered as the HTTP `/v1/logs` path does.
  - `TraceService.Export` → `MapSpans` (when `spans` is set).
  - `MetricsService.Export` → accept and discard. It must be registered:
    an unregistered service answers `Unimplemented` and SDKs log an export
    error every interval.
  - Replies are empty `Export*ServiceResponse`s, as on HTTP.
- The delivery block in `ServeHTTP` (the `dmu` read lock, the `closed`
  check, the three callback loops) moves into one helper both transports
  call. After `Drain` has closed the receiver, a gRPC call returns
  `codes.Unavailable` and delivers nothing (HTTP's 503).
- A unary interceptor brackets every call with `begin`/`end`, so the
  in-flight count and idle clock `Drain` waits on cover both transports.
- `Drain` stops the gRPC server too: `GracefulStop` bounded by the same
  remaining time as the HTTP `Shutdown`, then `Stop` if it hasn't returned.
- `grpc.MaxRecvMsgSize(MaxBody)` (gRPC's default is 4 MB; HTTP allows
  16 MB). Blank-import `google.golang.org/grpc/encoding/gzip` so gzip
  requests decode.
- No Host/`:authority` check: the listener is loopback-only and browsers
  can't speak raw gRPC, so the DNS-rebinding route the HTTP guard closes
  doesn't exist here. Say so in a comment.
- `google.golang.org/grpc` becomes a direct dependency; run `go mod tidy`
  after (see `CLAUDE.md`, Go modules). Measure the release binary size
  before and after and record it in the commit message.

### Wrong-transport hint

With HTTP/2 not enabled on the HTTP server, Go's `net/http` passes a gRPC
client's opening `PRI * HTTP/2.0` request to the handler (it is exempt from
the Host check; `http1ServerSupportsRequest`, `isH2Upgrade`). `ServeHTTP`
checks for `req.Method == "PRI"` **before** the Host guard, answers an
error and closes the connection, and calls an optional callback:

- `(*Receiver).SetWrongTransport(func())`, called at most once a minute
  (SDKs retry every few seconds).
- `serve` logs: `a client sent OTLP/gRPC to the OTLP/HTTP port <port>; send
  gRPC to <grpc port>, or use 'loghorn run -grpc'`.
- `run` with serve down (its private receiver, below) prints once to
  stderr: `loghorn: the command sent OTLP over gRPC; rerun with -grpc to
  record it`. Under a running serve, `run` can't attribute the hit to its
  command; serve's log is the only signal.

### serve: ports, config, session

Follows the port rules already fixed in `2026-11-23-cli-subcommands-design.md`:

- Flag `serve -otlp-grpc-port N` (`-1` = unset, `0` = pick a free port),
  config `[serve] otlp-grpc-port` (`omitzero`), default
  `config.DefaultOTLPGRPCPort = 4317`. `ServeConfig.Resolved()` returns
  all three ports; update its callers (`cmd_serve.go`, `cmd_run.go`'s
  one-shot serve, `cmd_status.go`).
- `serve.Options.OTLPGRPCPort`. `Start` binds it right after the OTLP/HTTP
  port; failure is `*PortError{Which: "otlp-grpc"}` and closes the web and
  HTTP listeners and everything before them. `cmd_serve.go`'s port-error
  message (`flagName, key, what`) gains the gRPC case, naming
  `-otlp-grpc-port` and `[serve] otlp-grpc-port`.
- **A taken 4317 is fatal, like the other ports (user's decision).** There
  is no way to turn gRPC off. Rationale: a Collector or Jaeger holding 4317
  almost always holds 4318 too, so serve already fails for those users; and
  it keeps a session `otlpGrpcPort` of 0 meaning only "serve from before
  this change". A one-shot `run -serve` that hits it falls back to the
  serve-down mode as it does for any port error today.
- `sock.Session.OTLPGRPCPort` (`json:"otlpGrpcPort,omitempty"`) and
  `web.Options.OTLPGRPCPort`, reported by `/api/session`. A helper
  `Session.OTLPGRPCEndpoint()` returns `http://127.0.0.1:<port>`.
- `agentServeMessage` names all three ports.

### run -grpc

- New run flag `-grpc` (bool): "point the command's OpenTelemetry SDK at
  serve's OTLP/gRPC port, for apps whose code builds a gRPC exporter".
- `otlp.ChildEnv` takes the transport (e.g. a `grpc bool` argument). With
  gRPC it sets:
  - `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` and `…_TRACES_ENDPOINT` to
    `http://127.0.0.1:<grpc port>` **with no `/v1/...` path** (gRPC
    exporters use host and port; some reject a path);
  - `OTEL_EXPORTER_OTLP_ENDPOINT` to the same, under the existing rule (only
    when the user hasn't set it);
  - `OTEL_EXPORTER_OTLP_LOGS_PROTOCOL` and `…_TRACES_PROTOCOL` to `grpc`;
  - `OTEL_EXPORTER_OTLP_LOGS_INSECURE` and `…_TRACES_INSECURE` to `true`
    (several gRPC exporters default to TLS; the `http://` scheme alone isn't
    honoured by all). The generic `OTEL_EXPORTER_OTLP_INSECURE=true` is set
    only when loghorn also sets the generic endpoint: a user's own generic
    endpoint may be a remote TLS collector for their metrics, and forcing
    plaintext would break it. *(Builder's-check call.)* Set only with
    `-grpc`, so other runs are untouched.
  - Everything else (`OTEL_LOGS_EXPORTER`, `OTEL_TRACES_EXPORTER`,
    `OTEL_RESOURCE_ATTRIBUTES`, `LOGHORN_RUN_ID`) as today. (`LOGHORN_RUN_ID` has since been removed; see `2026-12-04-workspaces-and-runs-design.md` §8.)
- Without `-grpc`, `ChildEnv`'s output is byte-for-byte what it is now.
- `run`'s own stdout/stderr lines still go to serve through the shipper
  over HTTP, with or without `-grpc`.
- **Old serve.** If the running serve's session has `otlpGrpcPort` 0 (a
  serve from before this change), `run -grpc` warns on stderr
  (`serve <version> doesn't accept OTLP/gRPC; restart it to record this
  command's OTLP`) and runs the command anyway, its stdout still recorded.
- **serve down, record mode** (`connectIncoming`): with `-grpc`, bind a
  second private loopback listener and `ServeGRPC` the same receiver on it;
  the child's env points at that port. The HTTP private listener stays
  (the wrong-transport hint lives there). Both are drained by the existing
  `rcv.Drain` in `finish`.
- **`run -serve` (one-shot)** binds 4317 like any serve.

### status

- When serve is up, add a line `otlp/grpc: <endpoint>` after `otlp/http:`
  (only when the session reports a gRPC port).
- `otelEnv` (the commented block in plain `status`) gains one comment line
  for gRPC-only exporters, e.g.
  `# gRPC exporters: OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4317 OTEL_EXPORTER_OTLP_PROTOCOL=grpc OTEL_EXPORTER_OTLP_INSECURE=true`.
  When serve is down the gRPC port comes from config, as the HTTP one does.
- `status -env` is unchanged (HTTP), so `eval "$(loghorn status -env)"`
  keeps working.

### Docs

- `topHelp` in `dispatch.go` and README between the help markers (kept equal
  by `TestReadmeUsageMatchesHelp`), README's serve section (4317 alongside
  4318), the `[serve]` config example, the flags table, and the run section
  (`-grpc`, when to use it).
- Mark `2026-11-19-otlp-grpc-design.md` superseded by this file, and drop
  the "(4317 is bound only once the gRPC receiver lands…)" note in the CLI
  design.

## Testing

- **Receiver, gRPC** (`internal/otlp`, real loopback gRPC client): logs,
  traces, metrics export; a log batch with `loghorn.run` records reaches
  `runLines`; gzip request decodes; a request over 16 MB fails
  `ResourceExhausted`; none of the three services answers `Unimplemented`.
- **Drain across transports:** an in-flight gRPC call delays `Drain`; a
  gRPC call after `Drain` gets `Unavailable` and nothing is delivered; an
  HTTP and a gRPC call in flight together are both waited for.
- **Wrong transport:** a gRPC client dialing the HTTP receiver fails and the
  callback fires once; a second attempt inside the minute doesn't fire it
  again; ordinary HTTP requests never fire it.
- **ChildEnv:** the gRPC variable set (no path, `grpc`, insecure), the
  user's generic endpoint kept, and the non-gRPC output unchanged (existing
  tests stay green untouched).
- **serve:** binds and reports `otlpGrpcPort`; a taken gRPC port fails
  with `PortError{Which:"otlp-grpc"}` and leaves nothing bound or locked
  (same shape as the existing web/HTTP port tests); config and flag
  precedence for the new port.
- **End-to-end** (root package, `loghornCmd`/`newServeEnv` rules: temp
  socket under `/tmp`, temp data dir, `noAgent`): a Go test child using
  `otlploggrpc` and `otlptracegrpc` configured only from the environment,
  under `run -grpc`, with serve up and with serve down (record mode); its
  logs and spans are stored. Also `run -grpc` against a fake old session
  with no gRPC port prints the warning.
- Hand check: one Node `@opentelemetry/exporter-trace-otlp-grpc` app under
  `run -grpc` (not automated).

## Left to the builder

- Exact names of the new helper, the transport argument to `ChildEnv`, and
  the error text and status sent for the `PRI` request.
- How the e2e child is built (a test binary mode, as existing e2e children
  are, is expected).
- Whether `ServeConfig.Resolved` returns a struct or three values.
