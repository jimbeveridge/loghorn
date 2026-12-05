package favorites

import (
	"regexp"
	"testing"

	"github.com/jimbeveridge/loghorn/internal/schema"
)

func TestBuiltinsValidate(t *testing.T) {
	safe := regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	seen := map[string]bool{}
	for _, bi := range Builtins() {
		if !safe.MatchString(bi.ID) {
			t.Errorf("built-in id %q is not SQL-safe", bi.ID)
		}
		if seen[bi.ID] {
			t.Errorf("built-in id %q repeats", bi.ID)
		}
		seen[bi.ID] = true
		if bi.Name == "" || bi.Query.Source == "" {
			t.Errorf("built-in %s: name %q source %q", bi.ID, bi.Name, bi.Query.Source)
		}
		if len(bi.Query.Columns) != 0 {
			t.Errorf("built-in %s: columns %v", bi.ID, bi.Query.Columns)
		}
		if err := bi.Query.Validate(schema.Schema{Source: bi.Query.Source}); err != nil {
			t.Errorf("built-in %s: %v", bi.ID, err)
		}
	}
	if len(seen) != 15 {
		t.Errorf("%d built-ins; want 15", len(seen))
	}
	// Callers get their own copy.
	Builtins()[0].Query.Filters[0].Values[0] = "changed"
	if Builtins()[0].Query.Filters[0].Values[0] == "changed" {
		t.Error("Builtins shares its filters with callers")
	}

	re := regexp.MustCompile(StackHeader)
	for _, s := range []string{
		"starting worker\npanic: boom",
		"ERROR:root:failed\nTraceback (most recent call last):",
		"x\n\tat com.Foo.bar(Foo.java:1)",
		"Error: x\n    at f (a.js:1:1)",
		"goroutine 7 [running]:",
		"Exception in thread \"main\" java.lang.Error",
	} {
		if !re.MatchString(s) {
			t.Errorf("StackHeader misses %q", s)
		}
	}
	for _, s := range []string{"the panic button pressed", "what a panic", "panic button pressed"} {
		if re.MatchString(s) {
			t.Errorf("StackHeader matches %q", s)
		}
	}
}

// TestBuiltinsRangeAll: every built-in reads from all to now (this-run is
// retired).
func TestBuiltinsRangeAll(t *testing.T) {
	for _, bi := range Builtins() {
		if bi.Query.Range.From != "all" || bi.Query.Range.To != "now" {
			t.Errorf("built-in %s: range %+v; want all to now", bi.ID, bi.Query.Range)
		}
	}
}
