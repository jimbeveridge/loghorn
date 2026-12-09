package query

import (
	"context"
	"time"

	"github.com/jimbeveridge/loghorn/internal/schema"
)

// Edges is RunSQL for the SQL export: it resolves only what the generated
// SQL freezes, the range and the graph's or heatmap's bucket and band edges,
// and reads none of the rows. A table or samples query sends no statement; a
// graph or heatmap sends one bounds statement, the same RunSQL's sends, so
// ToSQL(q, s, &edges) equals ToSQL(q, s, &run). No count statement.
func Edges(ctx context.Context, b Backend, s schema.Schema, q Query, now time.Time) (Result, error) {
	x, res, err := newSQLRun(ctx, b, s, q, now)
	if err != nil {
		return Result{}, err
	}
	switch res.View {
	case "graph":
		g := &Graph{Starts: []time.Time{}, Series: []Series{}}
		first, last, n, err := x.timeBounds("_time IS NOT NULL")
		if err != nil {
			return Result{}, err
		}
		starts, size, name, _, err := axis(first, last, n > 0, q.Bucket, res.From, x.to, time.Local)
		if err != nil {
			return Result{}, err
		}
		g.Starts, g.Bucket, g.BucketSeconds = starts, name, size.Seconds()
		res.Graph = g
		res.Columns, res.Rows = []Column{}, []Row{}
	case "heatmap":
		_, lo, hi, first, last, n, err := x.heatBounds()
		if err != nil {
			return Result{}, err
		}
		starts, size, name, _, err := axis(first, last, n > 0, q.Bucket, res.From, x.to, time.Local)
		if err != nil {
			return Result{}, err
		}
		res.Heatmap = &Heatmap{Bucket: name, BucketSeconds: size.Seconds(), Starts: starts, Bands: bands(lo, hi)}
		res.Columns, res.Rows = []Column{}, []Row{}
	case "table":
	default:
		res.Columns = make([]Column, len(q.Columns))
		for i, p := range q.Columns {
			res.Columns[i] = Column{Path: p}
		}
	}
	return res, nil
}
