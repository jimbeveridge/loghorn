package otlp

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/status"
)

// startGRPC serves rcv over gRPC on a loopback listener and returns a client
// connection to it. The receiver is drained at cleanup.
func startGRPC(t *testing.T, rcv *Receiver) *grpc.ClientConn {
	t.Helper()
	ln, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	rcv.ServeGRPC(ln)
	t.Cleanup(func() { rcv.Drain(0, 100*time.Millisecond) })
	cc, err := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cc.Close() })
	return cc
}

func ctx5(t *testing.T) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return c
}

func TestGRPCLogs(t *testing.T) {
	logs := &sink{}
	cc := startGRPC(t, NewReceiver(logs.collect, nil, fixedNow))
	if _, err := collogspb.NewLogsServiceClient(cc).Export(ctx5(t), twoRecords()); err != nil {
		t.Fatal(err)
	}
	want := MapLogs(twoRecords(), fixedNow())
	if logs.count() != 2 || len(want) != 2 {
		t.Fatalf("got %d lines, want %d", logs.count(), len(want))
	}
	for i := range want {
		if !bytes.Equal(logs.lines[i], want[i]) {
			t.Fatalf("line %d = %q; want %q", i, logs.lines[i], want[i])
		}
	}
}

func TestGRPCRunLines(t *testing.T) {
	logs := &sink{}
	var mu sync.Mutex
	var runs []RunLine
	rcv := NewReceiver(logs.collect, nil, fixedNow)
	rcv.SetRunLines(func(l RunLine) {
		mu.Lock()
		defer mu.Unlock()
		runs = append(runs, l)
	})
	cc := startGRPC(t, rcv)
	if _, err := collogspb.NewLogsServiceClient(cc).Export(ctx5(t), mixedRequest()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(runs) != 2 || logs.count() != 1 {
		t.Fatalf("run lines %d, log lines %d; want 2 and 1", len(runs), logs.count())
	}
}

func TestGRPCTraces(t *testing.T) {
	spans := &sink{}
	cc := startGRPC(t, NewReceiver(func([]byte) {}, spans.collect, fixedNow))
	if _, err := coltracepb.NewTraceServiceClient(cc).Export(ctx5(t), oneSpanReq("a")); err != nil {
		t.Fatal(err)
	}
	if spans.count() != 1 {
		t.Fatalf("span lines = %d; want 1", spans.count())
	}
	cc2 := startGRPC(t, NewReceiver(func([]byte) {}, nil, fixedNow))
	if _, err := coltracepb.NewTraceServiceClient(cc2).Export(ctx5(t), oneSpanReq("a")); err != nil {
		t.Fatalf("nil spans sink: %v", err)
	}
}

func TestGRPCMetrics(t *testing.T) {
	cc := startGRPC(t, NewReceiver(func([]byte) {}, nil, fixedNow))
	c := colmetricspb.NewMetricsServiceClient(cc)
	for _, req := range []*colmetricspb.ExportMetricsServiceRequest{{}, {ResourceMetrics: nil}} {
		if _, err := c.Export(ctx5(t), req); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGRPCGzip(t *testing.T) {
	logs := &sink{}
	cc := startGRPC(t, NewReceiver(logs.collect, nil, fixedNow))
	_, err := collogspb.NewLogsServiceClient(cc).Export(ctx5(t), twoRecords(), grpc.UseCompressor(gzip.Name))
	if err != nil {
		t.Fatal(err)
	}
	if logs.count() != 2 {
		t.Fatalf("delivered %d; want 2", logs.count())
	}
}

func TestGRPCTooLarge(t *testing.T) {
	logs := &sink{}
	cc := startGRPC(t, NewReceiver(logs.collect, nil, fixedNow))
	big := req(nil, nil, &logspb.LogRecord{TimeUnixNano: 1, Body: sv(strings.Repeat("x", 17<<20))})
	_, err := collogspb.NewLogsServiceClient(cc).Export(ctx5(t), big)
	if status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("err = %v; want ResourceExhausted", err)
	}
	if logs.count() != 0 {
		t.Fatalf("delivered %d", logs.count())
	}
}

func TestGRPCDrainWaitsForInflight(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	got := 0
	rcv := NewReceiver(func([]byte) {
		mu.Lock()
		got++
		first := got == 1
		mu.Unlock()
		if first {
			close(entered)
			<-release
		}
	}, nil, fixedNow)
	cc := startGRPC(t, rcv)
	callDone := make(chan error, 1)
	go func() {
		_, err := collogspb.NewLogsServiceClient(cc).Export(context.Background(), twoRecords())
		callDone <- err
	}()
	<-entered
	rcv.mu.Lock()
	n := rcv.inflight
	rcv.mu.Unlock()
	if n != 1 {
		t.Fatalf("inflight = %d with a gRPC call blocked; want 1", n)
	}
	drained := make(chan struct{})
	go func() { rcv.Drain(50*time.Millisecond, 3*time.Second); close(drained) }()
	select {
	case <-drained:
		t.Fatal("Drain returned while a gRPC call was in flight")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	select {
	case <-drained:
	case <-time.After(3 * time.Second):
		t.Fatal("Drain did not return after release")
	}
	if err := <-callDone; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if got != 2 {
		t.Fatalf("delivered %d lines; want 2", got)
	}
}

func TestGRPCAfterDrainUnavailable(t *testing.T) {
	logs := &sink{}
	rcv := NewReceiver(logs.collect, nil, fixedNow)
	cc := startGRPC(t, rcv)
	rcv.Drain(0, time.Second)
	_, err := collogspb.NewLogsServiceClient(cc).Export(ctx5(t), twoRecords())
	if err == nil || status.Code(err) != codes.Unavailable {
		t.Fatalf("err = %v; want Unavailable", err)
	}
	if logs.count() != 0 {
		t.Fatalf("delivered %d after Drain", logs.count())
	}
}

func TestDrainWaitsForBothTransports(t *testing.T) {
	enter := make(chan struct{}, 2)
	release := make(chan struct{})
	rcv := NewReceiver(func([]byte) {
		enter <- struct{}{}
		<-release
	}, nil, fixedNow)
	ln, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	rcv.Serve(ln)
	cc := startGRPC(t, rcv)
	httpDone := make(chan struct{})
	go func() {
		defer close(httpDone)
		post(t, "http://"+ln.Addr().String()+"/v1/logs", ctProto, mustProto(t, req(nil, nil, &logspb.LogRecord{TimeUnixNano: 1, Body: sv("h")})), nil)
	}()
	go func() {
		_, _ = collogspb.NewLogsServiceClient(cc).Export(context.Background(), req(nil, nil, &logspb.LogRecord{TimeUnixNano: 1, Body: sv("g")}))
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-enter:
		case <-time.After(3 * time.Second):
			t.Fatal("a call never reached the callback")
		}
	}
	drained := make(chan struct{})
	go func() { rcv.Drain(50*time.Millisecond, 5*time.Second); close(drained) }()
	select {
	case <-drained:
		t.Fatal("Drain returned with both calls in flight")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	select {
	case <-drained:
	case <-time.After(3 * time.Second):
		t.Fatal("Drain did not return after release")
	}
	select {
	case <-httpDone:
	case <-time.After(3 * time.Second):
		t.Fatal("the HTTP post never finished")
	}
}
