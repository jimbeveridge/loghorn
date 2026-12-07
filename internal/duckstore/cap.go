package duckstore

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/jimbeveridge/loghorn/internal/config"
)

// Usage is the archive's size against its limits: what /api/storage
// reports and loghorn status prints.
type Usage struct {
	Bytes, Cap int64
	KeepDays   int
	Producers  []ProducerUsage // current producer files only, most bytes first
}

// ProducerUsage is one producer's files (an app and service with a file of
// its own for some days).
type ProducerUsage struct {
	App, Service string
	Bytes        int64
	Oldest       int  // day number of its oldest file
	Capped       bool // a file of it was evicted by the cap since serve started
}

// ArchiveUsage reports the archive's bytes, its cap and keep days, and the
// producers' files (Bytes counts superseded files too, which the cap
// evicts first; Producers leaves them out). A memory engine's is zero (KeepDays 0). Reader side:
// it reads the listing under schemaMu.
func (e *Engine) ArchiveUsage() Usage {
	if e.files == nil {
		return Usage{}
	}
	e.schemaMu.RLock()
	defer e.schemaMu.RUnlock()
	u := Usage{Cap: e.files.ArchiveCap, KeepDays: e.keepDays(), Producers: []ProducerUsage{}}
	by := map[string]int{}
	for _, f := range e.arch.files {
		u.Bytes += f.bytes
		if f.producer == "" || f.superseded {
			continue
		}
		i, ok := by[f.producer]
		if !ok {
			id := e.producerName(f.producer)
			i = len(u.Producers)
			by[f.producer] = i
			u.Producers = append(u.Producers, ProducerUsage{App: id.App, Service: id.Service,
				Oldest: f.first, Capped: e.arch.capped[f.producer]})
		}
		p := &u.Producers[i]
		p.Bytes += f.bytes
		p.Oldest = min(p.Oldest, f.first)
	}
	sort.SliceStable(u.Producers, func(i, j int) bool {
		a, b := u.Producers[i], u.Producers[j]
		if a.Bytes != b.Bytes {
			return a.Bytes > b.Bytes
		}
		if a.App != b.App {
			return a.App < b.App
		}
		return a.Service < b.Service
	})
	return u
}

// producerName is the app and service of a producer key, as its files'
// kv metadata names them (loadProducerNames); a key whose name couldn't be
// read reports the key as its app. Called with schemaMu held (either way).
func (e *Engine) producerName(key string) producerID {
	if id, ok := e.arch.names[key]; ok {
		return id
	}
	return producerID{App: key}
}

// loadProducerNames reads the app and service of each producer key in the
// listing not read before, from one of its files' kv metadata. Writer side,
// schemaMu not held.
func (e *Engine) loadProducerNames() {
	found := map[string]producerID{}
	for _, f := range e.arch.files {
		if f.producer == "" || f.superseded {
			continue
		}
		if _, ok := e.arch.names[f.producer]; ok {
			continue
		}
		if _, ok := found[f.producer]; ok {
			continue
		}
		kv, err := e.archiveKV(f.path, kvProducerKey)
		if err != nil || len(kv) < 2 {
			continue
		}
		var id producerID
		if json.Unmarshal([]byte(kv[1]), &id) == nil && producerKey(id.App, id.Service) == f.producer {
			found[f.producer] = id
		}
	}
	if len(found) == 0 {
		return
	}
	e.schemaMu.Lock()
	if e.arch.names == nil {
		e.arch.names = map[string]producerID{}
	}
	for k, id := range found {
		e.arch.names[k] = id
	}
	e.schemaMu.Unlock()
}

// newest reports whether f is the newest of files: the largest last day,
// ties by the larger gen.
func newest(f archiveFile, files []archiveFile) bool {
	for _, g := range files {
		if g.last > f.last || (g.last == f.last && g.gen > f.gen) {
			return false
		}
	}
	return true
}

// capVictim is the next file the cap evicts, or false when none may go.
// Superseded files go first, oldest first. Then each producer's newest file and the newest shared file are kept. The
// producer with the most bytes in producer files that has another file loses
// its oldest (ties: the smaller producer key); with none, the oldest shared
// file goes. files is oldest first.
func capVictim(files []archiveFile) (archiveFile, bool) {
	byProducer := map[string][]archiveFile{}
	bytes := map[string]int64{}
	var shared []archiveFile
	for _, f := range files {
		if f.superseded {
			return f, true
		}
		if f.producer == "" {
			shared = append(shared, f)
			continue
		}
		byProducer[f.producer] = append(byProducer[f.producer], f)
		bytes[f.producer] += f.bytes
	}
	pick := ""
	for k, fs := range byProducer {
		if len(fs) < 2 {
			continue
		}
		if pick == "" || bytes[k] > bytes[pick] || (bytes[k] == bytes[pick] && k < pick) {
			pick = k
		}
	}
	candidates := shared
	if pick != "" {
		candidates = byProducer[pick]
	}
	for _, f := range candidates {
		if !newest(f, candidates) {
			return f, true
		}
	}
	return archiveFile{}, false
}

// enforceCap evicts whole archive files, one commit each, until the
// archive's bytes are within FileOptions.ArchiveCap (capVictim picks them).
// An evicted producer file also deletes that producer's _instances rows of its
// days (dropInstances). When nothing more may go and the archive is still over,
// it warns once. Writer side, wmu held, schemaMu not held.
func (e *Engine) enforceCap() error {
	limit := e.files.ArchiveCap
	if limit <= 0 {
		return nil
	}
	var total int64
	for _, f := range e.arch.files {
		total += f.bytes
	}
	for total > limit {
		f, ok := capVictim(e.arch.files)
		if !ok {
			e.warnKeyed("archive-cap", fmt.Sprintf("loghorn: archive is %s over its cap; raise [serve] archive-cap",
				config.FormatSize(total-limit)))
			return nil
		}
		if err := e.commit(nil, []archiveFile{f}, 0, 0); err != nil {
			return err
		}
		total -= f.bytes
		if f.superseded {
			continue // its rows weren't read
		}
		if f.producer == "" {
			e.warnKeyed(fmt.Sprintf("archive-cap shared %d", f.first),
				"loghorn: archive over its cap: dropped the shared archive of "+dayRange(f.first, f.last))
			continue
		}
		e.schemaMu.Lock()
		if e.arch.capped == nil {
			e.arch.capped = map[string]bool{}
		}
		e.arch.capped[f.producer] = true
		id, named := e.arch.names[f.producer]
		e.schemaMu.Unlock()
		if !named {
			id = producerID{App: f.producer}
		} else if err := e.dropInstances(id, f.first, f.last); err != nil {
			e.warnOnce("loghorn: DuckDB: " + firstLine(err))
		}
		for d := f.first; d <= f.last; d++ {
			e.warnKeyed(fmt.Sprintf("archive-cap %s %d", f.producer, d),
				fmt.Sprintf("loghorn: archive over its cap: dropped %s/%s %s", id.App, id.Service, dayName(d)))
		}
	}
	return nil
}

// dropInstances deletes the _instances rows of a producer whose records
// all arrived on days first..last (an evicted producer file holds every
// record of its producer on those days). A row reaching an earlier day
// stays: its earlier records may be in a shared file the cap kept. Writer side; takes schemaMu as expireTallies'
// caller does, since the views read the table.
func (e *Engine) dropInstances(id producerID, first, last int) error {
	e.schemaMu.Lock()
	defer e.schemaMu.Unlock()
	for _, p := range e.parts {
		if p.file && p.writable {
			if err := e.exec("DELETE FROM "+p.instancesRef()+
				" WHERE app_key = ? AND service IS NOT DISTINCT FROM nullif(?, '') AND first_id >= ? AND last_id < ?",
				id.App, id.Service, int64(first)<<32, int64(last+1)<<32); err != nil {
				return err
			}
		}
	}
	return nil
}

// dayRange is "first" or "first..last" as dates.
func dayRange(first, last int) string {
	if first == last {
		return dayName(first)
	}
	return dayName(first) + ".." + dayName(last)
}
