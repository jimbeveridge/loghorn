package duckstore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/jimbeveridge/loghorn/internal/config"
)

// RunsFile, beside the database file, keeps the input config each run's
// records were built with, so they are rebuilt (shown, and imported again
// from text) the same way after serve's config changes or a restart. A run
// is kept until it has sent nothing for longer than the archives are kept.
const RunsFile = "loghorn.runs.json"

// runIDKey is the field a run's JSON records name their run with (see
// serve's tagRecord, which puts it first).
var runIDKey = []byte(`"loghorn.run.id"`)

type runInput struct {
	Input config.Input `json:"input"`
	Day   int          `json:"day"` // the last day the run was seen
}

// runInputs is safe for concurrent use: readers rebuild records while serve
// remembers runs.
type runInputs struct {
	mu      sync.Mutex
	path    string // "": memory only
	m       map[string]runInput
	differs int // entries whose input isn't the engine's
	warned  bool
}

// loadRuns reads path's runs; a missing file is none, and an unreadable one
// is warned about and starts empty.
func (e *Engine) loadRuns(path string) {
	r := &runInputs{path: path, m: map[string]runInput{}}
	e.runs = r
	if path == "" {
		return
	}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return
	}
	if err == nil {
		err = json.Unmarshal(b, &r.m)
	}
	if err != nil {
		e.warn(fmt.Sprintf("loghorn: reading %s (%v); runs' own input settings are forgotten", RunsFile, firstLine(err)))
		r.m = map[string]runInput{}
	}
	if r.m == nil {
		r.m = map[string]runInput{}
	}
	for _, ri := range r.m {
		if ri.Input != e.in {
			r.differs++
		}
	}
}

// LoadRuns makes a memory engine use dir's RunsFile (serve's fallback when
// the database file can't open): it reads the runs, and keeps the file up
// to date with the runs remembered later.
func (e *Engine) LoadRuns(dir string) { e.loadRuns(filepath.Join(dir, RunsFile)) }

// RememberRun records that run id builds its records with in, as seen on
// day (a day number). Writes the file when that changes it.
func (e *Engine) RememberRun(id string, in config.Input, day int) {
	r := e.runs
	r.mu.Lock()
	defer r.mu.Unlock()
	old, had := r.m[id]
	if had && old.Input == in && old.Day >= day {
		return
	}
	if had && old.Input != e.in {
		r.differs--
	}
	if in != e.in {
		r.differs++
	}
	r.m[id] = runInput{Input: in, Day: max(day, old.Day)}
	e.saveRuns()
}

// expireRuns forgets runs last seen before day cutoff.
func (e *Engine) expireRuns(cutoff int) {
	r := e.runs
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(r.m)
	for id, ri := range r.m {
		if ri.Day < cutoff {
			if ri.Input != e.in {
				r.differs--
			}
			delete(r.m, id)
		}
	}
	if len(r.m) != n {
		e.saveRuns()
	}
}

// saveRuns writes the file whole, through a temporary file, with r.mu held.
// A failure is warned about once; the runs stay remembered for the session.
func (e *Engine) saveRuns() {
	r := e.runs
	if r.path == "" {
		return
	}
	b, err := json.Marshal(r.m)
	if err == nil {
		tmp := r.path + ".tmp"
		if err = os.WriteFile(tmp, b, 0o600); err == nil {
			err = os.Rename(tmp, r.path)
		}
	}
	if err != nil && !r.warned {
		r.warned = true
		e.warn(fmt.Sprintf("loghorn: writing %s (%v); after a restart, runs' records are shown with serve's input settings", filepath.Base(r.path), firstLine(err)))
	}
}

// InputFor is the input config raw's record was built with: its run's, when
// raw names a remembered run, else the engine's.
func (e *Engine) InputFor(raw []byte) config.Input {
	r := e.runs
	r.mu.Lock()
	differs := r.differs
	r.mu.Unlock()
	if differs > 0 {
		if in, ok := e.RunInput(raw); ok {
			return in
		}
	}
	return e.in
}

// RunInput is the input config of the remembered run raw names, if any.
func (e *Engine) RunInput(raw []byte) (config.Input, bool) {
	r := e.runs
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.m) == 0 {
		return config.Input{}, false
	}
	ri, ok := r.m[runIDOf(raw)]
	return ri.Input, ok
}

// runIDOf is the run id raw's first "loghorn.run.id" key names, or "". Run
// ids are plain ASCII, so a string with escapes isn't one.
func runIDOf(raw []byte) string {
	i := bytes.Index(raw, runIDKey)
	if i < 0 {
		return ""
	}
	rest := bytes.TrimLeft(raw[i+len(runIDKey):], " \t\r\n")
	if len(rest) == 0 || rest[0] != ':' {
		return ""
	}
	rest = bytes.TrimLeft(rest[1:], " \t\r\n")
	if len(rest) == 0 || rest[0] != '"' {
		return ""
	}
	end := bytes.IndexAny(rest[1:], `"\`)
	if end < 0 || rest[1+end] != '"' {
		return ""
	}
	return string(rest[1 : 1+end])
}
