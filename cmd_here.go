package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jimbeveridge/loghorn/internal/query"
	"github.com/jimbeveridge/loghorn/internal/sock"
	"github.com/jimbeveridge/loghorn/internal/store"
)

const hereUsage = `Usage: loghorn here [-json]

Show the focus that 'loghorn ui' and 'loghorn query' use in this directory:
the git checkout, which of serve's workspaces it matches, This run's runs, the
other workspaces of the repo, and the page's URL. -json prints the same as one
JSON object. Exits 1 when serve isn't running; it never starts serve.
`

func cmdHere(args []string, env cliEnv) int {
	fs := newFlagSet("here", hereUsage, env)
	asJSON := fs.Bool("json", false, "print JSON instead of text")
	pos, code, ok := parseCmd(fs, args, true)
	if !ok {
		return code
	}
	if len(pos) > 0 {
		return usageError(env, "here takes no arguments")
	}
	cwd, _ := os.Getwd()
	return runHere(*asJSON, env, cwd)
}

// hereRun is one run This run picks, as here -json prints it.
type hereRun struct {
	Key     string  `json:"key"`
	Service *string `json:"service"`
	Env     *string `json:"env"`
	Since   string  `json:"since"`
	Commit  *string `json:"commit"`
	N       int64   `json:"n"`
}

// hereCandidate is one of locate's candidates, as the text view reads it.
type hereCandidate struct {
	Branch *string   `json:"branch"`
	Host   *string   `json:"host"`
	Last   time.Time `json:"last"`
}

// runHere prints the focus for cwd against serve's socket.
func runHere(asJSON bool, env cliEnv, cwd string) int {
	path := sock.DefaultPath()
	sess, err := sock.Probe(path)
	if err != nil {
		if errors.Is(err, sock.ErrNotRunning) {
			fmt.Fprintln(env.stderr, "loghorn: "+downMessage(path))
		} else {
			fmt.Fprintf(env.stderr, "loghorn: serve on %s: %v\n", path, err)
		}
		return 1
	}
	client, base := sock.Client(path), "http://loghorn"
	u := sess.WebURL()
	var (
		l     located
		g     gitInfo
		inGit bool
	)
	if cwd != "" {
		l, g, inGit, err = repoFocus(client, base, sess, cwd)
		if err != nil {
			fmt.Fprintf(env.stderr, "loghorn: can't place %s on its checkout: %v\n", cwd, err)
			return 1
		}
	}
	var runs []hereRun
	var cands []hereCandidate
	if inGit {
		u += strings.TrimPrefix(l.URL, "/")
		runs, err = thisRuns(client, base, l)
		if err != nil {
			fmt.Fprintf(env.stderr, "loghorn: can't list the runs: %v\n", err)
		}
		for _, raw := range l.Candidates {
			var c hereCandidate
			if json.Unmarshal(raw, &c) == nil {
				cands = append(cands, c)
			}
		}
	}
	if asJSON {
		return hereJSON(env, sess, g, inGit, l, runs, u)
	}
	hereText(env, sess, g, inGit, l, runs, cands, u, time.Now())
	return 0
}

// thisRuns asks serve for the runs This run picks under l's focus.
func thisRuns(client *http.Client, base string, l located) ([]hereRun, error) {
	fj, err := json.Marshal(l.Focus)
	if err != nil {
		return nil, err
	}
	v := url.Values{"app": {l.App}, "focus": {string(fj)}}
	ctx, cancel := context.WithTimeout(context.Background(), locateTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/focus/runs?"+v.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
		return nil, fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	var out struct {
		Lanes []query.Lane `json:"lanes"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&out); err != nil {
		return nil, err
	}
	var runs []hereRun
	for _, ln := range out.Lanes {
		for _, r := range ln.Runs {
			if !r.This {
				continue
			}
			runs = append(runs, hereRun{
				Key: r.Key, Service: ln.Facets[query.FacetService], Env: ln.Facets[query.FacetEnv],
				Since: r.First.UTC().Format(time.RFC3339), Commit: r.Commit, N: r.N,
			})
		}
	}
	return runs, nil
}

func hereJSON(env cliEnv, sess sock.Session, g gitInfo, inGit bool, l located, runs []hereRun, u string) int {
	out := map[string]any{
		"git": nil, "host": nilIfEmpty(sess.Host), "match": map[string]any{"step": nil, "app": nil},
		"focus": nil, "thisRun": []hereRun{}, "others": []json.RawMessage{}, "url": u,
	}
	if inGit {
		out["git"] = map[string]any{
			"root": g.Root, "repo": nilIfEmpty(g.Repo), "branch": nilIfEmpty(g.Branch), "commit": nilIfEmpty(g.Commit),
		}
		out["match"] = map[string]any{"step": l.Step, "app": l.App}
		out["focus"] = l.Focus
		if runs != nil {
			out["thisRun"] = runs
		}
		if l.Candidates != nil {
			out["others"] = l.Candidates
		}
	}
	enc := json.NewEncoder(env.stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintf(env.stderr, "loghorn: %v\n", err)
		return 1
	}
	return 0
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func hereText(env cliEnv, sess sock.Session, g gitInfo, inGit bool, l located, runs []hereRun, cands []hereCandidate, u string, now time.Time) {
	w := env.stdout
	line := func(label, format string, a ...any) {
		fmt.Fprintf(w, "%-9s%s\n", label, fmt.Sprintf(format, a...))
	}
	short := func(s string) string {
		if len(s) > 7 {
			return s[:7]
		}
		return s
	}
	if !inGit {
		line("git", "not in a git repo")
	} else {
		repo := g.Repo
		if repo == "" {
			repo = "(no origin)"
		}
		branch := g.Branch
		if branch == "" {
			branch = "(detached)"
		}
		line("git", "repo   %s", repo)
		line("", "branch %s", branch)
		line("", "commit %s (HEAD)", short(g.Commit))
	}
	if sess.Host != "" {
		line("host", "%s (serve's)", sess.Host)
	}
	if !inGit {
		line("focus", "default: most recently active workspace, This run")
		line("url", "%s", u)
		return
	}
	host := sess.Host
	if v, ok := l.Focus.Constraints[query.FacetHost]; ok && v != nil {
		host = *v
	}
	line("match", "%s  →  app %s, host %s", stepWords(l, g), l.App, host)
	line("focus", "%s", l.Focus.String())
	for _, r := range runs {
		name := ptrOr(r.Service, "(no service)")
		if r.Env != nil {
			name += " · " + *r.Env
		}
		since, _ := time.Parse(time.RFC3339, r.Since)
		commit := "-"
		if r.Commit != nil {
			commit = short(*r.Commit)
		}
		line("this run", "%s  since %s  %s  %d records", name, since.Local().Format("15:04"), commit, r.N)
	}
	for _, c := range cands {
		line("others", "%s @ %s (active %s ago)", ptrOr(c.Branch, "(no branch)"), ptrOr(c.Host, "(no host)"), ago(now.Sub(c.Last)))
	}
	line("url", "%s", u)
}

// stepWords says how locate matched the checkout.
func stepWords(l located, g gitInfo) string {
	switch l.Step {
	case store.StepRepoBranch:
		return "repo + branch"
	case store.StepBranch:
		return "branch (app sends no repo)"
	case store.StepRepoCommit:
		return "repo + commit"
	case store.StepCommit:
		return "commit (app sends no repo)"
	case store.StepNoBranch:
		return "no branch (app sends no git identity)"
	}
	what := g.Branch
	if what == "" {
		what = g.Commit
		if len(what) > 7 {
			what = what[:7]
		}
	}
	return "nothing from " + what + " yet"
}

func ptrOr(p *string, def string) string {
	if p == nil || *p == "" {
		return def
	}
	return *p
}

// ago is d as a short age: 40s, 5m, 3h, 2d.
func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return strconv.Itoa(max(int(d.Seconds()), 0)) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h"
	}
	return strconv.Itoa(int(d.Hours()/24)) + "d"
}
