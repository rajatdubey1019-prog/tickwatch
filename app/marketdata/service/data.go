package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // exchange time zones on any host

	"github.com/rajatdubey1019-prog/tickwatch/app/condition"
	"github.com/rajatdubey1019-prog/tickwatch/app/indicator"
)

// Fundamentals must be no older than one day.
const fundamentalsTTL = 6 * time.Hour

// Daily answers change once a day: they stay cached until the next daily
// close, except in the hours right after a close, when they are refreshed
// often in case the new candle is published late.
const (
	afterCloseWindow  = 3 * time.Hour
	afterCloseRefresh = 5 * time.Minute
)

// dailyTTL is how long a daily answer stays fresh, from its exchange time zone.
func dailyTTL(body []byte) time.Duration {
	var resp struct {
		Meta struct {
			ExchangeTimezone string `json:"exchange_timezone"`
		} `json:"meta"`
	}
	_ = json.Unmarshal(body, &resp)
	return ttlUntilClose(resp.Meta.ExchangeTimezone, time.Now())
}

func ttlUntilClose(tz string, now time.Time) time.Duration {
	last := lastClose(tz, now)
	if now.Sub(last) < afterCloseWindow {
		return afterCloseRefresh
	}
	return max(last.Add(24*time.Hour).Sub(now), afterCloseRefresh)
}

// lastClose is the most recent daily close: midnight UTC for crypto and
// forex, 16:00 exchange time for stocks.
func lastClose(tz string, now time.Time) time.Time {
	loc, err := time.LoadLocation(tz)
	if tz == "" || tz == "UTC" || err != nil {
		return now.UTC().Truncate(24 * time.Hour)
	}
	local := now.In(loc)
	c := time.Date(local.Year(), local.Month(), local.Day(), 16, 0, 0, 0, loc)
	if local.Before(c) {
		c = c.AddDate(0, 0, -1)
	}
	return c
}

// DayCandle is one closed daily candle.
type DayCandle struct {
	Date  string
	Close float64
}

// DailyCandles returns up to n closed daily candles, oldest first. Today's
// candle is dropped while it is still open.
func (c *Client) DailyCandles(ctx context.Context, symbol string, n int) ([]DayCandle, error) {
	q := url.Values{"symbol": {symbol}, "interval": {"1day"}, "outputsize": {strconv.Itoa(n + 2)}}
	body, err := c.GetFor(ctx, "time_series", q, dailyTTL)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Meta struct {
			ExchangeTimezone string `json:"exchange_timezone"`
		} `json:"meta"`
		Values []struct {
			Datetime string `json:"datetime"`
			Close    string `json:"close"`
		} `json:"values"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("time_series %s: %w", symbol, err)
	}
	open := openDate(resp.Meta.ExchangeTimezone, time.Now())
	out := make([]DayCandle, 0, len(resp.Values))
	for _, v := range resp.Values {
		date := v.Datetime
		if len(date) > 10 {
			date = date[:10]
		}
		if date >= open {
			continue
		}
		f, err := strconv.ParseFloat(v.Close, 64)
		if err != nil {
			continue
		}
		out = append(out, DayCandle{Date: date, Close: f})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out, nil
}

// openDate is the first date whose daily candle may still be open.
// Crypto and forex days end at midnight UTC; stock days at the close.
func openDate(tz string, now time.Time) string {
	loc, err := time.LoadLocation(tz)
	if tz == "" || tz == "UTC" || err != nil {
		return now.UTC().Format(time.DateOnly)
	}
	local := now.In(loc)
	today := local.Format(time.DateOnly)
	if local.Hour() < 16 || local.Hour() == 16 && local.Minute() < 15 {
		return today
	}
	return local.AddDate(0, 0, 1).Format(time.DateOnly)
}

// IndicatorSeries returns an API indicator's values by candle date.
func (c *Client) IndicatorSeries(ctx context.Context, symbol string, spec condition.IndicatorSpec, n int) (map[string]float64, error) {
	q := url.Values{"symbol": {symbol}, "interval": {spec.Interval}, "outputsize": {strconv.Itoa(n + 5)}}
	for k, v := range spec.Params {
		q.Set(k, v)
	}
	body, err := c.GetFor(ctx, spec.Name, q, dailyTTL)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Values []json.RawMessage `json:"values"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("%s %s: %w", spec.Name, symbol, err)
	}
	out := make(map[string]float64, len(resp.Values))
	output := spec.Output
	for _, raw := range resp.Values {
		fields, order, err := orderedFields(raw)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", spec.Name, symbol, err)
		}
		if output == "" {
			output = defaultOutput(spec.Name, order)
		}
		s, ok := fields[output]
		if !ok {
			return nil, &APIError{Code: http.StatusBadRequest, Message: fmt.Sprintf("indicator %s has no output %q; outputs: %s", spec.Name, output, strings.Join(order[1:], ", "))}
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			continue
		}
		date := fields["datetime"]
		if len(date) > 10 {
			date = date[:10]
		}
		out[date] = f
	}
	return out, nil
}

func defaultOutput(name string, order []string) string {
	for _, k := range order {
		if k == name {
			return k
		}
	}
	for _, k := range order {
		if k != "datetime" {
			return k
		}
	}
	return name
}

// orderedFields decodes a flat JSON object keeping its key order.
func orderedFields(raw json.RawMessage) (map[string]string, []string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, nil, fmt.Errorf("value is not an object")
	}
	fields := map[string]string{}
	var order []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		key, _ := tok.(string)
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, nil, err
		}
		fields[key] = fmt.Sprint(v)
		order = append(order, key)
	}
	return fields, order, nil
}

// Field resolves "<endpoint>.<path>" for symbol. A path missing from the
// answer, or an endpoint that has no data for the symbol, is (0, false, nil).
func (c *Client) Field(ctx context.Context, symbol, path string) (float64, bool, error) {
	endpoint, rest, _ := strings.Cut(path, ".")
	body, err := c.Get(ctx, endpoint, url.Values{"symbol": {symbol}}, fundamentalsTTL)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Code != http.StatusTooManyRequests {
			return 0, false, nil
		}
		return 0, false, err
	}
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		return 0, false, nil
	}
	if v, ok := resolve(doc, rest); ok {
		return v, true, nil
	}
	// "statistics.valuations_metrics.x" lives under the endpoint's own key.
	if m, ok := doc.(map[string]any); ok {
		if v, ok := resolve(m[endpoint], rest); ok {
			return v, true, nil
		}
	}
	return 0, false, nil
}

func resolve(doc any, path string) (float64, bool) {
	cur := doc
	for _, seg := range strings.Split(path, ".") {
		switch node := cur.(type) {
		case map[string]any:
			cur = node[seg]
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(node) {
				return 0, false
			}
			cur = node[i]
		default:
			return 0, false
		}
	}
	switch v := cur.(type) {
	case float64:
		return v, true
	case string:
		f, err := strconv.ParseFloat(v, 64)
		return f, err == nil
	}
	return 0, false
}

// Candles returns up to n closed intraday candles, oldest first, for warm-up.
func (c *Client) Candles(ctx context.Context, symbol, interval string, n int) ([]indicator.Candle, error) {
	d, ok := indicator.Duration(interval)
	if !ok {
		return nil, fmt.Errorf("unsupported interval %q", interval)
	}
	q := url.Values{"symbol": {symbol}, "interval": {interval}, "outputsize": {strconv.Itoa(n)}, "timezone": {"UTC"}}
	body, err := c.Get(ctx, "time_series", q, 0)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Values []struct {
			Datetime string `json:"datetime"`
			Open     string `json:"open"`
			High     string `json:"high"`
			Low      string `json:"low"`
			Close    string `json:"close"`
		} `json:"values"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("time_series %s %s: %w", symbol, interval, err)
	}
	now := time.Now()
	out := make([]indicator.Candle, 0, len(resp.Values))
	for _, v := range resp.Values {
		start, err := time.ParseInLocation(time.DateTime, v.Datetime, time.UTC)
		if err != nil || start.Add(d).After(now) {
			continue
		}
		var cd indicator.Candle
		cd.Start = start
		var e1, e2, e3, e4 error
		cd.Open, e1 = strconv.ParseFloat(v.Open, 64)
		cd.High, e2 = strconv.ParseFloat(v.High, 64)
		cd.Low, e3 = strconv.ParseFloat(v.Low, 64)
		cd.Close, e4 = strconv.ParseFloat(v.Close, 64)
		if errors.Join(e1, e2, e3, e4) != nil {
			continue
		}
		out = append(out, cd)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, nil
}
