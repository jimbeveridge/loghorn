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
		want := "key VARCHAR|app_key VARCHAR|env_key VARCHAR|service VARCHAR|env VARCHAR|host VARCHAR|repo VARCHAR|branch VARCHAR|commit VARCHAR|" +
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

// TestRunsEnvKey: a process whose records split between environments gives
// one loghorn.runs row per environment, and loghorn.instances shows env_key.
func TestRunsEnvKey(t *testing.T) {
	g := newRig(t)
	test, app := splitRecs(true)
	g.add(test)
	g.add(app)
	withModel(t, g, func() {
		rows, err := g.e.DB().Query(`SELECT key, env_key FROM loghorn.runs ORDER BY env_key`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var k, env string
			if err := rows.Scan(&k, &env); err != nil {
				t.Fatal(err)
			}
			got = append(got, k+" "+env)
		}
		if strings.Join(got, "|") != "I1 dev/app|I1 dev/test" {
			t.Errorf("runs rows %v", got)
		}
		if v := g.one(`SELECT string_agg(env_key, ',' ORDER BY env_key) FROM loghorn.instances`); v != "dev/app,dev/test" {
			t.Errorf("instances env_key %v", v)
		}
	})
}
