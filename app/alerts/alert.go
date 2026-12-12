// Package alerts holds the alert model shared by its controller, service and repository.
package alerts

import (
	"encoding/json"
	"time"

	"github.com/rajatdubey1019-prog/tickwatch/app/platform/ids"
)

// Alert is one firing of a rule for one symbol.
type Alert struct {
	ID     string
	UserID string
	RuleID string
	Symbol string
	// TriggeredAt is the time of the tick or candle that fired the rule.
	TriggeredAt time.Time
	// ReceivedAt is when the engine received that tick or candle.
	ReceivedAt time.Time
	// DetectedAt is when the engine evaluated it and fired.
	DetectedAt time.Time
	Values     map[string]float64
}

// MarshalJSON writes times as RFC 3339 UTC with milliseconds.
func (a Alert) MarshalJSON() ([]byte, error) {
	values := a.Values
	if values == nil {
		values = map[string]float64{}
	}
	received := a.ReceivedAt
	if received.IsZero() {
		received = a.DetectedAt
	}
	return json.Marshal(struct {
		ID          string             `json:"alert_id"`
		RuleID      string             `json:"rule_id"`
		Symbol      string             `json:"symbol"`
		TriggeredAt string             `json:"triggered_at"`
		ReceivedAt  string             `json:"received_at"`
		DetectedAt  string             `json:"detected_at"`
		Values      map[string]float64 `json:"values"`
	}{a.ID, a.RuleID, a.Symbol, ids.FormatTime(a.TriggeredAt), ids.FormatTime(received), ids.FormatTime(a.DetectedAt), values})
}
