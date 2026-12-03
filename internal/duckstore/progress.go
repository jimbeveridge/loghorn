package duckstore

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// MigratingFile, in the data folder, says a migration is running, for
// clients that find no socket. It is removed when the migration ends,
// whether it succeeded or failed.
const MigratingFile = "loghorn.migrating"

// MigrationStatus is MigratingFile's content: Done of Total files are
// migrated, and File (a name, not a path) is the one being migrated.
type MigrationStatus struct {
	PID     int       `json:"pid"`
	Done    int       `json:"done"`
	Total   int       `json:"total"`
	File    string    `json:"file"`
	Updated time.Time `json:"updated"`
}

// staleMigrating is how old a MigratingFile may be before it counts as a
// crashed migration's leftover. A running migration rewrites it at each file
// and each liveEvery records.
const staleMigrating = 2 * time.Minute

// ReadMigrating reads dir's MigratingFile. ok is false when it is absent,
// unreadable, or not updated in the last two minutes.
func ReadMigrating(dir string, now time.Time) (MigrationStatus, bool) {
	var st MigrationStatus
	b, err := os.ReadFile(filepath.Join(dir, MigratingFile))
	if err != nil || json.Unmarshal(b, &st) != nil {
		return MigrationStatus{}, false
	}
	if now.Sub(st.Updated) > staleMigrating {
		return MigrationStatus{}, false
	}
	return st, true
}

// liveEvery is how many records pass between redraws of the live counter
// (and rewrites of MigratingFile). Never per record: that would slow the
// migration.
var liveEvery = 100_000

// progress reports a migration: lines to w and the status to MigratingFile.
type progress struct {
	w     io.Writer // nil: silent
	live  bool
	dir   string
	now   func() time.Time
	total int // files

	// The file being migrated.
	i      int // 1-based
	name   string
	head   string // "loghorn:   i/n name…" plus its record count
	start  time.Time
	done   int // records written
	shown  int // done / liveEvery at the last redraw
}

func (p *progress) printf(format string, args ...any) {
	if p.w != nil {
		fmt.Fprintf(p.w, format, args...)
	}
}

func (p *progress) header(target int) {
	p.printf("loghorn: upgrading stored records to schema %d (one time)\n", target)
}

// begin starts file i (1-based); records, when not negative, is its record
// count from metadata.
func (p *progress) begin(i int, path string, records int64) {
	p.i, p.name, p.start, p.done, p.shown = i, filepath.Base(path), p.now(), 0, 0
	p.head = fmt.Sprintf("loghorn:   %d/%d %s", i, p.total, p.name)
	if records >= 0 {
		p.head += fmt.Sprintf(" (%s records)", thousands(records))
	}
	p.head += "…"
	if p.live {
		p.printf("%s", p.head)
	}
	p.status()
}

// add counts n more records written, redrawing the live counter and
// rewriting MigratingFile once per liveEvery records.
func (p *progress) add(n int) {
	p.done += n
	k := p.done / liveEvery
	if k == p.shown {
		return
	}
	p.shown = k
	if p.live {
		p.printf("\r%s %s records\x1b[K", p.head, thousands(int64(p.done)))
	}
	p.status()
}

// end finishes the file.
func (p *progress) end() {
	d := fmtDuration(p.now().Sub(p.start))
	if p.live {
		p.printf("\r%s done in %s\x1b[K\n", p.head, d)
	} else {
		p.printf("%s done in %s\n", p.head, d)
	}
}

// status writes MigratingFile (a temporary file, then a rename, so a
// reader never sees half of it). It is advisory: a failure to write it
// doesn't stop the migration.
func (p *progress) status() {
	st := MigrationStatus{PID: os.Getpid(), Done: p.i - 1, Total: p.total, File: p.name, Updated: p.now()}
	b, err := json.Marshal(st)
	if err != nil {
		return
	}
	path := filepath.Join(p.dir, MigratingFile)
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) != nil {
		os.Remove(tmp)
		return
	}
	if os.Rename(tmp, path) != nil {
		os.Remove(tmp)
	}
}

// clear removes MigratingFile.
func (p *progress) clear() {
	os.Remove(filepath.Join(p.dir, MigratingFile))
	os.Remove(filepath.Join(p.dir, MigratingFile+".tmp"))
}

// thousands formats n with commas: 182,340.
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := len(s) > 0 && s[0] == '-'
	if neg {
		s = s[1:]
	}
	var out []byte
	for i := range len(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

// fmtDuration rounds d for a progress line: 12ms, 6.1s, 2m3.4s.
func fmtDuration(d time.Duration) string {
	if d < time.Second {
		return d.Round(time.Millisecond).String()
	}
	return d.Round(100 * time.Millisecond).String()
}
