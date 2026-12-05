package favorites

import "strings"

// maxSlugLen caps an id made from a name, in bytes (a slug is ASCII).
const maxSlugLen = 48

// Slug makes a SQL-safe id from a favorite name: lower case, each run of
// characters outside [a-z0-9] becomes "_", leading and trailing "_" are
// trimmed, and the result is cut to 48 bytes. An empty result is "fav", and
// one that starts with a digit gets an "f_" prefix.
func Slug(name string) string {
	var b strings.Builder
	under := false
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			under = false
			continue
		}
		if !under {
			b.WriteByte('_')
			under = true
		}
	}
	s := strings.Trim(b.String(), "_")
	if len(s) > maxSlugLen {
		s = strings.TrimRight(s[:maxSlugLen], "_")
	}
	switch {
	case s == "":
		return "fav"
	case s[0] >= '0' && s[0] <= '9':
		return "f_" + s
	}
	return s
}
