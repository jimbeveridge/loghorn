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
