package web

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestColumnsJS runs the node tests of the page's pure modules (jstest/ sits
// outside static/, so it is not embedded). It names the files: Node 24's
// `node --test` takes a directory argument as a module, not a folder to search.
func TestColumnsJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	files, err := filepath.Glob("jstest/*.test.mjs")
	if err != nil || len(files) == 0 {
		t.Fatalf("no node tests in jstest/ (%v)", err)
	}
	out, err := exec.Command(node, append([]string{"--test"}, files...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("node --test failed: %v\n%s", err, out)
	}
}
