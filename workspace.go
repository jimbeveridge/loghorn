package main

import (
	"net/url"
	"os/exec"
	"strings"

	"github.com/jimbeveridge/loghorn/internal/otlp"
	"github.com/jimbeveridge/loghorn/internal/record"
)

// gitInfo is the git checkout a run starts in. A field is empty when git
// can't tell it (no origin remote, a detached HEAD, no commit yet).
type gitInfo struct{ Root, Repo, Branch, Commit string }

// readGit reads the checkout holding dir. It is false outside a work tree or
// when git isn't installed. In a linked worktree it reads that worktree's
// root and branch.
func readGit(dir string) (gitInfo, bool) {
	out := func(args ...string) (string, bool) {
		b, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
		s := strings.TrimSpace(string(b))
		return s, err == nil && s != ""
	}
	root, ok := out("rev-parse", "--show-toplevel")
	if !ok {
		return gitInfo{}, false
	}
	g := gitInfo{Root: root}
	g.Repo, _ = out("remote", "get-url", "origin")
	g.Branch, _ = out("branch", "--show-current")
	g.Commit, _ = out("rev-parse", "HEAD")
	return g, true
}

// runIdentity is the identity run stamps on its child, its captured lines and
// its run resource: host.name, then the checkout's repo URL, branch and
// commit when known, then service.namespace when the child's
// OTEL_RESOURCE_ATTRIBUTES sets it (so captured lines land in the same app
// as the child's OTLP).
func runIdentity(environ []string, host string, g gitInfo, inGit bool) []otlp.ResourceAttr {
	var out []otlp.ResourceAttr
	add := func(k, v string) {
		if v != "" {
			out = append(out, otlp.ResourceAttr{Key: k, Value: v})
		}
	}
	add(record.AttrHost, host)
	if inGit {
		add(record.AttrRepo, g.Repo)
		add(record.AttrBranch, g.Branch)
		add(record.AttrCommit, g.Commit)
	}
	add("service.namespace", resourceAttr(environ, "service.namespace"))
	return out
}

// resourceAttr is the value of key in environ's OTEL_RESOURCE_ATTRIBUTES,
// percent-decoded; the last entry wins, as in the SDKs. "" when unset.
func resourceAttr(environ []string, key string) string {
	var res string
	for _, kv := range environ {
		if v, ok := strings.CutPrefix(kv, "OTEL_RESOURCE_ATTRIBUTES="); ok {
			res = v
		}
	}
	val := ""
	for _, kv := range strings.Split(res, ",") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		v = strings.TrimSpace(v)
		if d, err := url.PathUnescape(v); err == nil {
			v = d
		}
		val = v
	}
	return val
}

// attrMap is attrs as a map, for incoming.Meta and the recorder.
func attrMap(attrs []otlp.ResourceAttr) map[string]string {
	if len(attrs) == 0 {
		return nil
	}
	m := make(map[string]string, len(attrs))
	for _, a := range attrs {
		m[a.Key] = a.Value
	}
	return m
}
