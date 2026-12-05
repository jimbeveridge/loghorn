package svcconf

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/BurntSushi/toml"
)

// RunsFile, in a service's config directory, names the attribute whose
// value names the app's runs: run_attribute = "acme.run.id".
const RunsFile = "runs.toml"

type runsConfig struct {
	RunAttribute string `toml:"run_attribute"`
}

// RunAttributes reads every <base>/services/<escaped>/runs.toml and maps
// each app (UnescapeKey(<escaped>)) to its run_attribute. Empty values are
// left out. A file that can't be read or parsed is skipped, with its error.
func RunAttributes(base string) (map[string]string, []error) {
	out := map[string]string{}
	var errs []error
	paths, err := filepath.Glob(filepath.Join(base, "services", "*", RunsFile))
	if err != nil {
		return out, []error{err}
	}
	sort.Strings(paths)
	for _, path := range paths {
		app, err := UnescapeKey(filepath.Base(filepath.Dir(path)))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var c runsConfig
		if err := toml.Unmarshal(b, &c); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		if c.RunAttribute != "" {
			out[app] = c.RunAttribute
		}
	}
	return out, errs
}
