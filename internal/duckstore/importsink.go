package duckstore

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jimbeveridge/loghorn/internal/record"
)

// ImportDir is the folder, in the data folder, of the import sink's scratch
// files: import-<n>.duckdb, each attached as import_<n>.
const ImportDir = "duckdb-import"

// importBatchBytes is the _raw a scratch part takes before the sink starts
// another (256 MiB). A variable so tests can lower it.
var importBatchBytes int64 = 256 << 20

// importPart is one scratch file of the import sink and its records table.
// closed: the sink writes no more to it (rotate); it waits to be published.
type importPart struct {
	p        *part
	n        int
	path     string
	rawBytes int64
	closed   bool
	// published: its side tables are in the database file (publishImport
	// step 3), so it is never published again. Set by the publish.
	published bool
}

// ImportSink writes import requests into scratch DuckDB files attached
// beside the database file, on a connection of its own, so an import never
// waits for the live writer nor holds it up. Its rows are read through the
// views at once; they are not hot (hotIDs), so no archive is read with the
// hot filter for them.
//
// Lock order: mu, then Engine.impMu, then wmu, then schemaMu. Nothing takes
// mu while holding any of those. Everything below is guarded by mu.
type ImportSink struct {
	e       *Engine
	mu      sync.Mutex
	c       *sql.Conn
	ix      *indexer
	open    *importPart   // the part being written, or nil
	pending []*importPart // closed parts not yet published
	running int           // requests begun (Import) and not Done
	closed  bool          // closeImports ran: no more requests
	idle    *time.Timer   // publishes the open part once requests stop (idlePublish)
	warned  map[string]bool
	// publishing: a background publisher (publishPending) runs; pubWG
	// counts it, for closeImports to wait on.
	publishing bool
	pubWG      sync.WaitGroup
}

// errStopping is what a request gets once the sink is closed.
var errStopping = errors.New("import: serve is stopping")

// Import gives the engine's import sink, making it on first use, and counts
// a request begun: the caller calls Done when the request ends. It fails for
// an engine without the database file, and once the sink is closed.
func (e *Engine) Import() (*ImportSink, error) {
	if e.files == nil {
		return nil, errors.New("duckdb: an import needs the database file")
	}
	e.impMu.Lock()
	k := e.imp
	if k == nil {
		c, err := e.db.Conn(bg)
		if err != nil {
			e.impMu.Unlock()
			return nil, fmt.Errorf("duckdb: %w", err)
		}
		k = &ImportSink{e: e, c: c, warned: map[string]bool{}}
		k.ix = newIndexer(
			func(pk pidKey) (pidSession, bool) { return e.loadSessionOn(k.c, k.warnf, pk) },
			func(pk procKey) bool { return e.loadTestOn(k.c, k.warnf, pk) })
		e.wmu.Lock()
		k.ix.runAttrs = e.ix.runAttrs
		e.wmu.Unlock()
		e.imp = k
	}
	e.impMu.Unlock()
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed {
		return nil, errStopping
	}
	k.running++
	if k.idle != nil {
		k.idle.Stop()
	}
	return k, nil
}

// Done ends a request Import began. Once none is under way, the open part
// is published after Engine.importIdle (idlePublish), unless another
// request begins first.
func (k *ImportSink) Done() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.running--
	if k.running == 0 && !k.closed {
		if k.idle != nil {
			k.idle.Stop()
		}
		k.idle = time.AfterFunc(k.e.importIdle, k.idlePublish)
	}
}

// idlePublish closes the open part and publishes the pending ones, when no
// request is under way.
func (k *ImportSink) idlePublish() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed || k.running > 0 {
		return
	}
	k.rotate()
	k.kick()
}

// warnf warns msg through the engine's warn, once per first line. Sink
// side, with mu held: Engine.warned is the writer's.
func (k *ImportSink) warnf(msg string) {
	key := firstLine(errors.New(msg))
	if k.warned[key] {
		return
	}
	k.warned[key] = true
	k.e.warn(msg)
}

// Write stores recs in the open scratch part (opening one if none is), with
// their tallies and _instances rows; they are readable when it returns. A
// record refused for its own data is skipped and counted in refused. When
// the part itself fails (a probe after a refused record fails too), Write
// returns the error: the file is at fault. It never touches the database
// file or the in-memory tables, nor fails the live writer.
func (k *ImportSink) Write(recs []record.Record) (refused int, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed {
		return 0, errStopping
	}
	if len(recs) == 0 {
		return 0, nil
	}
	var raw int64
	for _, r := range recs {
		raw += int64(len(r.Raw))
	}
	// A part already holding rows that this write would take past the batch
	// bound is closed first, so a part holds at most about one batch.
	if k.open != nil && k.open.rawBytes > 0 && k.open.rawBytes+raw > importBatchBytes {
		k.rotate()
	}
	if k.open == nil {
		if err := k.openPart(); err != nil {
			return 0, err
		}
	}
	ip := k.open
	e := k.e
	err = k.writeLocked(ip, recs, &refused)
	k.ownerOnly(ip)
	ip.rawBytes += raw
	e.version.Add(1)
	if err != nil {
		return refused, err
	}
	if ip.rawBytes >= importBatchBytes {
		k.rotate()
	}
	return refused, nil
}

// writeLocked writes recs to ip in one transaction, or else one record at a
// time, holding schemaMu for reading so the views it reads (the indexer's
// loads) and the part stay in place.
func (k *ImportSink) writeLocked(ip *importPart, recs []record.Record, refused *int) error {
	e := k.e
	e.schemaMu.RLock()
	defer e.schemaMu.RUnlock()
	if e.writeTx(k.c, k.ix, ip.p, recs) == nil {
		return nil
	}
	var first error
	for i := range recs {
		err := e.writeTx(k.c, k.ix, ip.p, recs[i:i+1])
		if err == nil {
			continue
		}
		if perr := e.probe(k.c, ip.p); perr != nil {
			return fmt.Errorf("duckdb: import into %s: %s", ip.path, firstLine(perr))
		}
		*refused++
		if first == nil {
			first = err
		}
	}
	if first != nil {
		k.warnf(fmt.Sprintf("loghorn: DuckDB refused imported record(s) it could not store (%v); they are skipped, and later records refused this way are skipped without another warning", firstLine(first)))
	}
	return nil
}

// rotate closes the open part: it takes no more writes and is published in
// the background (kick). With mu held.
func (k *ImportSink) rotate() {
	if k.open == nil {
		return
	}
	k.open.closed = true
	k.pending = append(k.pending, k.open)
	k.open = nil
	k.kick()
}

// kick starts the background publisher, unless one runs, none is pending or
// the sink is closed (closeImports then publishes itself). With mu held.
func (k *ImportSink) kick() {
	if k.closed || k.publishing || len(k.pending) == 0 {
		return
	}
	k.publishing = true
	k.pubWG.Add(1)
	go func() {
		defer k.pubWG.Done()
		k.drain()
		k.mu.Lock()
		k.publishing = false
		k.mu.Unlock()
	}()
}

// drain publishes the pending parts one at a time, oldest first, taking mu
// only to pick the next one (never while the publish holds wmu). It stops
// at a part left pending: a failed publish (warned once) or one put off
// (publishImport step 0); the next trigger tries it again.
func (k *ImportSink) drain() {
	for {
		k.mu.Lock()
		if len(k.pending) == 0 {
			k.mu.Unlock()
			return
		}
		ip := k.pending[0]
		k.mu.Unlock()
		err := k.e.publishImport(ip)
		k.mu.Lock()
		// A part the stopImportAfter hook stopped is left as a crash leaves
		// it, for the next open.
		done := ip.published || errors.Is(err, errStopped)
		if done {
			k.pending = slices.DeleteFunc(k.pending, func(x *importPart) bool { return x == ip })
		}
		if err != nil && !errors.Is(err, errStopped) {
			k.warnf(fmt.Sprintf("loghorn: DuckDB: publishing import %s failed (%s); it stays in %s/ and is tried again later", filepath.Base(ip.path), firstLine(err), ImportDir))
		}
		k.mu.Unlock()
		if !done {
			return
		}
	}
}

// openPart makes and attaches the next scratch file, creates its tables on
// the sink's connection, and adds it to the engine's parts and views. With
// mu held.
func (k *ImportSink) openPart() error {
	e := k.e
	dir := filepath.Join(e.files.Dir, ImportDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("duckdb: import: %w", err)
	}
	n, err := e.nextImportN(dir)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "import-"+strconv.Itoa(n)+".duckdb")
	p := &part{alias: "import_" + strconv.Itoa(n), imported: true}
	if err := execOn(k.c, "ATTACH "+lit(path)+" AS "+ident(p.alias)); err != nil {
		return fmt.Errorf("duckdb: import: %s: %s", path, firstLine(err))
	}
	os.Chmod(path, 0o600)
	for _, ddl := range []string{tableDDL(p.ref()), fieldsDDL(p.fieldsRef()), instancesDDL(p.instancesRef())} {
		if err := execOn(k.c, ddl); err != nil {
			execOn(k.c, "DETACH "+ident(p.alias))
			return fmt.Errorf("duckdb: import: %s: %s", path, firstLine(err))
		}
	}
	e.wmu.Lock()
	e.schemaMu.Lock()
	e.parts = append(e.parts, p)
	err = e.rebuildViews()
	if err != nil {
		e.parts = e.parts[:len(e.parts)-1]
		e.rebuildViews()
	}
	e.version.Add(1)
	e.schemaMu.Unlock()
	e.wmu.Unlock()
	if err != nil {
		execOn(k.c, "DETACH "+ident(p.alias))
		return fmt.Errorf("duckdb: import: %s", firstLine(err))
	}
	k.open = &importPart{p: p, n: n, path: path}
	return nil
}

// nextImportN gives out the next scratch number: one more than the largest
// in dir (a file or its write-ahead log) and every one given out this run.
func (e *Engine) nextImportN(dir string) (int, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0, fmt.Errorf("duckdb: import: %w", err)
	}
	e.impMu.Lock()
	defer e.impMu.Unlock()
	n := e.impNext
	for _, de := range ents {
		if m, ok := importN(de.Name()); ok {
			n = max(n, m+1)
		}
	}
	n = max(n, 1)
	e.impNext = n + 1
	return n, nil
}

// importN is the n of a scratch file's name, import-<n>.duckdb, or of a
// file DuckDB keeps beside it (import-<n>.duckdb.wal).
func importN(name string) (int, bool) {
	rest, ok := strings.CutPrefix(name, "import-")
	if !ok {
		return 0, false
	}
	i := strings.Index(rest, ".duckdb")
	if i <= 0 {
		return 0, false
	}
	n, err := strconv.Atoi(rest[:i])
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// ownerOnly makes ip's write-ahead log 0600 like the file (see
// Engine.ownerOnly).
func (k *ImportSink) ownerOnly(ip *importPart) {
	wal := ip.path + ".wal"
	if fi, err := os.Stat(wal); err == nil && fi.Mode().Perm() != 0o600 {
		os.Chmod(wal, 0o600)
	}
}

// closeConn closes the sink's connection, at the engine's close.
func (k *ImportSink) closeConn() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.closed = true
	if k.c != nil {
		k.c.Close()
		k.c = nil
	}
}
