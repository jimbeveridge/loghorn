package duckstore

import (
	"errors"
	"slices"
)

// DefaultMergeBytes bounds a merged archive when FileOptions.MergeBytes is
// 0.
const DefaultMergeBytes = 128 << 20

// mergeBucketDays is the span of a merge bucket: files merge only within
// one bucket (day / mergeBucketDays), so a merged file never crosses one.
const mergeBucketDays = 7

func (e *Engine) mergeBytes() int64 {
	if e.files.MergeBytes > 0 {
		return e.files.MergeBytes
	}
	return DefaultMergeBytes
}

// mergeArchives merges small shared archives into one file per bucket of
// days. Candidates are the shared files (no producer) whose days have no hot
// rows and end before yesterday (yesterday's file stays alone, so late rows
// rarely land on a merged day). Within a bucket they merge oldest first while
// the running total of their bytes stays within MergeBytes; a group of one
// is left alone. Each group is one commit replacing its files with
// records-<first>_<last>.g<gen>.parquet, deduplicated and checked like an
// export; a failed group keeps its files and is tried again next time.
// Writer side, wmu held, schemaMu not held.
func (e *Engine) mergeArchives(today int) error {
	if e.files.NoMerge {
		return nil
	}
	hot, ok := e.hotDays()
	if !ok {
		return nil // which days are hot is unknown: merge nothing
	}
	buckets := map[int][]archiveFile{}
	var keys []int
	for _, f := range e.arch.files { // oldest first
		b := f.first / mergeBucketDays
		if f.producer != "" || f.last >= today-1 || f.last/mergeBucketDays != b {
			continue
		}
		isHot := false
		for d := f.first; d <= f.last && !isHot; d++ {
			isHot = hot[d]
		}
		if isHot {
			continue
		}
		if _, seen := buckets[b]; !seen {
			keys = append(keys, b)
		}
		buckets[b] = append(buckets[b], f)
	}
	slices.Sort(keys)
	var errs []error
	for _, b := range keys {
		for _, g := range mergeGroups(buckets[b], e.mergeBytes()) {
			if err := e.mergeGroup(g); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// mergeGroups splits a bucket's candidates (oldest first) into runs whose
// bytes total at most limit, dropping runs of one file.
func mergeGroups(files []archiveFile, limit int64) [][]archiveFile {
	var out [][]archiveFile
	var cur []archiveFile
	var total int64
	flush := func() {
		if len(cur) > 1 {
			out = append(out, cur)
		}
		cur, total = nil, 0
	}
	for _, f := range files {
		if len(cur) > 0 && total+f.bytes > limit {
			flush()
		}
		cur = append(cur, f)
		total += f.bytes
	}
	flush()
	return out
}

// mergeGroup replaces the shared archives g with one file of their rows.
func (e *Engine) mergeGroup(g []archiveFile) error {
	first, last := g[0].first, g[0].last
	paths := make([]string, len(g))
	for i, f := range g {
		first, last = min(first, f.first), max(last, f.last)
		paths[i] = f.path
	}
	name := archiveName(first, last, "", e.nextGen())
	return e.commit([]newFile{{name: name, src: archiveSelect(paths)}}, g, 0, 0)
}
