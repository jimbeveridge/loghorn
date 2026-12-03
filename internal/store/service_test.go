package store

import (
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/record"
)

func TestStoreFallbackService(t *testing.T) {
	s := New(ModeHistorical, time.Time{})
	s.Add(rec("a", t0), time.Time{})
	s.SetFallbackApp("shop-api")
	s.Add(rec("a", t0), time.Time{})
	named := rec("a", t0)
	named.AppKey = "x"
	s.Add(named, time.Time{})
	recs := s.Records()
	want := []string{record.DefaultApp, "shop-api", "x"}
	for i, w := range want {
		if recs[i].AppKey != w {
			t.Errorf("recs[%d].Service = %q, want %q", i, recs[i].AppKey, w)
		}
	}
	(*Store)(nil).SetFallbackApp("a")
}
