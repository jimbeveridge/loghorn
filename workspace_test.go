package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jimbeveridge/loghorn/internal/otlp"
)

// gitRepo makes a git repository with one commit in a temp dir, on branch,
// and returns its path (symlinks resolved, as git prints it).
func gitRepo(t *testing.T, branch string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q", "-b", branch)
	gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", "first")
	return dir
}

// gitIn runs git in dir with a fixed identity and no user config, and
// returns its trimmed output.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com",
		"-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestReadGit(t *testing.T) {
	repo := gitRepo(t, "main")
	head := gitIn(t, repo, "rev-parse", "HEAD")

	// No origin: the repo URL is empty, the rest is set.
	g, ok := readGit(repo)
	if want := (gitInfo{Root: repo, Branch: "main", Commit: head}); !ok || g != want {
		t.Fatalf("no origin: readGit = %+v, %v; want %+v", g, ok, want)
	}

	gitIn(t, repo, "remote", "add", "origin", "git@github.com:me/shop.git")
	sub := filepath.Join(repo, "sub")
	os.Mkdir(sub, 0o755)
	g, ok = readGit(sub)
	if want := (gitInfo{Root: repo, Repo: "git@github.com:me/shop.git", Branch: "main", Commit: head}); !ok || g != want {
		t.Fatalf("main checkout: readGit = %+v, %v; want %+v", g, ok, want)
	}

	// A linked worktree (.git is a file): its own root and branch.
	wt := filepath.Join(filepath.Dir(repo), "wt-fix-bids")
	gitIn(t, repo, "worktree", "add", "-q", "-b", "fix-bids", wt)
	t.Cleanup(func() { os.RemoveAll(wt) })
	g, ok = readGit(wt)
	if want := (gitInfo{Root: wt, Repo: "git@github.com:me/shop.git", Branch: "fix-bids", Commit: head}); !ok || g != want {
		t.Fatalf("worktree: readGit = %+v, %v; want %+v", g, ok, want)
	}

	// A token in the origin URL is never read back.
	gitIn(t, repo, "remote", "set-url", "origin", "https://user:ghp_secret@github.com/me/shop.git?x=1")
	if g, _ := readGit(repo); g.Repo != "https://github.com/me/shop.git" {
		t.Fatalf("token origin: Repo = %q", g.Repo)
	}

	// A detached HEAD has no branch.
	gitIn(t, repo, "checkout", "-q", "--detach")
	g, ok = readGit(repo)
	if !ok || g.Branch != "" || g.Commit != head {
		t.Fatalf("detached: readGit = %+v, %v", g, ok)
	}

	if g, ok := readGit(t.TempDir()); ok {
		t.Fatalf("plain dir: readGit = %+v, true", g)
	}
}

func TestRunIdentity(t *testing.T) {
	g := gitInfo{Root: "/r", Repo: "git@github.com:me/shop.git", Branch: "fix-bids", Commit: "abc"}
	got := runIdentity([]string{"OTEL_RESOURCE_ATTRIBUTES=service.namespace=old, service.namespace = a%2Cb"}, "laptop", g, true)
	want := []otlp.ResourceAttr{
		{Key: "host.name", Value: "laptop"},
		{Key: "vcs.repository.url.full", Value: "git@github.com:me/shop.git"},
		{Key: "vcs.ref.head.name", Value: "fix-bids"},
		{Key: "vcs.ref.head.revision", Value: "abc"},
		{Key: "service.namespace", Value: "a,b"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("runIdentity = %+v\nwant %+v", got, want)
	}
	// Outside git, and on a detached HEAD, only what is known.
	if got := runIdentity(nil, "laptop", g, false); !reflect.DeepEqual(got, want[:1]) {
		t.Fatalf("outside git: %+v", got)
	}
	g.Branch = ""
	if got := runIdentity(nil, "laptop", g, true); len(got) != 3 || got[2].Key != "vcs.ref.head.revision" {
		t.Fatalf("detached: %+v", got)
	}
	// The user's own identity values win, decoded, outside git too; an empty
	// one drops the key.
	env := []string{"OTEL_RESOURCE_ATTRIBUTES=host.name=box,vcs.ref.head.name=a%2Cb,vcs.ref.head.revision=,vcs.repository.url.full=https://u:t@h/r"}
	got = runIdentity(env, "laptop", g, false)
	want = []otlp.ResourceAttr{
		{Key: "host.name", Value: "box"},
		{Key: "vcs.repository.url.full", Value: "https://u:t@h/r"},
		{Key: "vcs.ref.head.name", Value: "a,b"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("user identity: runIdentity = %+v\nwant %+v", got, want)
	}
}
