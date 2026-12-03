package duckstore

import "github.com/jimbeveridge/loghorn/internal/record"

// renormalizeV1 takes version 1 rows to version 2: each row's _raw is
// normalized again (Rebuild), which fills the promoted columns and drops
// the stream, while _id, _time, _time_inherited, _source and the run id
// (runIDSQL) are kept and _service becomes _app_key. A row whose _raw no longer normalizes, or
// normalizes as another source, is kept with those values and empty
// attributes. It reads in batches of migrateBatch, by _id.
func renormalizeV1(e *Engine, oldRows string, put func([]record.Record) error) error {
	return e.rowBatches(oldRows, "_service", put)
}
