package duckstore

import (
	"context"
	"testing"

	"github.com/jimbeveridge/loghorn/internal/adapter"
	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/record"
)

const (
	testRun  = "20261123T100000Z-ab12"
	runLine  = `{"loghorn.run.id":"` + testRun + `","timestamp":"2026-11-23T10:00:00Z","severity":"ERROR","message":"m","labels":{"schema":"api"}}`
	testDay  = 20780 // 2026-11-23
	numberIn = config.SeverityNumeric
)

func normalized(t *testing.T, line string, in config.Input) record.Record {
	t.Helper()
	r, ok := record.Normalize(adapter.New(in).ParseLine([]byte(line)), in)
	if !ok {
		t.Fatalf("not a record: %s", line)
	}
	return r
}

func shownSeverity(t *testing.T, e *Engine) any {
	t.Helper()
	got, err := e.Records(context.Background(), "true")
	if err != nil || len(got) != 1 {
		t.Fatalf("Records = %d, %v", len(got), err)
	}
	return got[0].Fields["severity"]
}

// TestRebuildUsesTheRunsInput: a record a run built with its own input
// config is shown the way that run built it, in the session and after a
// reopen, not with serve's config (independent review #1).
func TestRebuildUsesTheRunsInput(t *testing.T) {
	runIn := config.Input{Severity: numberIn}
	stored := normalized(t, runLine, runIn)
	if serve := normalized(t, runLine, config.Input{}); serve.Fields["severity"] == stored.Fields["severity"] {
		t.Fatalf("the inputs build the same severity %v; the test needs a line they differ on", serve.Fields["severity"])
	}
	dir := t.TempDir()
	e := openFiles(t, dir, nil)
	e.RememberRun(testRun, runIn, testDay)
	addSync(t, e, withSeq(stored, 1))
	if got := shownSeverity(t, e); got != stored.Fields["severity"] {
		t.Errorf("in the session: severity %v, want the run's %v", got, stored.Fields["severity"])
	}
	e.Close()
	e = openFiles(t, dir, nil)
	defer e.Close()
	if got := shownSeverity(t, e); got != stored.Fields["severity"] {
		t.Errorf("after a reopen: severity %v, want the run's %v", got, stored.Fields["severity"])
	}
}

// TestRunInputsInMemory: a memory engine remembers runs for its session.
func TestRunInputsInMemory(t *testing.T) {
	e, err := OpenMemory(config.Input{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	runIn := config.Input{Severity: numberIn}
	e.RememberRun(testRun, runIn, testDay)
	if got := e.InputFor([]byte(runLine)); got != runIn {
		t.Errorf("InputFor = %+v, want the run's %+v", got, runIn)
	}
	if got := e.InputFor([]byte(`{"message":"no run"}`)); got != (config.Input{}) {
		t.Errorf("a line naming no run: InputFor = %+v, want serve's", got)
	}
}

// TestRunInputsExpire: a run not seen for longer than the archives are kept
// is forgotten when the day's archiving runs, and stays forgotten.
func TestRunInputsExpire(t *testing.T) {
	dir := t.TempDir()
	e := openFiles(t, dir, nil)
	runIn := config.Input{Severity: numberIn}
	e.RememberRun(testRun, runIn, testDay)
	e.RememberRun("20261123T100000Z-cd34", runIn, testDay+4)
	e.Archive(testDay + 4) // keeps days from testDay+1
	if got := e.InputFor([]byte(runLine)); got != (config.Input{}) {
		t.Errorf("an expired run: InputFor = %+v, want serve's", got)
	}
	e.Close()
	e = openFiles(t, dir, nil)
	defer e.Close()
	if got := e.InputFor([]byte(runLine)); got != (config.Input{}) {
		t.Errorf("after a reopen, an expired run: InputFor = %+v, want serve's", got)
	}
	if got := e.InputFor([]byte(`{"loghorn.run.id":"20261123T100000Z-cd34"}`)); got != runIn {
		t.Errorf("after a reopen, a kept run: InputFor = %+v, want %+v", got, runIn)
	}
}

func TestRunIDOf(t *testing.T) {
	for raw, want := range map[string]string{
		`{"loghorn.run.id":"r1","m":1}`:       "r1",
		`{"a":1, "loghorn.run.id" : "r2"}`:    "r2",
		`{"m":"x \"loghorn.run.id\":\"no\""}`: "",
		`{"loghorn.run.id":"a\"b"}`:           "",
		`{"loghorn.run.id":7}`:                "",
		`plain text loghorn.run.id`:           "",
		`{"loghorn.run.id":"r3"`:              "r3",
		`{"loghorn.run.id":"unterminated`:     "",
	} {
		if got := runIDOf([]byte(raw)); got != want {
			t.Errorf("runIDOf(%s) = %q, want %q", raw, got, want)
		}
	}
}
