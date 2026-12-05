package otlp

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// ResourceAttr is one resource attribute loghorn gives a run's child.
type ResourceAttr struct{ Key, Value string }

// NewRunID names one loghorn run: the UTC start time and four random hex
// characters, e.g. 20261119T204012Z-3fa2.
func NewRunID(now time.Time) string {
	var b [2]byte
	_, _ = rand.Read(b[:])
	return now.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:])
}

// ChildEnv returns a copy of environ for a child whose OTLP logs and traces go
// to the receiver at endpoint (http://127.0.0.1:<port>). The logs and traces
// endpoint, protocol and exporter variables are always set, overriding the
// user's. Each variable replaces an
// existing one in place or is appended, so no key appears twice. A generic
// OTEL_EXPORTER_OTLP_ENDPOINT already set (and non-empty) is the user's and is
// kept; OTEL_RESOURCE_ATTRIBUTES gains loghorn.run.id, then each of attrs
// whose key the user's value doesn't already set. Their values are
// percent-encoded (see encodeResourceValue), so an SDK decodes them intact.
//
// With grpc, endpoint is the OTLP/gRPC address: the per-signal endpoints are
// the endpoint itself (no /v1/ path), the protocols are grpc, and the
// per-signal INSECURE variables are true. The generic INSECURE is set only
// when loghorn also sets the generic endpoint, so a user's own (possibly TLS)
// generic collector is not forced to plaintext.
func ChildEnv(environ []string, endpoint, runID string, attrs []ResourceAttr, grpc bool) []string {
	out := make([]string, 0, len(environ)+12)
	seen := map[string]bool{}
	value := map[string]string{}
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		// Later duplicates win, as in a process's environment.
		value[k] = v
	}
	set := map[string]string{
		"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":   endpoint + "/v1/logs",
		"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL":   "http/protobuf",
		"OTEL_LOGS_EXPORTER":                 "otlp",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": endpoint + "/v1/traces",
		"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL": "http/protobuf",
		"OTEL_TRACES_EXPORTER":               "otlp",
	}
	if grpc {
		set["OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"] = endpoint
		set["OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"] = endpoint
		set["OTEL_EXPORTER_OTLP_LOGS_PROTOCOL"] = "grpc"
		set["OTEL_EXPORTER_OTLP_TRACES_PROTOCOL"] = "grpc"
		set["OTEL_EXPORTER_OTLP_LOGS_INSECURE"] = "true"
		set["OTEL_EXPORTER_OTLP_TRACES_INSECURE"] = "true"
	}
	if value["OTEL_EXPORTER_OTLP_ENDPOINT"] == "" {
		set["OTEL_EXPORTER_OTLP_ENDPOINT"] = endpoint
		if grpc {
			set["OTEL_EXPORTER_OTLP_INSECURE"] = "true"
		}
	}
	user := value["OTEL_RESOURCE_ATTRIBUTES"]
	res := "loghorn.run.id=" + runID
	if user != "" {
		res = user + "," + res
	}
	has := map[string]bool{}
	for k := range ParseResourceAttrs(user) {
		has[k] = true
	}
	for _, a := range attrs {
		if has[a.Key] {
			continue
		}
		has[a.Key] = true
		res += "," + a.Key + "=" + encodeResourceValue(a.Value)
	}
	set["OTEL_RESOURCE_ATTRIBUTES"] = res
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		if seen[k] {
			continue
		}
		seen[k] = true
		if v, ok := set[k]; ok {
			out = append(out, k+"="+v)
		} else {
			out = append(out, kv)
		}
	}
	for _, k := range []string{
		"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", "OTEL_EXPORTER_OTLP_LOGS_PROTOCOL", "OTEL_LOGS_EXPORTER",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL", "OTEL_TRACES_EXPORTER",
		"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_RESOURCE_ATTRIBUTES",
		"OTEL_EXPORTER_OTLP_LOGS_INSECURE", "OTEL_EXPORTER_OTLP_TRACES_INSECURE", "OTEL_EXPORTER_OTLP_INSECURE",
	} {
		if v, ok := set[k]; ok && !seen[k] {
			out = append(out, k+"="+v)
		}
	}
	return out
}

// ParseResourceAttrs returns the attributes an OTEL_RESOURCE_ATTRIBUTES value
// sets, keys and values trimmed and values percent-decoded (a value that
// doesn't decode is kept as written). The last entry for a key wins, as in
// the SDKs; a key set to "" is present with an empty value.
func ParseResourceAttrs(v string) map[string]string {
	attrs := map[string]string{}
	for _, kv := range strings.Split(v, ",") {
		k, val, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		if d, err := url.PathUnescape(val); err == nil {
			val = d
		}
		attrs[strings.TrimSpace(k)] = val
	}
	return attrs
}

// encodeResourceValue percent-encodes v for OTEL_RESOURCE_ATTRIBUTES: '%', ','
// and '=' and every byte outside 0x21-0x7E, the W3C baggage form SDKs decode.
func encodeResourceValue(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c < 0x21 || c > 0x7E || c == '%' || c == ',' || c == '=' {
			fmt.Fprintf(&b, "%%%02X", c)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}
