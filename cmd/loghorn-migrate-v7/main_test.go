package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/duckstore"
	"github.com/jimbeveridge/loghorn/internal/duckstore/duckstoretest"
	"github.com/jimbeveridge/loghorn/internal/logfile"
)

func runCmd(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestConvertAndCheck(t *testing.T) {
	from, to := filepath.Join(t.TempDir(), "data"), filepath.Join(t.TempDir(), "new")
	if err := duckstoretest.WriteV6(from, time.Date(2025, 11, 23, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	unlock, err := logfile.LockDir(from)
	if err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runCmd(t, "-from", from, "-to", to); code != 1 || !strings.Contains(stderr, "another loghorn") {
		t.Errorf("with the folder locked: exit %d, %q", code, stderr)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(to); err == nil {
		t.Error("with the folder locked: wrote the new one")
	}
	if code, out, stderr := runCmd(t, "-from", from, "-to", to); code != 0 || !strings.Contains(out, duckstore.FileName) {
		t.Fatalf("exit %d\n%s%s", code, out, stderr)
	}
	if code, out, stderr := runCmd(t, "-check", "-before", from, "-after", to); code != 0 || !strings.Contains(out, "Every check passed.") {
		t.Errorf("check: exit %d\n%s%s", code, out, stderr)
	}
	if code, out, _ := runCmd(t, "-check", "-before", from, "-after", from); code != 1 || !strings.Contains(out, "FAILED") {
		t.Errorf("check of the old folder: exit %d\n%s", code, out)
	}
	if code, _, stderr := runCmd(t, "-from", from, "-to", to); code != 1 || !strings.Contains(stderr, "not empty") {
		t.Errorf("again: exit %d, %q", code, stderr)
	}
}

func TestUsage(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none")
	for _, c := range []struct {
		args []string
		code int
	}{
		{nil, 2}, {[]string{"-from", "a"}, 2}, {[]string{"-to", "a"}, 2}, {[]string{"-check"}, 2}, {[]string{"-check", "-before", "a"}, 2},
		{[]string{"-from", "a", "-to", "b", "-after", "c"}, 2}, {[]string{"-before", "a", "-after", "b"}, 2},
		{[]string{"-check", "-from", "a", "-before", "a", "-after", "b"}, 2}, {[]string{"-from", "a", "-to", "b", "c"}, 2},
		{[]string{"-from", missing, "-to", missing + "2"}, 1}, {[]string{"-check", "-before", missing, "-after", missing}, 1},
	} {
		if code, _, stderr := runCmd(t, c.args...); code != c.code || stderr == "" {
			t.Errorf("%v: exit %d, want %d; %q", c.args, code, c.code, stderr)
		}
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("created the folder")
	}
}
