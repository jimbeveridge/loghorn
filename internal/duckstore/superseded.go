package duckstore

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// markSuperseded marks the archives whose rows a later commit already holds,
// from their names alone (gens; legacy is gen 0). Every commit leaves the
// archive with none, so one is left only by a lost commit journal or a file
// put back by hand. A file is superseded when:
//
//  1. it covers one day D and another single-day file of D has a higher gen:
//     every export of D replaces all of D's single-day files (archiveDay);
//  2. it is a shared single-day file of D and a merged file covering D has a
//     higher gen: the merge consumed it (late rows exported after the merge
//     have a higher gen than the merged file, and are current);
//  3. it is a merged file and an overlapping merged file has a higher gen.
//
// Rules 2 and 3 hold because a merge consumes every current shared file
// whose days overlap its range (mergeGroups). Producer files are never
// merged, so only rule 1 applies to them.
func markSuperseded(files []archiveFile) {
	top := map[int]int{} // the highest gen among each day's single-day files
	for _, f := range files {
		if f.first == f.last {
			if g, ok := top[f.first]; !ok || f.gen > g {
				top[f.first] = f.gen
			}
		}
	}
	for i := range files {
		f := &files[i]
		f.superseded = false
		if f.first == f.last && f.gen < top[f.first] {
			f.superseded = true
			continue
		}
		if f.producer != "" {
			continue
		}
		for _, m := range files {
			if m.first < m.last && m.producer == "" && m.gen > f.gen && m.first <= f.last && f.first <= m.last {
				f.superseded = true
				break
			}
		}
	}
}

// supersededKey, in the database file's MetaTable, lists the superseded
// archives the run index was last rebuilt without (names, one per line).
const supersededKey = "superseded_archives"

// noteSuperseded handles the superseded archives found at open: one warning,
// and when any wasn't superseded at the last open, the run index loses its
// stamp, so EnsureInstances rebuilds it from the files that are read.
// Writer side, at open (files attached, before the views).
func (e *Engine) noteSuperseded() error {
	var names []string
	for _, f := range e.arch.files {
		if f.superseded {
			names = append(names, filepath.Base(f.path))
		}
	}
	if len(names) > 0 {
		noun := "files"
		if len(names) == 1 {
			noun = "file"
		}
		e.warn(fmt.Sprintf("loghorn: archive: ignoring %d superseded %s (a lost commit journal or a hand edit), e.g. %s; they are deleted when they expire or the archive is over its cap",
			len(names), noun, names[0]))
	}
	p := e.dest
	if p == nil || !p.file {
		return nil
	}
	if err := e.exec(metaDDL(p.alias)); err != nil {
		return err
	}
	var had string
	err := e.wc.QueryRowContext(bg, "SELECT value FROM "+ident(p.alias)+".main."+MetaTable+" WHERE key = ?", supersededKey).Scan(&had)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	want := strings.Join(names, "\n")
	if want == had {
		return nil
	}
	known := strings.Split(had, "\n")
	rebuild := slices.ContainsFunc(names, func(n string) bool { return !slices.Contains(known, n) })
	if err := e.exec("BEGIN TRANSACTION"); err != nil {
		return err
	}
	if rebuild {
		err = e.unstampInstances(p.alias)
	}
	if err == nil {
		err = e.exec("INSERT INTO "+ident(p.alias)+".main."+MetaTable+" VALUES (?, ?) ON CONFLICT DO UPDATE SET value = excluded.value", supersededKey, want)
	}
	if err == nil {
		err = e.exec("COMMIT")
	}
	if err != nil {
		e.exec("ROLLBACK")
	}
	return err
}
