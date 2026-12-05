package store

import "github.com/jimbeveridge/loghorn/internal/duckstore"

// ArchiveUsage reports the Parquet archive's bytes against its cap and keep
// days (duckstore.Engine.ArchiveUsage); false for a store with no files
// (memory only).
func (s *Store) ArchiveUsage() (duckstore.Usage, bool) {
	u := s.e.ArchiveUsage()
	return u, u.KeepDays > 0
}
