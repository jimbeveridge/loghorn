package duckstore

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/favorites"
	"github.com/jimbeveridge/loghorn/internal/query"
	"github.com/jimbeveridge/loghorn/internal/record"
	"github.com/jimbeveridge/loghorn/internal/schema"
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

// BenchmarkPresenceFilters: the two presence filters the built-in
// favorites use ("Server · HTTP", "Client · DB") over 3 days of 300,000
// generated spans each, the two closed days archived to Parquet and today
// in the DuckDB file, through all_records. Each op is the filter's count
// and its first 100 rows by _time; p50-ms is the median op.
func BenchmarkPresenceFilters(b *testing.B) {
	e := presenceEngine(b)
	defer e.Close()
	for _, c := range []struct{ name, where string }{
		{"server-http", `"span.kind" = 'server' AND attributes->>'http.request.method' IS NOT NULL`},
		{"client-db", `"span.kind" = 'client' AND attributes->>'db.system.name' IS NOT NULL`},
	} {
		b.Run(c.name, func(b *testing.B) {
			var took []time.Duration
			for range b.N {
				start := time.Now()
				var n int
				if err := e.DB().QueryRow("SELECT count(*) FROM all_records WHERE " + c.where).Scan(&n); err != nil {
					b.Fatal(err)
				}
				if n != perDay {
					b.Fatalf("%d rows, want %d", n, perDay)
				}
				rows, err := e.DB().Query("SELECT * FROM all_records WHERE " + c.where + " ORDER BY _time LIMIT 100")
				if err != nil {
					b.Fatal(err)
				}
				k := 0
				for rows.Next() {
					k++
				}
				rows.Close()
				if k != 100 {
					b.Fatalf("%d first rows", k)
				}
				took = append(took, time.Since(start))
			}
			slices.Sort(took)
			p50 := took[len(took)/2]
			b.ReportMetric(float64(p50.Microseconds())/1000, "p50-ms")
			if testing.Verbose() {
				fmt.Printf("%s: p50 %v over %d\n", c.name, p50, len(took))
			}
		})
	}
}

// perDay is the number of spans presenceEngine generates per day.
const perDay = 300_000

// presenceEngine is an engine holding 3 days of perDay generated spans of
// shop-api, the two closed days archived to Parquet and today in the DuckDB
// file. A third each are server spans with an HTTP method, client spans with
// a database system, and internal spans; attributes of a realistic size.
// Every span holds a constant service name and one of two host names, so
// the samples fill reads its constant check.
func presenceEngine(b *testing.B) *Engine {
	b.Helper()
	e, err := OpenFiles(config.Input{}, nil, FileOptions{Dir: b.TempDir(), KeepDays: 7})
	if err != nil {
		b.Fatal(err)
	}
	today := int(time.Now().Unix() / 86400)
	gen := `SELECT (? << 32) + i, make_timestamp_ns((CAST(? AS BIGINT) * 86400 + i // 4) * 1000000000), false, 'otel', 'shop-api',
		'shop-api', NULL, 'i-1', 'dev', 4242, 'app',
		printf('%032x', i), printf('%016x', i), NULL,
		['server', 'client', 'internal'][i % 3 + 1],
		'INFO', 'op ' || (i % 50), (i % 997) / 10.0,
		CAST(CASE i % 3
			WHEN 0 THEN '{"otel.resource.service.name":"shop-api","otel.resource.host.name":"h' || (i % 2) || '","http.request.method":"GET","http.route":"/items/{id}","http.response.status_code":200,"url.path":"/items/' || i || '","server.address":"localhost","user_agent.original":"Mozilla/5.0","name":"GET /items/{id}","kind":"server"}'
			WHEN 1 THEN '{"otel.resource.service.name":"shop-api","otel.resource.host.name":"h' || (i % 2) || '","db.system.name":"postgresql","db.query.text":"SELECT * FROM items WHERE id = $1","db.namespace":"shop","db.operation.name":"SELECT","server.address":"db","name":"SELECT items","kind":"client"}'
			ELSE '{"otel.resource.service.name":"shop-api","otel.resource.host.name":"h' || (i % 2) || '","job":"sweep","name":"sweep ' || (i % 7) || '","kind":"internal"}' END AS JSON),
		encode('{"span_id":"' || printf('%016x', i) || '"}'),
		CAST(timezone('UTC', CAST(make_timestamp_ns((CAST(? AS BIGINT) * 86400 + i // 4) * 1000000000) AS TIMESTAMP)) AS TIMESTAMPTZ)
		FROM range(` + itoa(perDay) + `) t(i)`
	e.wmu.Lock()
	for d := today - 2; d <= today; d++ {
		if err := e.exec("INSERT INTO "+e.dest.ref()+" ("+columnList()+") "+gen, d, d, d); err != nil {
			e.wmu.Unlock()
			b.Fatal(err)
		}
	}
	e.wmu.Unlock()
	if err := e.Archive(today); err != nil {
		b.Fatal(err)
	}
	if len(e.arch.files) != 2 {
		b.Fatalf("%d archives, want 2", len(e.arch.files))
	}
	return e
}

// BenchmarkFavoriteCounts: query.Counts with every span built-in's spec
// over presenceEngine's spans, the one statement the favorites list sends.
// p50-ms is the median op; it must stay at or under 500 ms.
func BenchmarkFavoriteCounts(b *testing.B) {
	e := presenceEngine(b)
	defer e.Close()
	tl, err := e.Tallies(record.SourceOtel, "*")
	if err != nil {
		b.Fatal(err)
	}
	sch := schema.FromTallies(record.SourceOtel, tl)
	var specs []query.CountSpec
	var names []string
	for _, bi := range favorites.Builtins() {
		if bi.Query.Source == record.SourceOtel {
			specs = append(specs, query.CountSpec{App: "shop-api", Filters: bi.Query.Filters, Search: bi.Query.Search})
			names = append(names, bi.ID)
		}
	}
	ctx := context.Background()
	var took []time.Duration
	b.ResetTimer()
	for range b.N {
		start := time.Now()
		got, err := query.Counts(ctx, e, sch, record.SourceOtel, specs, time.Time{}, time.Time{}, nil)
		if err != nil {
			b.Fatal(err)
		}
		took = append(took, time.Since(start))
		for i, c := range got {
			if c.Err != "" {
				b.Fatalf("%s: %s", names[i], c.Err)
			}
		}
		if got[0].N != perDay { // kind_server: a third of 3 days
			b.Fatalf("kind_server = %d, want %d", got[0].N, perDay)
		}
	}
	slices.Sort(took)
	p50 := took[len(took)/2]
	b.ReportMetric(float64(p50.Microseconds())/1000, "p50-ms")
	if testing.Verbose() {
		fmt.Printf("favorite counts (%d specs): p50 %v over %d\n", len(specs), p50, len(took))
	}
}

// benchSamples runs a samples query with no columns over presenceEngine's
// 3 days, so the table's columns are tallied from the whole result, and
// reports the median as p50-ms.
func benchSamples(b *testing.B, search string) {
	e := presenceEngine(b)
	defer e.Close()
	q := query.Query{App: "*", Source: record.SourceOtel, Search: search, Range: query.Range{}}
	now := time.Now()
	ctx := context.Background()
	// presenceEngine's INSERT writes no tallies, so the schema is built from
	// a first run's field counts; with no fields, fill would pick nothing.
	first, err := query.RunSQL(ctx, e, schema.Schema{Source: record.SourceOtel}, q, now, nil)
	if err != nil {
		b.Fatal(err)
	}
	tl := map[string]schema.Tally{}
	for p, n := range first.FieldCounts {
		tl[p] = schema.Tally{Count: n, Kinds: schema.Classify("x")}
	}
	sch := schema.FromTallies(record.SourceOtel, tl)
	var took []time.Duration
	b.ResetTimer()
	for range b.N {
		start := time.Now()
		res, err := query.RunSQL(ctx, e, sch, q, now, nil)
		if err != nil {
			b.Fatal(err)
		}
		took = append(took, time.Since(start))
		if res.Matched == 0 {
			b.Fatal("nothing matched")
		}
		var cols []string
		for _, c := range res.Columns {
			cols = append(cols, c.Path)
		}
		if slices.Contains(cols, "otel.resource.service.name") || !slices.Contains(cols, "otel.resource.host.name") {
			b.Fatalf("columns %v: want the constant check to drop the service name and keep the host", cols)
		}
	}
	slices.Sort(took)
	p50 := took[len(took)/2]
	b.ReportMetric(float64(p50.Microseconds())/1000, "p50-ms")
	if testing.Verbose() {
		fmt.Printf("samples search=%q: p50 %v over %d\n", search, p50, len(took))
	}
}

// BenchmarkSamplesNoColumns: a samples query with no columns over 3 days.
func BenchmarkSamplesNoColumns(b *testing.B) { benchSamples(b, "") }

// BenchmarkSearchRaw: the same with a search term ("span_id": the fixture's _raw is only a span id, so every row matches), which reads _raw.
func BenchmarkSearchRaw(b *testing.B) { benchSamples(b, "span_id") }

// writeBenchRecs is n spans on one day: a third from instances, a third
// from pids only, and a third with no identity, each with host and git
// identity, so the write path indexes every kind.
func writeBenchRecs(b *testing.B, n int) []record.Record {
	b.Helper()
	day := int(time.Date(2026, 11, 17, 0, 0, 0, 0, time.UTC).Unix() / 86400)
	recs := make([]record.Record, n)
	for i := range recs {
		var id string
		switch i % 3 {
		case 0:
			id = fmt.Sprintf(`,"otel.resource.service.instance.id":"i-%d"`, i%7)
		case 1:
			id = fmt.Sprintf(`,"otel.resource.process.pid":%d`, 100+i%5)
		}
		line := fmt.Sprintf(`{"trace_id":"%032x","span_id":"%016x","name":"op %d","kind":"server","start":"2026-11-17T17:%02d:%02d.000Z","duration_ms":%d,"otel.resource.service.name":"shop-api","otel.resource.service.namespace":"shop","otel.resource.host.name":"laptop","otel.resource.vcs.ref.head.name":"main","otel.resource.vcs.ref.head.revision":"abc"%s,"attributes":{"http.request.method":"GET","n":%d}}`,
			i, i+1, i%50, (i/60)%60, i%60, i%997, id, i)
		r, ok := record.NormalizeSpan([]byte(line))
		if !ok {
			b.Fatalf("not a span: %s", line)
		}
		r.Seq = day<<32 + i + 1
		recs[i] = r
	}
	return recs
}

// BenchmarkWrite: 100,000 spans written to a files engine in maxBatch
// batches, as the writer does.
func BenchmarkWrite(b *testing.B) {
	recs := writeBenchRecs(b, 100_000)
	for b.Loop() {
		b.StopTimer()
		e, err := OpenFiles(config.Input{}, nil, FileOptions{Dir: b.TempDir(), KeepDays: 7})
		if err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		e.wmu.Lock()
		for i := 0; i < len(recs); i += maxBatch {
			e.write(recs[i:min(i+maxBatch, len(recs))])
		}
		e.wmu.Unlock()
		b.StopTimer()
		e.Close()
		b.StartTimer()
	}
}

// BenchmarkRebuildInstances: EnsureInstances rebuilding _instances over
// 2,000,000 records on two days, yesterday's in a Parquet archive: 200
// instances, 50 pids with one session each and 20 identity-less facet sets
// (40 day groups), with host and git identity in the attributes.
func BenchmarkRebuildInstances(b *testing.B) {
	e, err := OpenFiles(config.Input{}, nil, FileOptions{Dir: b.TempDir(), KeepDays: 7})
	if err != nil {
		b.Fatal(err)
	}
	defer e.Close()
	const per = 1_000_000
	today := int(time.Now().Unix() / 86400)
	gen := `SELECT (CAST(? AS BIGINT) << 32) + i + 1, make_timestamp_ns((CAST(? AS BIGINT) * 86400) * 1000000000 + i * 86400000), false, 'otel', 'shop',
		'shop-api', 'shop', CASE WHEN i % 290 < 200 THEN 'i-' || (i % 290) END, 'dev',
		CASE WHEN i % 290 BETWEEN 200 AND 249 THEN 1000 + i % 290 END, 'app',
		printf('%032x', i), printf('%016x', i), NULL, 'server', 'INFO', 'op ' || (i % 50), (i % 997) / 10.0,
		CAST('{"otel.resource.host.name":"' || CASE WHEN i % 290 >= 250 THEN 'h-' || (i % 290 % 20) ELSE 'laptop' END ||
			'","otel.resource.vcs.ref.head.name":"main","otel.resource.vcs.ref.head.revision":"abc","http.request.method":"GET","http.route":"/items/{id}","name":"GET /items/{id}","kind":"server"}' AS JSON),
		encode('{}')
		FROM range(` + itoa(per) + `) t(i)`
	e.wmu.Lock()
	for d := today - 1; d <= today; d++ {
		if err := e.exec("INSERT INTO "+e.dest.ref()+" ("+columnList()+") "+gen, d, d); err != nil {
			e.wmu.Unlock()
			b.Fatal(err)
		}
	}
	e.wmu.Unlock()
	if err := e.Archive(today); err != nil {
		b.Fatal(err)
	}
	if len(e.arch.files) != 1 {
		b.Fatalf("%d archives, want 1", len(e.arch.files))
	}
	for b.Loop() {
		b.StopTimer()
		if _, err := e.DB().Exec("DELETE FROM loghorn_db.main._meta WHERE key = '" + instancesConfigKey + "'"); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if err := e.EnsureInstances(nil); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	var rows, n int64
	if err := e.DB().QueryRow("SELECT count(*), sum(n) FROM all_instances").Scan(&rows, &n); err != nil {
		b.Fatal(err)
	}
	if rows != 290 || n != 2*per {
		b.Fatalf("%d rows over %d records, want 290 over %d", rows, n, 2*per)
	}
}
