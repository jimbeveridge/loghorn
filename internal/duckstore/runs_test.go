package duckstore

import (
	"strings"
	"testing"
)

// TestRunsViewColumns: loghorn.runs has exactly RunsFields' columns, in
// order, with their SQL types, and loghorn.tables lists it.
func TestRunsViewColumns(t *testing.T) {
	g := newRig(t)
	withModel(t, g, func() {
		rows, err := g.e.DB().Query(`SELECT column_name, data_type FROM information_schema.columns
			WHERE table_catalog = 'memory' AND table_schema = 'loghorn' AND table_name = 'runs' ORDER BY ordinal_position`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var n, ty string
			if err := rows.Scan(&n, &ty); err != nil {
				t.Fatal(err)
			}
			got = append(got, n+" "+strings.Replace(ty, "TIMESTAMP WITH TIME ZONE", "TIMESTAMPTZ", 1))
		}
		want := "key VARCHAR|app_key VARCHAR|service VARCHAR|env VARCHAR|host VARCHAR|repo VARCHAR|branch VARCHAR|commit VARCHAR|" +
			"pid BIGINT|first_time TIMESTAMPTZ|last_time TIMESTAMPTZ|duration_ms DOUBLE|records BIGINT|instances BIGINT|is_test BOOLEAN|test_run VARCHAR|test_run_key VARCHAR"
		if strings.Join(got, "|") != want {
			t.Fatalf("loghorn.runs columns\n got %s\nwant %s", strings.Join(got, "|"), want)
		}
		var paths []string
		for _, f := range RunsFields {
			paths = append(paths, f.Path)
		}
		var names []string
		for _, c := range got {
			names = append(names, strings.Fields(c)[0])
		}
		if strings.Join(paths, ",") != strings.Join(names, ",") {
			t.Errorf("RunsFields %v, view columns %v", paths, names)
		}
		if n := g.one(`SELECT count(*) FROM loghorn.tables WHERE name = 'loghorn.runs'`); n != int64(1) {
			t.Errorf("loghorn.tables lists loghorn.runs %v times", n)
		}
	}, appTable(), spanTable())
}
