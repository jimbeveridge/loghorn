package query

import (
	"strings"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/record"
	"github.com/jimbeveridge/loghorn/internal/schema"
)

func focusInstanceRows() []InstanceRow {
	return []InstanceRow{{Kind: record.IndexInstance, Key: "I1", App: "shop", Host: sp("laptop"), First: hm(10, 0), Last: hm(10, 5), FirstID: 1, LastID: 2, N: 2},
		{Kind: record.IndexGroup, Key: "group:x", App: "shop", Host: sp("laptop"), Day: intp(0), First: hm(10, 0), Last: hm(10, 5), FirstID: 3, LastID: 4, N: 2}}
}

func intp(n int) *int { return &n }

// TestToSQLFocus: a resolved focus adds its comment line and condition; no
// Resolved gives the SQL as before.
func TestToSQLFocus(t *testing.T) {
	q := Query{App: "shop", Range: Range{From: "all"}}
	plain, err := ToSQL(q, duckLogSchema, &Result{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain, "-- focus:") || strings.Contains(plain, "BETWEEN") {
		t.Fatalf("no focus, but:\n%s", plain)
	}
	f := Focus{App: "shop", Constraints: map[Facet]*string{FacetHost: sp("laptop"), FacetBranch: nil}, Run: RunAll}
	res := Resolve(f, focusInstanceRows(), hm(11, 0))
	got, err := ToSQL(q, duckLogSchema, &Result{Resolved: res})
	if err != nil {
		t.Fatal(err)
	}
	want := "-- focus: host=laptop branch=(none) run=all, resolved " + hm(11, 0).UTC().Format(time.RFC3339) + ": 1 instances, 1 groups\n"
	if !strings.Contains(got, want) {
		t.Fatalf("no comment %q in:\n%s", want, got)
	}
	if !strings.Contains(got, `"service.instance.id" IN ('I1')`) || !strings.Contains(got, "app_key = 'shop'") {
		t.Fatalf("no focus condition in:\n%s", got)
	}
	if !strings.Contains(got, "Identity columns, always present") {
		t.Fatalf("header does not name the identity columns:\n%s", got)
	}
}

// TestToSQLFocusQuoting: focus values reach the SQL only as quoted literals,
// and the comment line cannot be ended by a value.
func TestToSQLFocusQuoting(t *testing.T) {
	evil := "x'); DROP TABLE logs; --\nSELECT 1; --"
	rows := focusInstanceRows()
	rows[0].Key = evil
	rows[0].Host = sp(evil)
	f := Focus{App: "shop", Constraints: map[Facet]*string{FacetHost: sp(evil)}, Run: RunAll}
	res := Resolve(f, rows, hm(11, 0))
	got, err := ToSQL(Query{App: "shop", Range: Range{From: "all"}}, duckLogSchema, &Result{Resolved: res})
	if err != nil {
		t.Fatal(err)
	}
	var comment []string
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, "-- focus:") {
			comment = append(comment, line)
		}
	}
	if len(comment) != 1 || strings.Count(got, "\n-- ") > strings.Count(SQLHeader, "\n-- ")+1 {
		t.Fatalf("the focus comment is not one line: %q\n%s", comment, got)
	}
	if i := strings.Index(got, "\n-- focus:"); strings.HasPrefix(got[i+1:][strings.Index(got[i+1:], "\n")+1:], "SELECT 1") {
		t.Fatalf("a focus value ran on past its comment:\n%s", got)
	}
	if !strings.Contains(got, `'x''); DROP TABLE logs; --`) {
		t.Fatalf("the instance id is not a quoted literal:\n%s", got)
	}
	f.Constraints[FacetHost] = sp("a\x00b")
	rows[0].Host, rows[0].Key = sp("a\x00b"), "a\x00b"
	if _, err := ToSQL(Query{App: "shop", Range: Range{From: "all"}}, duckLogSchema, &Result{Resolved: Resolve(f, rows, hm(11, 0))}); err == nil {
		t.Fatal("a NUL byte in a focus value was accepted")
	}
}

// TestToSQLRefusesIdentityPathFields: a field named like a non-promoted
// identity column would read the resource-first column, not its own value.
func TestToSQLRefusesIdentityPathFields(t *testing.T) {
	s := duckLogSchema
	s.Fields = append(s.Fields, schemaField("host.name"), schemaField("service.name"))
	_, err := ToSQL(Query{Range: Range{From: "all"}, Filters: []Filter{{Field: "host.name", Op: "=", Values: []string{"a"}}}}, s, &Result{})
	if err == nil || !strings.Contains(err.Error(), "identity column") {
		t.Fatalf("host.name filter: %v", err)
	}
	if _, err := ToSQL(Query{Range: Range{From: "all"}, Filters: []Filter{{Field: "service.name", Op: "=", Values: []string{"a"}}}}, s, &Result{}); err != nil {
		t.Fatalf("promoted service.name refused: %v", err)
	}
}

func schemaField(p string) schema.Field { return schema.Field{Path: p, Type: schema.TString} }

// TestFocusNoteCountsPidAndLaunch: pid and launch rows are instances in the
// focus comment, not only rows with a service.instance.id.
func TestFocusNoteCountsPidAndLaunch(t *testing.T) {
	pid := int64(7)
	r := &Resolved{Focus: Focus{App: "shop", Run: RunAll}, Now: hm(11, 0), Rows: []InstanceRow{
		{Kind: record.IndexPid, Key: "pid:laptop:shop-api:7:1", App: "shop", PID: &pid},
		{Kind: record.IndexLaunch, Key: record.LaunchKey("L1", "shop", "shop-api"), App: "shop"},
		{Kind: record.IndexGroup, Key: "group:x", App: "shop"},
	}}
	if got := focusNote(r); !strings.HasSuffix(got, ": 2 instances, 1 groups\n") {
		t.Fatalf("focusNote = %q", got)
	}
}
