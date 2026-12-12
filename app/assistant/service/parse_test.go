package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rajatdubey1019-prog/tickwatch/app/condition"
)

func TestParsePhrases(t *testing.T) {
	cases := []struct {
		text    string
		symbols string
		cond    string // substring of the condition JSON
		summary string
	}{
		{"Alert me when BTC crosses 100k", "BTC/USD", `"op":"crosses_above","right":{"value":100000}`, "BTC/USD price crossing above 100000"},
		{"EUR/USD drops below 1.07", "EUR/USD", `"op":"crosses_below","right":{"value":1.07}`, "EUR/USD price crossing below 1.07"},
		{"tell me if ETH 5min RSI goes under 30", "ETH/USD", `"name":"rsi","time_period":14`, "ETH/USD RSI (5min) below 30"},
		{"bitcoin oversold on the 15 min", "BTC/USD", `"interval":"15min","name":"rsi"`, "BTC/USD RSI (15min) below 30"},
		{"AAPL above 200", "AAPL", `"op":"gt","right":{"value":200}`, "AAPL price above 200"},
		{"gold price crosses above sma 50 hourly", "XAU/USD", `"name":"sma","time_period":50`, "XAU/USD price crossing above SMA (1h)"},
		{"BTC dips 3% in an hour", "BTC/USD", `"op":"lt","right":{"value":-3}`, "BTC/USD change % (1h) below -3"},
		{"MSFT earnings surprise above 5%", "MSFT", `"field":"earnings.earnings.0.surprise_prc"`, "MSFT latest earnings surprise % above 5"},
		{"AAPL earnings beat", "AAPL", `"field":"earnings.earnings.0.eps_actual"`, "AAPL latest EPS above estimate"},
		{"ETH and SOL break above 4,500", "ETH/USD,SOL/USD", `"right":{"value":4500}`, "ETH/USD, SOL/USD price crossing above 4500"},
	}
	for _, c := range cases {
		d, err := Parse(c.text)
		if err != nil {
			t.Errorf("%q: %v", c.text, err)
			continue
		}
		var body struct {
			Symbols   []string        `json:"symbols"`
			Condition json.RawMessage `json:"condition"`
		}
		if err := json.Unmarshal(d.Body, &body); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(body.Symbols, ","); got != c.symbols {
			t.Errorf("%q: symbols %s, want %s", c.text, got, c.symbols)
		}
		if !strings.Contains(string(body.Condition), c.cond) {
			t.Errorf("%q: condition %s, want it to contain %s", c.text, body.Condition, c.cond)
		}
		if d.Summary != c.summary {
			t.Errorf("%q: summary %q, want %q", c.text, d.Summary, c.summary)
		}
		// Every draft must pass the engine's own validation.
		if _, err := condition.Parse(body.Condition); err != nil {
			t.Errorf("%q: draft fails validation: %v", c.text, err)
		}
	}
}

func TestParseSaysWhatIsMissing(t *testing.T) {
	for text, want := range map[string]string{
		"":                       "describe the alert",
		"tell me when it moons":  "could not find a market",
		"BTC 100k":               "could not tell the direction",
		"ETH crosses above soon": "could not find the level",
	} {
		_, err := Parse(text)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q) = %v, want an error containing %q", text, err, want)
		}
	}
}
