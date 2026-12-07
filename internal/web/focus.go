package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/jimbeveridge/loghorn/internal/query"
	"github.com/jimbeveridge/loghorn/internal/store"
)

// focusFor is the focus a request applies: under All apps none, whatever
// it sent; with no focus for a single app, that app's default (the most
// recently active workspace, all runs; nil when the app has no records);
// otherwise f. An app of "" is the default app.
func (s *server) focusFor(ctx context.Context, app string, f *query.Focus) (*query.Focus, error) {
	app = orDefault(app)
	if app == allApps {
		return nil, nil
	}
	if f != nil {
		return f, nil
	}
	return s.o.Store.DefaultFocus(ctx, app)
}

// focusApp is the single app a focus endpoint reads (?app=, "" the default
// app). All apps has no focus: it writes a 400 and returns false.
func focusApp(w http.ResponseWriter, r *http.Request) (string, bool) {
	app := appParam(r)
	if app == allApps {
		writeError(w, http.StatusBadRequest, "Choose an app: All apps has no focus")
		return "", false
	}
	return app, true
}

// facetList reads a comma-separated list of facet names from parameter
// name; a name that is not a facet writes a 400 and returns false.
func facetList(w http.ResponseWriter, r *http.Request, name string) ([]query.Facet, bool) {
	var out []query.Facet
	for _, p := range strings.Split(r.URL.Query().Get(name), ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		fc := query.Facet(p)
		known := false
		for _, k := range query.Facets {
			known = known || k == fc
		}
		if !known {
			writeError(w, http.StatusBadRequest, "unknown facet "+strconv.Quote(p))
			return nil, false
		}
		out = append(out, fc)
	}
	return out, true
}

// focusFacets answers GET /api/focus/facets?app=&focus=&facets=a,b (or
// pairs=a,b): the values of each listed facet (by default every facet the
// focus leaves unconstrained) among the index rows of the app the focus
// matches, or with pairs= the combinations of those facets' values.
func (s *server) focusFacets(w http.ResponseWriter, r *http.Request) {
	app, ok := focusApp(w, r)
	if !ok {
		return
	}
	fp, ok := focusParam(w, r, app)
	if !ok {
		return
	}
	f := query.Focus{App: app, Run: query.RunAll}
	if fp != nil {
		f = *fp
	}
	if r.URL.Query().Has("pairs") {
		pairs, ok := facetList(w, r, "pairs")
		if !ok {
			return
		}
		if len(pairs) == 0 {
			writeError(w, http.StatusBadRequest, "pairs: name at least one facet")
			return
		}
		out, err := s.o.Store.FacetPairs(r.Context(), f, pairs)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"pairs": out})
		return
	}
	facets, ok := facetList(w, r, "facets")
	if !ok {
		return
	}
	if len(facets) == 0 {
		for _, fc := range query.Facets {
			if _, set := f.Constraints[fc]; !set {
				facets = append(facets, fc)
			}
		}
	}
	out := map[query.Facet][]store.FacetValue{}
	if len(facets) > 0 {
		var err error
		if out, err = s.o.Store.FacetValues(r.Context(), f, facets); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"facets": out})
}

// focusRuns answers GET /api/focus/runs?app=&focus=: the runs of the
// focus's lanes, with This run's marked. With no focus, the app's default.
func (s *server) focusRuns(w http.ResponseWriter, r *http.Request) {
	app, ok := focusApp(w, r)
	if !ok {
		return
	}
	fp, ok := focusParam(w, r, app)
	if !ok {
		return
	}
	fp, err := s.focusFor(r.Context(), app, fp)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	f := query.Focus{App: app, Run: query.RunAll}
	if fp != nil {
		f = *fp
	}
	lanes, err := s.o.Store.Runs(r.Context(), f)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if lanes == nil {
		lanes = []query.Lane{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"lanes": lanes})
}

// maxLocateParam caps each /api/focus/locate parameter.
const maxLocateParam = 4096

// locatedJSON is /api/focus/locate's answer: the match and the page URL
// (host-less) that opens it.
type locatedJSON struct {
	store.LocateResult
	URL string `json:"url"`
}

// focusLocate answers GET /api/focus/locate?repo=&branch=&commit=&host=&app=:
// where a checkout's records are (store.Locate). host defaults to serve's
// own; app is the one to open when nothing matches.
func (s *server) focusLocate(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	for _, k := range []string{"repo", "branch", "commit", "host", "app"} {
		if len(q.Get(k)) > maxLocateParam {
			writeError(w, http.StatusBadRequest, k+" too long")
			return
		}
	}
	req := store.LocateRequest{Repo: q.Get("repo"), Branch: q.Get("branch"), Commit: q.Get("commit"), Host: q.Get("host"), App: q.Get("app")}
	if !q.Has("host") {
		req.Host = s.o.Host
	}
	if req.App == allApps {
		writeError(w, http.StatusBadRequest, "app: name one app, not All apps")
		return
	}
	res, err := s.o.Store.Locate(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if res.Candidates == nil {
		res.Candidates = []store.Candidate{}
	}
	writeJSON(w, http.StatusOK, locatedJSON{LocateResult: res, URL: focusURL(res.App, res.Focus)})
}

// focusURL is the page's host-less URL for app and f: app, then f's facets
// in query.Facets order (NULL empty), then run and at.
func focusURL(app string, f query.Focus) string {
	v := f.Values()
	var b strings.Builder
	b.WriteString("/?app=" + url.QueryEscape(app))
	keys := make([]string, 0, len(query.Facets)+2)
	for _, fc := range query.Facets {
		keys = append(keys, string(fc))
	}
	keys = append(keys, "run", "tests", "at")
	for _, k := range keys {
		if v.Has(k) {
			b.WriteString("&" + k + "=" + url.QueryEscape(v.Get(k)))
		}
	}
	return b.String()
}
