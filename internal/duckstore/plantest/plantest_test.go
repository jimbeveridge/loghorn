package plantest

import (
	"strings"
	"testing"
)

const tf = `(_time >= '2025-11-21 14:00:00'::TIMESTAMP_NS)`

func TestCheckPlanPasses(t *testing.T) {
	plan := `[{"name":"PROJECTION","children":[{"name":"UNION","children":[
	  {"name":"SEQ_SCAN","extra_info":{"Table":"loghorn_db.main.records","Filters":"` + tf + `"}},
	  {"name":"READ_PARQUET","extra_info":{"Filters":"` + tf + `"}},
	  {"name":"HASH_JOIN","extra_info":{"Join Type":"MARK","Conditions":"_id = #0"},"children":[
	    {"name":"READ_PARQUET","extra_info":{"Filters":"` + tf + `"}},
	    {"name":"UNION","children":[
	      {"name":"SEQ_SCAN","extra_info":{"Table":"loghorn_db.main.records","Projections":"_id"}},
	      {"name":"SEQ_SCAN","extra_info":{"Table":"memory.main.records","Projections":"_id"}}]}]}]}]}]`
	got, problems := checkPlan(plan, "_time")
	if len(problems) != 0 {
		t.Fatalf("problems: %v", problems)
	}
	if got != (Scans{Tables: 1, Parquet: 2}) {
		t.Errorf("scans = %+v", got)
	}
}

func TestCheckPlanCastFilterFails(t *testing.T) {
	plan := `[{"name":"FILTER","extra_info":{"Expression":"(CAST(timezone('UTC', _time) AS TIMESTAMP WITH TIME ZONE) >= '2025-11-21')"},"children":[
	  {"name":"UNION","children":[
	    {"name":"SEQ_SCAN","extra_info":{"Table":"loghorn_db.main.records"}},
	    {"name":"READ_PARQUET","extra_info":{}}]}]}]`
	_, problems := checkPlan(plan, "_time")
	if len(problems) != 2 {
		t.Fatalf("problems = %v, want 2", problems)
	}
	if !strings.Contains(problems[0], "SEQ_SCAN") || !strings.Contains(problems[0], "loghorn_db.main.records") || !strings.Contains(problems[1], "READ_PARQUET") {
		t.Errorf("problems do not name the scans: %v", problems)
	}
}

func TestCheckPlanCastInScanFails(t *testing.T) {
	plan := `[{"name":"SEQ_SCAN","extra_info":{"Table":"loghorn_db.main.records","Filters":"(CAST(timezone('UTC', _time) AS TIMESTAMP WITH TIME ZONE) >= '2025-11-21')"}}]`
	if _, problems := checkPlan(plan, "_time"); len(problems) != 1 {
		t.Errorf("problems = %v, want 1", problems)
	}
}

func TestCheckPlanFiltersAsList(t *testing.T) {
	list := `[{"name":"SEQ_SCAN","extra_info":{"Table":"records","Filters":["` + tf + `","other = 1"]}}]`
	if got, problems := checkPlan(list, "_time"); len(problems) != 0 || got.Tables != 1 {
		t.Errorf("list: %+v %v", got, problems)
	}
	str := `[{"name":"READ_PARQUET","extra_info":{"Filters":"a = 1\noptional: (_time <= '2025-11-22'::TIMESTAMP_NS)"}}]`
	if got, problems := checkPlan(str, "_time"); len(problems) != 0 || got.Parquet != 1 {
		t.Errorf("string: %+v %v", got, problems)
	}
}

func TestCheckPlanOtherTables(t *testing.T) {
	plan := `[{"name":"SEQ_SCAN","extra_info":{"Table":"loghorn_db.main._instances"}}]`
	got, problems := checkPlan(plan, "_time")
	if len(problems) != 0 || got != (Scans{}) {
		t.Errorf("got %+v %v", got, problems)
	}
}

// hotCTE is a plan whose hot ids DuckDB lifted into CTE 7, read by a probe
// and by use (a CTE_SCAN in place of the probe's or a plain read).
func hotCTE(use string) string {
	return `[{"name":"CTE","extra_info":{"CTE Name":"__common_subplan_1","Table Index":"7"},"children":[
	  {"name":"UNION","children":[
	    {"name":"SEQ_SCAN","extra_info":{"Table":"memory.main.records","Projections":"_id"}},
	    {"name":"SEQ_SCAN","extra_info":{"Table":"loghorn_db.main.records","Projections":"_id"}}]},
	  {"name":"UNION","children":[
	    {"name":"HASH_JOIN","extra_info":{"Join Type":"MARK","Conditions":"_id = #0"},"children":[
	      {"name":"READ_PARQUET","extra_info":{"Filters":"` + tf + `"}},
	      {"name":"CTE_SCAN","extra_info":{"CTE Index":"7"}}]},
	    ` + use + `]}]}]`
}

// TestCheckPlanHotIDsCTE: a CTE read only in hot-ids probes is skipped like
// an inline probe; one read anywhere else is checked.
func TestCheckPlanHotIDsCTE(t *testing.T) {
	probe := `{"name":"HASH_JOIN","extra_info":{"Join Type":"MARK","Conditions":"_id = #0"},"children":[
	  {"name":"READ_PARQUET","extra_info":{"Filters":"` + tf + `"}},
	  {"name":"PROJECTION","children":[{"name":"CTE_SCAN","extra_info":{"CTE Index":"7"}}]}]}`
	got, problems := checkPlan(hotCTE(probe), "_time")
	if len(problems) != 0 || got != (Scans{Parquet: 2}) {
		t.Errorf("probes only: %+v %v", got, problems)
	}
	plain := `{"name":"PROJECTION","children":[{"name":"CTE_SCAN","extra_info":{"CTE Index":"7"}}]}`
	got, problems = checkPlan(hotCTE(plain), "_time")
	if len(problems) != 2 || got != (Scans{Tables: 2, Parquet: 1}) {
		t.Errorf("read elsewhere: %+v %v, want both table scans flagged", got, problems)
	}
}
