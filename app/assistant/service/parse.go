// Package service turns a plain-language request such as "alert me when BTC
// crosses 100k" into a rule. It is a deterministic parser, not a language
// model: it recognises symbols, a metric, a comparison and a number, and
// says exactly what it could not find.
package service

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Draft is a parsed request: a rule body for the rules API and its summary.
type Draft struct {
	Body    []byte
	Summary string
}

var symbolAliases = []struct {
	pattern *regexp.Regexp
	symbol  string
}{
	{regexp.MustCompile(`\b(btc|bitcoin)\b`), "BTC/USD"},
	{regexp.MustCompile(`\b(eth|ether|ethereum)\b`), "ETH/USD"},
	{regexp.MustCompile(`\b(sol|solana)\b`), "SOL/USD"},
	{regexp.MustCompile(`\b(eur|euro)\b`), "EUR/USD"},
	{regexp.MustCompile(`\b(gbp|pound|cable)\b`), "GBP/USD"},
	{regexp.MustCompile(`\b(jpy|yen)\b`), "USD/JPY"},
	{regexp.MustCompile(`\b(gold|xau)\b`), "XAU/USD"},
}

var (
	pairPattern   = regexp.MustCompile(`\b([A-Za-z]{3})\s*/\s*([A-Za-z]{3})\b`)
	tickerPattern = regexp.MustCompile(`\b[A-Z]{1,5}\b`)
	numberPattern = regexp.MustCompile(`(-?\d[\d,]*(?:\.\d+)?)\s*(k|m)?\b`)
	periodPattern = regexp.MustCompile(`\b(\d{1,3})\s*(?:-?\s*(?:period|day|bar))?\b`)
	intervalWords = []struct {
		pattern  *regexp.Regexp
		interval string
	}{
		{regexp.MustCompile(`\b(1\s*-?\s*min(ute)?s?|one minute)\b`), "1min"},
		{regexp.MustCompile(`\b(5\s*-?\s*min(ute)?s?|five minute)\b`), "5min"},
		{regexp.MustCompile(`\b(15\s*-?\s*min(ute)?s?|fifteen minute)\b`), "15min"},
		{regexp.MustCompile(`\b(30\s*-?\s*min(ute)?s?|thirty minute)\b`), "30min"},
		{regexp.MustCompile(`\b(1\s*-?\s*h(our)?|hourly|one hour)\b`), "1h"},
		{regexp.MustCompile(`\b(daily|1\s*-?\s*day|day chart)\b`), "1day"},
	}
	// Ordered: the first match wins, so downward crossings come before the
	// bare "crosses", and crossings before plain comparisons.
	operatorWords = []struct {
		pattern *regexp.Regexp
		op      string
		words   string
	}{
		{regexp.MustCompile(`\b(cross(es|ing)? (below|under)|breaks? (below|down)|drops? (below|under)|falls? (below|under)|dips? (below|under))\b`), "crosses_below", "crossing below"},
		{regexp.MustCompile(`\b(cross(es|ing)? (above|over)|breaks? (above|out|through)|goes above|rises above|moves above|crosses)\b`), "crosses_above", "crossing above"},
		{regexp.MustCompile(`(\b(above|over|greater than|higher than|more than|exceeds?)\b|>)`), "gt", "above"},
		{regexp.MustCompile(`(\b(below|under|less than|lower than)\b|<)`), "lt", "below"},
	}
	stopTickers = map[string]bool{"I": true, "A": true, "RSI": true, "SMA": true, "EMA": true, "MACD": true, "ROC": true, "EPS": true,
		"USD": true, "AND": true, "OR": true, "ME": true, "WHEN": true, "IF": true, "UP": true, "OK": true}
)

type metric struct {
	name   string // "" means price
	output string
	words  string
}

// Parse reads text and returns a rule body, or an error that says what to add.
func Parse(text string) (*Draft, error) {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return nil, fmt.Errorf(`describe the alert, for example "alert me when BTC crosses 100k"`)
	}
	lower := strings.ToLower(raw)

	symbols := findSymbols(raw, lower)
	if len(symbols) == 0 {
		return nil, fmt.Errorf(`I could not find a market. Name one, for example BTC, ETH, EUR/USD or a stock ticker like AAPL`)
	}

	if strings.Contains(lower, "earning") || strings.Contains(lower, "eps") || strings.Contains(lower, "surprise") {
		return earningsDraft(raw, lower, symbols)
	}

	// The left side is whatever is named before the comparison word.
	op, opWords, opStart, opAt := findOperator(lower)
	leftText := lower
	if op != "" {
		leftText = lower[:opStart]
	}
	m := findMetric(leftText)
	if m.name == "" && (strings.Contains(lower, "oversold") || strings.Contains(lower, "overbought")) {
		m = metric{name: "rsi", words: "RSI"}
	}
	if op == "" && m.name == "roc" {
		// "BTC dips 3%" or "ETH jumps 5% in an hour": a change, signed by its direction.
		if v, ok := findValue(lower); ok {
			interval := findInterval(lower, m)
			op, words, level := "gt", "above", v
			if dipPattern.MatchString(lower) {
				op, words, level = "lt", "below", -abs(v)
			}
			return finish(raw, symbols, operand(m, interval, 0), op, describeMetric(m, interval), words,
				map[string]any{"value": level}, strconv.FormatFloat(level, 'f', -1, 64))
		}
	}
	if op == "" {
		if m.name == "rsi" && strings.Contains(lower, "oversold") {
			op, opWords, opAt = "lt", "below", len(lower)
		} else if m.name == "rsi" && strings.Contains(lower, "overbought") {
			op, opWords, opAt = "gt", "above", len(lower)
		} else {
			return nil, fmt.Errorf(`I could not tell the direction. Say "crosses above", "drops below", "above" or "below"`)
		}
	}
	interval := findInterval(lower, m)

	left := operand(m, interval, periodBefore(lower, m, min(opStart, opAt)))
	var right any
	rightWords := ""
	afterOp := lower[min(opAt, len(lower)):]
	if rm := findMetric(afterOp); rm.name != "" {
		right = operand(rm, interval, periodAfter(afterOp, rm))
		rightWords = describeMetric(rm, interval)
	} else if v, ok := findValue(afterOp); ok {
		right = map[string]any{"value": v}
		rightWords = strconv.FormatFloat(v, 'f', -1, 64)
	} else if m.name == "rsi" && (strings.Contains(lower, "oversold") || strings.Contains(lower, "overbought")) {
		level := 30.0
		if strings.Contains(lower, "overbought") {
			level = 70
		}
		right = map[string]any{"value": level}
		rightWords = strconv.FormatFloat(level, 'f', -1, 64)
	} else {
		return nil, fmt.Errorf(`I could not find the level. Add a number, for example "crosses 100k" or "below 1.07"`)
	}

	return finish(raw, symbols, left, op, describeMetric(m, interval), opWords, right, rightWords)
}

var dipPattern = regexp.MustCompile(`\b(dip|dips|drop|drops|fall|falls|down|dump|dumps|loses?)\b`)

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func finish(raw string, symbols []string, left any, op, leftWords, opWords string, right any, rightWords string) (*Draft, error) {
	body, err := json.Marshal(map[string]any{
		"name":      raw,
		"symbols":   symbols,
		"condition": map[string]any{"left": left, "op": op, "right": right},
	})
	if err != nil {
		return nil, err
	}
	summary := fmt.Sprintf("%s %s %s %s", strings.Join(symbols, ", "), leftWords, opWords, rightWords)
	return &Draft{Body: body, Summary: strings.TrimSpace(summary)}, nil
}

func earningsDraft(raw, lower string, symbols []string) (*Draft, error) {
	field, words := "earnings.earnings.0.surprise_prc", "latest earnings surprise %"
	if !strings.Contains(lower, "surprise") && !strings.Contains(lower, "%") {
		// "earnings beat": actual EPS above estimate on the latest report.
		body, _ := json.Marshal(map[string]any{"name": raw, "symbols": symbols, "condition": map[string]any{
			"left": map[string]any{"field": "earnings.earnings.0.eps_actual"}, "op": "gt",
			"right": map[string]any{"field": "earnings.earnings.0.eps_estimate"}}})
		return &Draft{Body: body, Summary: strings.Join(symbols, ", ") + " latest EPS above estimate"}, nil
	}
	op, opWords, _, opAt := findOperator(lower)
	if op == "" || op == "crosses_above" {
		op, opWords = "gt", "above"
	}
	if op == "crosses_below" {
		op, opWords = "lt", "below"
	}
	v, ok := findValue(lower[min(opAt, len(lower)):])
	if !ok {
		return nil, fmt.Errorf(`I could not find the surprise level. Say for example "earnings surprise above 5%%"`)
	}
	body, _ := json.Marshal(map[string]any{"name": raw, "symbols": symbols, "condition": map[string]any{
		"left": map[string]any{"field": field}, "op": op, "right": map[string]any{"value": v}}})
	return &Draft{Body: body, Summary: fmt.Sprintf("%s %s %s %v", strings.Join(symbols, ", "), words, opWords, v)}, nil
}

func findSymbols(raw, lower string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, m := range pairPattern.FindAllStringSubmatch(raw, -1) {
		add(strings.ToUpper(m[1]) + "/" + strings.ToUpper(m[2]))
	}
	if len(out) > 0 {
		return out
	}
	for _, a := range symbolAliases {
		if a.pattern.MatchString(lower) {
			add(a.symbol)
		}
	}
	for _, t := range tickerPattern.FindAllString(raw, -1) {
		if !stopTickers[t] && len(t) >= 2 && !isAlias(strings.ToLower(t)) {
			add(t)
		}
	}
	return out
}

func isAlias(word string) bool {
	for _, a := range symbolAliases {
		if a.pattern.MatchString(word) {
			return true
		}
	}
	return false
}

func findMetric(s string) metric {
	switch {
	case strings.Contains(s, "rsi"):
		return metric{name: "rsi", words: "RSI"}
	case strings.Contains(s, "macd"):
		return metric{name: "macd", words: "MACD"}
	case strings.Contains(s, "bollinger") || strings.Contains(s, "upper band"):
		return metric{name: "bbands", output: "upper_band", words: "upper Bollinger band"}
	case strings.Contains(s, "lower band"):
		return metric{name: "bbands", output: "lower_band", words: "lower Bollinger band"}
	case strings.Contains(s, "ema") || strings.Contains(s, "exponential"):
		return metric{name: "ema", words: "EMA"}
	case strings.Contains(s, "sma") || strings.Contains(s, "moving average") || strings.Contains(s, "average"):
		return metric{name: "sma", words: "SMA"}
	case strings.Contains(s, "change") || strings.Contains(s, "roc") || strings.Contains(s, "dip") || strings.Contains(s, "pump"):
		return metric{name: "roc", words: "change %"}
	}
	return metric{words: "price"}
}

func findOperator(s string) (op, words string, start, end int) {
	for _, o := range operatorWords {
		if loc := o.pattern.FindStringIndex(s); loc != nil {
			return o.op, o.words, loc[0], loc[1]
		}
	}
	return "", "", len(s), len(s)
}

func findInterval(s string, m metric) string {
	for _, iv := range intervalWords {
		if iv.pattern.MatchString(s) {
			return iv.interval
		}
	}
	if m.name == "roc" && strings.Contains(s, "dip") {
		return "1h"
	}
	return "5min"
}

// findValue reads the first number, with k and m suffixes and % ignored.
func findValue(s string) (float64, bool) {
	for _, m := range numberPattern.FindAllStringSubmatch(s, -1) {
		v, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", ""), 64)
		if err != nil {
			continue
		}
		switch m[2] {
		case "k":
			v *= 1e3
		case "m":
			v *= 1e6
		}
		return v, true
	}
	return 0, false
}

// periodBefore reads "rsi 14" or "20 sma" style periods on the left side.
func periodBefore(s string, m metric, opAt int) int {
	if m.name == "" {
		return 0
	}
	return periodAfter(s[:min(opAt, len(s))], m)
}

func periodAfter(s string, m metric) int {
	idx := strings.Index(s, strings.ToLower(strings.Fields(m.words)[0]))
	if m.name == "bbands" || m.name == "macd" || idx < 0 {
		return 0
	}
	window := s[max(0, idx-8):min(len(s), idx+len(m.words)+8)]
	for _, p := range periodPattern.FindAllStringSubmatch(window, -1) {
		n, _ := strconv.Atoi(p[1])
		if n >= 2 && n <= 200 && !strings.Contains(window, p[1]+"min") && !strings.Contains(window, p[1]+" min") {
			return n
		}
	}
	return 0
}

func operand(m metric, interval string, period int) map[string]any {
	if m.name == "" {
		return map[string]any{"price": map[string]any{}}
	}
	ind := map[string]any{"name": m.name, "interval": interval}
	switch {
	case period > 0:
		ind["time_period"] = period
	case m.name == "rsi":
		ind["time_period"] = 14
	case m.name == "sma" || m.name == "ema" || m.name == "bbands":
		ind["time_period"] = 20
	case m.name == "roc" && interval == "1h":
		ind["time_period"] = 24
	case m.name == "roc":
		ind["time_period"] = 12
	}
	if m.output != "" {
		ind["output"] = m.output
	}
	return map[string]any{"indicator": ind}
}

func describeMetric(m metric, interval string) string {
	if m.name == "" {
		return "price"
	}
	return m.words + " (" + interval + ")"
}
