// Package ids makes random identifiers and formats API times.
package ids

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

// New returns prefix_ followed by 20 random hex characters.
func New(prefix string) string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

// TimeLayout is RFC 3339 in UTC with milliseconds, e.g. 2026-12-12T15:00:00.480Z.
const TimeLayout = "2006-01-02T15:04:05.000Z"

// FormatTime formats t for the API.
func FormatTime(t time.Time) string { return t.UTC().Format(TimeLayout) }
