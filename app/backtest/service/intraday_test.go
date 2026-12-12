package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/rajatdubey1019-prog/tickwatch/app/condition"
	"github.com/rajatdubey1019-prog/tickwatch/app/indicator"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/apierr"
	"github.com/rajatdubey1019-prog/tickwatch/app/rules"
)

var t0 = time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)

type fakeCandles map[string][]float64 // interval -> closes

func (f fakeCandles) Candles(_ context.Context, _, interval string, n int) ([]indicator.Candle, error) {
	d, _ := indicator.Duration(interval)
	closes := f[interval]
	out := make([]indicator.Candle, len(closes))
	for i, c := range closes {
		out[i] = indicator.Candle{Start: t0.Add(time.Duration(i) * d), Open: c, High: c, Low: c, Close: c}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out, nil
}

func rule(t *testing.T, cond string) *rules.Rule {
	t.Helper()
	c, err := condition.Parse(json.RawMessage(cond))
	if err != nil {
		t.Fatal(err)
	}
	return &rules.Rule{ID: "r1", Symbols: []string{"BTC/USD"}, Kind: c.Kind, Compiled: c}
}

func TestPriceCrossingFiresOnTheRightBars(t *testing.T) {
	s := NewIntraday(fakeCandles{"5min": {99, 99, 101, 102, 98, 103}})
	got, _, err := s.Run(context.Background(), rule(t, `{"left": {"price": {}}, "op": "crosses_above", "right": {"value": 100}}`), "5min", 5)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"2026-12-11T15:10:00.000Z", "2026-12-11T15:25:00.000Z"}
	if len(got) != len(want) {
		t.Fatalf("got %d alerts %+v, want %v", len(got), got, want)
	}
	for i, a := range got {
		if a.TriggeredAt != want[i] {
			t.Errorf("alert %d at %s, want %s", i, a.TriggeredAt, want[i])
		}
	}
}

func TestSummaryExplainsAnAlwaysTrueRule(t *testing.T) {
	// True before and throughout the window: it never turns true inside it.
	s := NewIntraday(fakeCandles{"5min": {5, 6, 7, 6, 8}})
	got, sums, err := s.Run(context.Background(), rule(t, `{"left": {"price": {}}, "op": "gt", "right": {"value": 1}}`), "5min", 4)
	if err != nil {
		t.Fatal(err)
	}
	want := Summary{Symbol: "BTC/USD", Bars: 4, TrueBars: 4, TrueBeforeWindow: true,
		From: "2026-12-11T15:05:00.000Z", To: "2026-12-11T15:20:00.000Z", PriceMin: 6, PriceMax: 8}
	if len(got) != 0 || len(sums) != 1 || sums[0] != want {
		t.Fatalf("alerts %+v summaries %+v, want none and %+v", got, sums, want)
	}
}

func TestCoarserIndicatorUsesItsOwnBars(t *testing.T) {
	// 15min SMA(2) is 100 after the second 15min bar closes (15:30); price
	// crosses above it on the 5min bar starting 15:30.
	s := NewIntraday(fakeCandles{
		"5min":  {100, 100, 100, 100, 100, 100, 99, 101, 101},
		"15min": {100, 100, 100},
	})
	got, _, err := s.Run(context.Background(), rule(t, `{"left": {"price": {}}, "op": "crosses_above", "right": {"indicator": {"name": "sma", "interval": "15min", "time_period": 2}}}`), "5min", 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].TriggeredAt != "2026-12-11T15:35:00.000Z" {
		t.Fatalf("got %+v, want one alert at 15:35", got)
	}
}

func TestRejectsWhatItCannotReplay(t *testing.T) {
	s := NewIntraday(fakeCandles{})
	cases := map[string]struct{ cond, interval string }{
		"finer indicator than bars": {`{"left": {"indicator": {"name": "rsi", "interval": "1min"}}, "op": "lt", "right": {"value": 30}}`, "5min"},
		"daily rule":                {`{"left": {"indicator": {"name": "rsi", "interval": "1day"}}, "op": "lt", "right": {"value": 30}}`, "5min"},
		"unknown interval":          {`{"left": {"price": {}}, "op": "gt", "right": {"value": 1}}`, "2min"},
	}
	for name, c := range cases {
		_, _, err := s.Run(context.Background(), rule(t, c.cond), c.interval, 10)
		if status, _ := apierr.Status(err); status != 400 {
			t.Errorf("%s: err = %v, want a 400", name, err)
		}
	}
}
