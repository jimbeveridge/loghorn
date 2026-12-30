package duckstore

import "testing"

// SetMemoryLimit, for migrate_v7_test.go (outside the package because
// duckstoretest imports it), lowers DuckDB's memory limit. The threads follow
// from it as they do on a machine with little memory (threadsFor).
func SetMemoryLimit(t *testing.T, limit int64) {
	old := memoryLimit
	memoryLimit = limit
	t.Cleanup(func() { memoryLimit = old })
}
