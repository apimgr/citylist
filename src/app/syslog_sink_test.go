package app

import (
	"strings"
	"testing"
)

func TestFormatRFC5424(t *testing.T) {
	line := string(formatRFC5424(map[string]any{
		"time":  "2026-01-01T00:00:00Z",
		"level": "ERROR",
		"msg":   "request failed",
		"path":  "/api/v1/cities",
	}, "local0", "citylist", "error"))
	if !strings.HasPrefix(line, "<131>1 2026-01-01T00:00:00Z ") {
		t.Fatalf("invalid RFC 5424 priority or header: %q", line)
	}
	if !strings.Contains(line, "[citylist@32473 path=\"/api/v1/cities\"] request failed") {
		t.Fatalf("structured data or message missing: %q", line)
	}
}
