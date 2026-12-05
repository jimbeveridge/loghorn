package svcconf

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRunAttributes(t *testing.T) {
	base := t.TempDir()
	write := func(dir, body string) {
		t.Helper()
		d := filepath.Join(base, "services", dir)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, RunsFile), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("shop", `run_attribute = "acme.run.id"`+"\n")
	write("a%2Fb", `run_attribute = ""`+"\n")
	write("x", "run_attribute = \n")
	got, errs := RunAttributes(base)
	if want := map[string]string{"shop": "acme.run.id"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), filepath.Join("services", "x")) {
		t.Errorf("errs %v, want one naming x", errs)
	}
	if m, errs := RunAttributes(filepath.Join(base, "none")); len(m) != 0 || len(errs) != 0 {
		t.Errorf("missing base: %v %v", m, errs)
	}
}
