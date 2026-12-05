package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jimbeveridge/loghorn/internal/config"
	"github.com/jimbeveridge/loghorn/internal/duckstore"
	"github.com/jimbeveridge/loghorn/internal/sock"
)

// storageLines are status's lines on serve's archive: its size against the
// cap and keep days, then each producer the cap evicted files of since serve
// started. "" when serve has no archive (a memory store, or a serve older
// than /api/storage) or doesn't answer.
func storageLines(socket string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://loghorn/api/storage", nil)
	if err != nil {
		return ""
	}
	resp, err := sock.Client(socket).Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var u duckstore.Usage
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&u) != nil {
		return ""
	}
	var b strings.Builder
	limit := "(no cap)"
	if u.Cap > 0 {
		limit = "of " + config.FormatSize(u.Cap)
	}
	fmt.Fprintf(&b, "storage: %s %s, %d days\n", config.FormatSize(u.Bytes), limit, u.KeepDays)
	for _, p := range u.Producers {
		if p.Capped {
			since := time.Unix(int64(p.Oldest)*86400, 0).UTC().Format("2006-01-02")
			fmt.Fprintf(&b, "  %s/%s: since %s (cap)\n", p.App, p.Service, since)
		}
	}
	return b.String()
}
