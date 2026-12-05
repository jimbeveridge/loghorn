package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// hereRunCmd runs here against serve's socket at path, from cwd.
func hereRunCmd(t *testing.T, path, cwd string, asJSON bool) (int, string, string) {
	t.Helper()
	t.Setenv("LOGHORN_SOCKET", path)
	var out, errb bytes.Buffer
	code := runHere(asJSON, cliEnv{stdout: &out, stderr: &errb}, cwd)
	return code, out.String(), errb.String()
}

func withCands(f *fakeServe) {
	f.cands = []any{map[string]any{
		"app": "shop", "host": "desktop", "repo": nil, "branch": "main",
		"last": time.Now().Add(-5 * time.Minute).Format(time.RFC3339), "active": true,
	}}
}

func TestHereText(t *testing.T) {
	f := newFakeServe(t)
	f.step = "repo+branch"
	withCands(f)
	dir := namedRepo(t, "shop", "fix-bids")
	code, out, errs := hereRunCmd(t, f.path, dir, false)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errs)
	}
	var prefixes []string
	for _, ln := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if ln[0] != ' ' {
			prefixes = append(prefixes, strings.Fields(ln)[0])
		}
	}
	// "this run" has a space, so its first word is "this".
	want := []string{"git", "host", "match", "focus", "this", "this", "others", "url"}
	if strings.Join(prefixes, ",") != strings.Join(want, ",") {
		t.Errorf("lines %v, want %v\n%s", prefixes, want, out)
	}
	for _, s := range []string{
		"match    repo + branch  →  app shop, host laptop\n",
		"host     laptop (serve's)\n",
		"this run web · dev  since ",
		"abcdef1  12 records\n",
		"this run worker  since ",
		"others   main @ desktop (active 5m ago)\n",
		"url      http://127.0.0.1:4380/?app=shop&host=laptop&branch=fix-bids&run=this\n",
		"         branch fix-bids\n",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("missing %q in\n%s", s, out)
		}
	}
	if strings.Contains(out, "r1") || strings.Contains(out, "1111111") {
		t.Errorf("a run This run doesn't pick is listed:\n%s", out)
	}
}

func TestHereJSON(t *testing.T) {
	f := newFakeServe(t)
	f.step = "repo+branch"
	withCands(f)
	dir := namedRepo(t, "shop", "fix-bids")
	code, out, errs := hereRunCmd(t, f.path, dir, true)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errs)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, k := range []string{"git", "host", "match", "focus", "thisRun", "others", "url"} {
		if _, ok := got[k]; !ok {
			t.Errorf("key %q missing:\n%s", k, out)
		}
	}
	var runs []map[string]any
	if err := json.Unmarshal(got["thisRun"], &runs); err != nil || len(runs) != 2 {
		t.Fatalf("thisRun = %s (%v)", got["thisRun"], err)
	}
	for _, k := range []string{"key", "service", "env", "since", "commit", "n"} {
		if _, ok := runs[0][k]; !ok {
			t.Errorf("thisRun key %q missing", k)
		}
	}
	var g map[string]any
	_ = json.Unmarshal(got["git"], &g)
	if g["branch"] != "fix-bids" || g["repo"] != nil {
		t.Errorf("git = %v", g)
	}
	var o []any
	if json.Unmarshal(got["others"], &o); len(o) != 1 {
		t.Errorf("others = %s", got["others"])
	}
}

func TestHereNothingYet(t *testing.T) {
	f := newFakeServe(t)
	f.step = "none"
	dir := namedRepo(t, "shop", "fix-bids")
	_, out, _ := hereRunCmd(t, f.path, dir, false)
	if want := "match    nothing from fix-bids yet  →  app shop, host laptop\n"; !strings.Contains(out, want) {
		t.Errorf("missing %q in\n%s", want, out)
	}
}

func TestHereOutsideRepo(t *testing.T) {
	f := newFakeServe(t)
	code, out, _ := hereRunCmd(t, f.path, nonGitDir(t), false)
	if code != 0 || !strings.Contains(out, "git      not in a git repo\n") ||
		!strings.Contains(out, "focus    default: most recently active workspace, This run\n") || len(f.locates()) != 0 {
		t.Errorf("exit %d, locates %v, out:\n%s", code, f.locates(), out)
	}
	_, out, _ = hereRunCmd(t, f.path, nonGitDir(t), true)
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &got); err != nil || string(got["git"]) != "null" || string(got["thisRun"]) != "[]" {
		t.Errorf("json outside repo: %v\n%s", err, out)
	}
}

func TestHereServeDown(t *testing.T) {
	path := noSocket()
	code, out, errs := hereRunCmd(t, path, namedRepo(t, "shop", "main"), false)
	if code != 1 || out != "" || !strings.Contains(errs, downMessage(path)) {
		t.Errorf("exit %d, out %q, stderr %q", code, out, errs)
	}
}

func TestHereUsageError(t *testing.T) {
	var out, errb bytes.Buffer
	if code := cmdHere([]string{"extra"}, cliEnv{stdout: &out, stderr: &errb}); code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
}
