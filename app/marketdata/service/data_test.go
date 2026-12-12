package service

import (
	"testing"
	"time"
)

func TestTTLUntilClose(t *testing.T) {
	cases := []struct {
		tz   string
		now  string
		want time.Duration
	}{
		// Crypto at 10:00 UTC: closed at midnight, next close in 14 h.
		{"UTC", "2026-12-12T10:00:00Z", 14 * time.Hour},
		// Right after midnight UTC: refresh often in case the candle is late.
		{"UTC", "2026-12-12T01:00:00Z", afterCloseRefresh},
		// Stocks at 11:00 New York: last close yesterday 16:00, next in 5 h.
		{"America/New_York", "2026-12-11T16:00:00Z", 5 * time.Hour},
		// Stocks at 17:00 New York: just closed.
		{"America/New_York", "2026-12-11T22:00:00Z", afterCloseRefresh},
	}
	for _, c := range cases {
		now, _ := time.Parse(time.RFC3339, c.now)
		if got := ttlUntilClose(c.tz, now); got != c.want {
			t.Errorf("ttlUntilClose(%s, %s) = %v, want %v", c.tz, c.now, got, c.want)
		}
	}
}

func TestResolveFieldPaths(t *testing.T) {
	doc := map[string]any{"earnings": []any{map[string]any{"surprise_prc": "4.2"}}}
	if v, ok := resolve(doc, "earnings.0.surprise_prc"); !ok || v != 4.2 {
		t.Errorf("resolve = %v %v", v, ok)
	}
	if _, ok := resolve(doc, "earnings.3.surprise_prc"); ok {
		t.Error("out of range index resolved")
	}
}
