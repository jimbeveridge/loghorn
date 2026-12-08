package web

import (
	"os/exec"
	"testing"
)

// TestColumnsJS runs the node tests of the page's pure modules (jstest/ sits
// outside static/, so it is not embedded).
func TestColumnsJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "--test", "jstest/").CombinedOutput()
	if err != nil {
		t.Fatalf("node --test failed: %v\n%s", err, out)
	}
}
