package favorites

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
	"github.com/jimbeveridge/loghorn/internal/svcconf"
)

// The v1 per-directory functions below keep the web server's old favorites
// API working until task 5 of the schema v2 favorites plan moves it onto
// Book; they are removed then. They read and write a v1 file (no format
// line), which Book's conversion (task 4) will pick up.

type v1File struct {
	Favorites []Favorite `toml:"favorite"`
}

func legacyPath(dir string) string { return filepath.Join(dir, "queries.toml") }

// Load reads dir/queries.toml in file order. An absent file is an empty list.
func Load(dir string) ([]Favorite, error) {
	data, err := os.ReadFile(legacyPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return []Favorite{}, nil
	}
	if err != nil {
		return nil, err
	}
	var f v1File
	if err := toml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", legacyPath(dir), err)
	}
	if f.Favorites == nil {
		f.Favorites = []Favorite{}
	}
	return f.Favorites, nil
}

// Put adds f, or replaces the favorite of the same name when overwrite is
// true (keeping its position). Callers serialise concurrent writes.
func Put(dir string, f Favorite, overwrite bool) error {
	if f.Name == "" || utf8.RuneCountInString(f.Name) > MaxNameLen {
		return ErrBadName
	}
	favs, err := Load(dir)
	if err != nil {
		return err
	}
	for i := range favs {
		if favs[i].Name == f.Name {
			if !overwrite {
				return ErrExists
			}
			favs[i] = f
			return legacyWrite(dir, favs)
		}
	}
	return legacyWrite(dir, append(favs, f))
}

// Delete removes the favorite with the given name.
func Delete(dir, name string) error {
	favs, err := Load(dir)
	if err != nil {
		return err
	}
	for i := range favs {
		if favs[i].Name == name {
			return legacyWrite(dir, append(favs[:i:i], favs[i+1:]...))
		}
	}
	return ErrNotFound
}

func legacyWrite(dir string, favs []Favorite) error {
	return svcconf.WriteAtomic(legacyPath(dir), func(w io.Writer) error {
		return toml.NewEncoder(w).Encode(v1File{Favorites: favs})
	})
}
