package duckstore

import (
	"database/sql"
	"testing"
)

// BenchmarkDurationSQL: durationSQL over 1,000,000 single-unit integer
// strings, the shape most duration fields hold (fractional ones such as
// "0.123s" take the slower general path).
func BenchmarkDurationSQL(b *testing.B) {
	db, err := sql.Open("duckdb", "")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	// Values as a field holds them (JSON text), with every unit spelling
	// and both signs, read the way the model reads a field.
	if _, err := db.Exec(`CREATE TABLE d AS SELECT to_json(['', '+', '-'][i % 3 + 1] || (i % 100000)::VARCHAR ||
		['ns', 'us', 'µs', 'μs', 'ms', 's', 'm', 'h'][i % 8 + 1]) AS j FROM range(1000000) t(i)`); err != nil {
		b.Fatal(err)
	}
	q := "SELECT count(" + durationSQL("json_extract_string(j, '$')") + ") FROM d"
	b.ResetTimer()
	for range b.N {
		var n int
		if err := db.QueryRow(q).Scan(&n); err != nil {
			b.Fatal(err)
		}
		if n != 1000000 {
			b.Fatalf("%d values parsed, want 1000000", n)
		}
	}
}
