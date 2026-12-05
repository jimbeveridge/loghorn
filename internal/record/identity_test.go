package record

import (
	"encoding/json"
	"testing"
)

func TestIdentityResourceFirst(t *testing.T) {
	for _, c := range []struct {
		fields map[string]any
		want   string
	}{
		{map[string]any{"otel.resource.host.name": "a", "host.name": "b"}, "a"},
		{map[string]any{"host.name": "b"}, "b"},
		{map[string]any{"host.name": json.Number("3")}, ""},
		{map[string]any{}, ""},
	} {
		if got := Identity(c.fields, AttrHost); got != c.want {
			t.Errorf("Identity(%v) = %q, want %q", c.fields, got, c.want)
		}
	}
}

func TestRepoURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://user:ghp_secret@github.com/me/shop.git":  "https://github.com/me/shop.git",
		"https://oauth2:tok@gitlab.com/me/shop.git?x=1#f": "https://gitlab.com/me/shop.git",
		"https://github.com/me/shop.git":                  "https://github.com/me/shop.git",
		"ssh://git@github.com:22/me/shop.git":             "ssh://github.com:22/me/shop.git",
		"git@github.com:me/shop.git":                      "git@github.com:me/shop.git",
		"/srv/git/shop.git":                               "/srv/git/shop.git",
		"https://u:p%zz@host/me/shop.git":                 "https://host/me/shop.git",
		"https://u:pa/ss@host/p":                          "https://host/p",
		"https://u:p#x@host/p":                            "https://host/p",
		"":                                                "",
	} {
		if got := RepoURL(in); got != want {
			t.Errorf("RepoURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLaunchKey(t *testing.T) {
	k := LaunchKey("20261205T100000Z-ab12", "shop", "shop-api")
	if k != "launch:20261205T100000Z-ab12\x1fshop\x1fshop-api" {
		t.Fatalf("LaunchKey = %q", k)
	}
	if id := LaunchID(k); id != "20261205T100000Z-ab12" {
		t.Fatalf("LaunchID = %q", id)
	}
	if k == LaunchKey("20261205T100000Z-ab12", "shop-npm", "") {
		t.Fatal("two apps share a key")
	}
}
