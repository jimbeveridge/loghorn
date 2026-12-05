package query

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/adapter"
	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/record"
)

// TestSamplesShowStoredRunID: a plain-text record's run id lives only in the
// stored attributes (its line can't carry it), and the table's rows still
// show it, each on its own row.
func TestSamplesShowStoredRunID(t *testing.T) {
	now := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	var recs []record.Record
	for i, run := range []string{"r1", "r2", "r3"} {
		r, ok := record.Normalize(adapter.New(config.Input{}).ParseLine([]byte(fmt.Sprintf("plain line %d", i))), config.Input{})
		if !ok {
			t.Fatal("plain line is not a record")
		}
		r.Seq, r.AppKey, r.Time = i+1, record.DefaultApp, now.Add(time.Duration(i-5)*time.Minute)
		r.Fields[record.RunIDField] = run
		recs = append(recs, r)
	}
	b := newBackend(t, recs)
	sch := b.schema(t, "*", record.SourceLog)
	q := Query{Source: record.SourceLog, Columns: []string{record.RunIDField}, Limit: 2}
	res, err := RunSQL(context.Background(), b, sch, q, now, time.Time{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []any
	for _, r := range res.Rows {
		got = append(got, r.Seq, r.Cells[0].V)
	}
	if want := []any{3, "r3", 2, "r2"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("rows %v, want %v", got, want)
	}
}
