// Package service evaluates rules on daily candles and fundamentals from the
// REST API: backtests over the last N trading days.
package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/rajatdubey1019-prog/tickwatch/app/condition"
	mdservice "github.com/rajatdubey1019-prog/tickwatch/app/marketdata/service"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/apierr"
	"github.com/rajatdubey1019-prog/tickwatch/app/rules"
)

// MarketData is the daily data the service reads.
type MarketData interface {
	DailyCandles(ctx context.Context, symbol string, n int) ([]mdservice.DayCandle, error)
	IndicatorSeries(ctx context.Context, symbol string, spec condition.IndicatorSpec, n int) (map[string]float64, error)
	Field(ctx context.Context, symbol, path string) (float64, bool, error)
}

// RuleGetter finds a user's rule.
type RuleGetter interface {
	Get(ctx context.Context, userID, ruleID string) (*rules.Rule, error)
}

// Service runs daily evaluations.
type Service struct {
	md    MarketData
	rules RuleGetter
}

// New returns the daily service.
func New(md MarketData, rules RuleGetter) *Service { return &Service{md: md, rules: rules} }

// Alert is one backtest firing; TriggeredAt is the candle's date.
type Alert struct {
	Symbol      string             `json:"symbol"`
	TriggeredAt string             `json:"triggered_at"`
	Values      map[string]float64 `json:"values"`
}

// MaxDays bounds a backtest window.
const MaxDays = 365

// Backtest returns what the rule would have fired over the last days trading days.
func (s *Service) Backtest(ctx context.Context, userID, ruleID string, days int) ([]Alert, error) {
	if days < 1 || days > MaxDays {
		return nil, apierr.BadRequest("days: must be from 1 to %d, got %d", MaxDays, days)
	}
	rule, err := s.rules.Get(ctx, userID, ruleID)
	if err != nil {
		return nil, err
	}
	for _, spec := range rule.Compiled.Indicators {
		if spec.Interval != condition.DailyInterval {
			return nil, apierr.BadRequest("backtest runs on daily candles, but this rule uses %s; use interval 1day", spec.Key)
		}
	}
	results := make([][]Alert, len(rule.Symbols))
	errs := make([]error, len(rule.Symbols))
	var wg sync.WaitGroup
	for i, sym := range rule.Symbols {
		wg.Add(1)
		go func(i int, sym string) {
			defer wg.Done()
			results[i], errs[i] = s.backtestSymbol(ctx, rule, sym, days)
		}(i, sym)
	}
	wg.Wait()
	out := []Alert{}
	for i, list := range results {
		if errs[i] != nil {
			return nil, upstream(rule.Symbols[i], errs[i])
		}
		out = append(out, list...)
	}
	return out, nil
}

func (s *Service) backtestSymbol(ctx context.Context, rule *rules.Rule, symbol string, days int) ([]Alert, error) {
	// One extra candle before the window seeds crossings and the active flag.
	candles, err := s.md.DailyCandles(ctx, symbol, days+1)
	if err != nil {
		return nil, err
	}
	env := &dayEnv{indicators: map[string]map[string]float64{}, fields: map[string]fieldValue{}}
	for _, spec := range rule.Compiled.Indicators {
		series, err := s.md.IndicatorSeries(ctx, symbol, spec, days+1)
		if err != nil {
			return nil, err
		}
		env.indicators[spec.Key] = series
	}
	for _, path := range rule.Compiled.Fields {
		v, ok, err := s.md.Field(ctx, symbol, path)
		if err != nil {
			return nil, err
		}
		env.fields[path] = fieldValue{v: v, ok: ok}
	}
	start := max(len(candles)-days, 0)
	var st condition.State
	var out []Alert
	for i, c := range candles {
		env.candle = c
		fired, values := rule.Compiled.Evaluate(env, &st)
		if fired && i >= start {
			out = append(out, Alert{Symbol: symbol, TriggeredAt: c.Date, Values: values})
		}
	}
	return out, nil
}

func upstream(symbol string, err error) error {
	var apiErr *mdservice.APIError
	if errors.As(err, &apiErr) {
		if apiErr.Code == http.StatusBadRequest || apiErr.Code == http.StatusNotFound {
			return apierr.BadRequest("symbol %s: %s", symbol, apiErr.Message)
		}
		return apierr.Upstream("symbol %s: market data error %d: %s", symbol, apiErr.Code, apiErr.Message)
	}
	var e *apierr.Error
	if errors.As(err, &e) {
		return err
	}
	return fmt.Errorf("symbol %s: %w", symbol, err)
}

type fieldValue struct {
	v  float64
	ok bool
}

// dayEnv reads operand values on one daily candle.
type dayEnv struct {
	candle     mdservice.DayCandle
	indicators map[string]map[string]float64
	fields     map[string]fieldValue
}

func (e *dayEnv) Price() (float64, bool) { return e.candle.Close, true }

func (e *dayEnv) Indicator(spec condition.IndicatorSpec) (float64, bool) {
	v, ok := e.indicators[spec.Key][e.candle.Date]
	return v, ok
}

func (e *dayEnv) Field(path string) (float64, bool) {
	f := e.fields[path]
	return f.v, f.ok
}
