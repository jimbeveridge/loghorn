package favorites

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/jimbeveridge/loghorn/internal/query"
	"github.com/jimbeveridge/loghorn/internal/record"
)

// Conversion of a v1 app folder (queries.toml without a format line, with
// favorites keyed by stream, and pins.toml of pinned streams) to v2: the
// stream becomes filters, a pin becomes a pinned favorite or a pinned
// built-in. It runs once per folder, under Book.mu, in this order, so a
// crash at any point is resumed by the next call:
//
//  1. pins of built-ins are written to the global file (an already pinned
//     built-in keeps its place, so a repeat changes nothing);
//  2. the v2 queries.toml is written (atomic);
//  3. pins.toml is renamed to pins.toml.v1.
//
// Step 2 is the commit point: a v2 queries.toml with a leftover pins.toml
// only needs step 3. A file that doesn't parse is left untouched and the
// request errors. No user file is deleted.

// v1Queries is a v1 queries.toml. A v1 favorite's stream sits in its query
// table, next to the fields of query.Query (which no longer has it).
type v1Queries struct {
	Format    int `toml:"format"`
	Favorites []struct {
		Name  string `toml:"name"`
		Query struct {
			Stream string `toml:"stream"`
			query.Query
		} `toml:"query"`
	} `toml:"favorite"`
}

// v1Pins is a v1 pins.toml.
type v1Pins struct {
	Pins []struct {
		Source string `toml:"source"`
		Kind   string `toml:"kind"`
	} `toml:"pin"`
}

// ensure converts the v1 favorites and pins in dir (the folder of app) if
// they haven't been, and finishes a conversion that stopped before the
// rename of pins.toml. The caller holds b.mu.
//
// list and Mark call ensure, so code here must use listRaw and the other
// unlocked helpers, never list or Mark: those would recurse (and take b.mu
// again).
func (b *Book) ensure(dir, app string) error {
	qPath := filepath.Join(dir, "queries.toml")
	pPath := filepath.Join(dir, "pins.toml")
	qData, err := os.ReadFile(qPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	hasQ := err == nil
	if hasQ {
		var head struct {
			Format int `toml:"format"`
		}
		if err := toml.Unmarshal(qData, &head); err != nil {
			return fmt.Errorf("%s: %w", qPath, err)
		}
		if head.Format >= FormatVersion {
			// Converted; only a rename may be left.
			if _, err := os.Stat(pPath); err == nil {
				return b.retirePins(dir, app)
			}
			return nil
		}
	}
	pData, err := os.ReadFile(pPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	hasP := err == nil
	if !hasQ && !hasP {
		return nil
	}

	// Parse both before writing anything.
	var old v1Queries
	if hasQ {
		if err := toml.Unmarshal(qData, &old); err != nil {
			return fmt.Errorf("%s: %w", qPath, err)
		}
	}
	var pins v1Pins
	if hasP {
		if err := toml.Unmarshal(pData, &pins); err != nil {
			return fmt.Errorf("%s: %w", pPath, err)
		}
	}

	var favs []Favorite
	for _, f := range old.Favorites {
		q := f.Query.Query
		src, ok := record.ParseSource(q.Source)
		if !ok {
			src = record.SourceLog // Validate rejects it when run; keep the favorite
		}
		stream := f.Query.Stream
		filters, id := streamFilters(src, stream)
		q.Filters = append(filters, q.Filters...)
		name := f.Name
		if strings.TrimSpace(name) == "" {
			name = "favorite"
		}
		name = freeName(favs, name)
		favs = append(favs, Favorite{ID: uniqueID(favs, Slug(name)), Name: name, Query: q})
		b.logf(app, "favorite %q (stream %s) → %s%s", name, streamLabel(stream), describe(filters), builtinNote(id))
	}

	// Pins keep their order; positions continue after the pins that exist.
	top := 0
	if ls, err := b.listRaw(app); err == nil {
		for _, l := range ls {
			top = max(top, l.Pin)
		}
	}
	logPins := map[string]bool{} // log pins' kinds, for the "(spans)" suffix
	for _, p := range pins.Pins {
		if src, ok := record.ParseSource(p.Source); ok && src == record.SourceLog {
			logPins[strings.ToLower(p.Kind)] = true
		}
	}
	seen := map[[2]string]bool{}
	for _, p := range pins.Pins {
		src, ok := record.ParseSource(p.Source)
		label := pinLabel(p.Source, p.Kind)
		if !ok || p.Kind == "" || seen[[2]string{src, p.Kind}] {
			b.logf(app, "pin %s dropped: not a known source and kind, or listed twice", label)
			continue
		}
		seen[[2]string{src, p.Kind}] = true
		filters, id := streamFilters(src, p.Kind)
		switch {
		case id != "":
			pinned, err := b.pinBuiltin(id, &top)
			if err != nil {
				return err
			}
			bi, _ := builtinByID(id)
			if pinned {
				b.logf(app, "pin %s → built-in %q, pinned", label, bi.Name)
			} else {
				b.logf(app, "pin %s → built-in %q, already pinned", label, bi.Name)
			}
		case len(filters) == 0:
			b.logf(app, "pin %s dropped: it matched everything", label)
		default:
			name := p.Kind
			if src == record.SourceOtel && logPins[strings.ToLower(p.Kind)] {
				name += " (spans)"
			}
			name = freeName(favs, name)
			top++
			favs = append(favs, Favorite{
				ID: uniqueID(favs, Slug(name)), Name: name, Pin: top,
				Query: query.Query{
					Source:  src,
					Range:   query.Range{From: "this-run", To: "now"},
					Filters: filters,
				},
			})
			b.logf(app, "pin %s → favorite %q, pinned", label, name)
		}
	}

	if err := save(qPath, favs); err != nil {
		return err
	}
	if hasP {
		if err := b.retirePins(dir, app); err != nil {
			return err
		}
		b.logf(app, "converted; the old pins are in pins.toml.v1")
		return nil
	}
	b.logf(app, "converted")
	return nil
}

// retirePins renames dir/pins.toml to pins.toml.v1 (or the first free
// pins.toml.v1.N: an earlier copy is never overwritten).
func (b *Book) retirePins(dir, app string) error {
	from := filepath.Join(dir, "pins.toml")
	to := from + ".v1"
	for n := 2; ; n++ {
		if _, err := os.Lstat(to); errors.Is(err, os.ErrNotExist) {
			break
		}
		to = fmt.Sprintf("%s.v1.%d", from, n)
	}
	return os.Rename(from, to)
}

// pinBuiltin pins built-in id through the global file, after the pins that
// exist (*top). A built-in that is already pinned keeps its place. It
// reports whether it pinned.
func (b *Book) pinBuiltin(id string, top *int) (bool, error) {
	path := b.globalPath()
	favs, err := load(path)
	if err != nil {
		return false, err
	}
	i := indexOf(favs, id)
	if i < 0 {
		favs = append(favs, Favorite{ID: id})
		i = len(favs) - 1
	}
	if favs[i].Pin > 0 {
		return false, nil
	}
	*top++
	favs[i].Pin = *top
	return true, save(path, favs)
}

func (b *Book) logf(app, format string, args ...any) {
	if b.Logf != nil {
		b.Logf("favorites of %s: %s", app, fmt.Sprintf(format, args...))
	}
}

// freeName returns name, or name (2), name (3), … : the first no favorite
// of favs has (ignoring case).
func freeName(favs []Favorite, name string) string {
	free := name
	for n := 2; nameTaken(favs, free, ""); n++ {
		free = fmt.Sprintf("%s (%d)", name, n)
	}
	return free
}

func streamLabel(stream string) string {
	if stream == "" {
		return "none"
	}
	return stream
}

func pinLabel(source, kind string) string {
	if source == record.SourceOtel {
		return kind + " (spans)"
	}
	return kind
}

func builtinNote(id string) string {
	if bi, ok := builtinByID(id); ok {
		return fmt.Sprintf(" (built-in %q's filters)", bi.Name)
	}
	return ""
}

// describe renders filters for the log: "filter f op v" for each, with
// " or f op v" for each alternative; "no filter" for none.
func describe(fs []query.Filter) string {
	if len(fs) == 0 {
		return "no filter"
	}
	one := func(f query.Filter) string {
		s := f.Field + " " + f.Op
		if len(f.Values) > 0 {
			s += " " + strings.Join(f.Values, ",")
		}
		return s
	}
	var parts []string
	for _, f := range fs {
		s := one(f)
		for _, a := range f.Or {
			s += " or " + one(a)
		}
		parts = append(parts, s)
	}
	return "filter " + strings.Join(parts, "; ")
}

// builtinStreams maps a v1 span category to the built-in that replaces it.
var builtinStreams = map[string]string{
	"db": "client_db", "http.server": "server_http", "http.client": "client_http",
	"rpc": "rpc", "messaging": "messaging", "gen_ai": "gen_ai",
}

// streamFilters is the v2 meaning of a v1 stream: the filters that select
// it, and the id of the built-in those filters are (when it is one).
func streamFilters(source, stream string) (filters []query.Filter, builtinID string) {
	if stream == "" || stream == "*" {
		return nil, ""
	}
	if source == record.SourceOtel {
		if stream == "span" {
			return nil, ""
		}
		if id, ok := builtinStreams[stream]; ok {
			bi, _ := builtinByID(id)
			return bi.Query.Filters, id
		}
		return []query.Filter{eq("name", stream)}, ""
	}
	switch stream {
	case "text", "log":
		return nil, ""
	case "otel":
		return []query.Filter{eq("loghorn.source", "otlp"), empty("event.name"), empty("otel.scope.name")}, ""
	case "http-request":
		return []query.Filter{{Field: "httpRequest.requestMethod", Op: "not-empty"}}, ""
	}
	f := eq("labels.schema", stream)
	f.Or = []query.Filter{
		eq("logging.googleapis.com/labels.schema", stream),
		eq("event.name", stream),
		eq("otel.scope.name", stream),
	}
	return []query.Filter{f}, ""
}
