// Package service evaluates rules on daily candles and fundamentals from the
// REST API: backtests over the last N trading days.
package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"

	btsvc "github.com/rajatdubey1019-prog/tickwatch/app/backtest/service"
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
func (s *Service) Backtest(ctx context.Context, userID, ruleID string, days int) ([]Alert, []btsvc.Summary, error) {
	if days < 1 || days > MaxDays {
		return nil, nil, apierr.BadRequest("days: must be from 1 to %d, got %d", MaxDays, days)
	}
	rule, err := s.rules.Get(ctx, userID, ruleID)
	if err != nil {
		return nil, nil, err
	}
	for _, spec := range rule.Compiled.Indicators {
		if spec.Interval != condition.DailyInterval {
			return nil, nil, apierr.BadRequest("this rule uses %s, which daily candles cannot compute; backtest it on intraday bars with ?interval=%s&bars=500", spec.Key, spec.Interval)
		}
	}
	results := make([][]Alert, len(rule.Symbols))
	summaries := make([]btsvc.Summary, len(rule.Symbols))
	errs := make([]error, len(rule.Symbols))
	var wg sync.WaitGroup
	for i, sym := range rule.Symbols {
		wg.Add(1)
		go func(i int, sym string) {
			defer wg.Done()
			results[i], summaries[i], errs[i] = s.backtestSymbol(ctx, rule, sym, days)
		}(i, sym)
	}
	wg.Wait()
	out := []Alert{}
	for i, list := range results {
		if errs[i] != nil {
			return nil, nil, upstream(rule.Symbols[i], errs[i])
		}
		out = append(out, list...)
	}
	return out, summaries, nil
}

func (s *Service) backtestSymbol(ctx context.Context, rule *rules.Rule, symbol string, days int) ([]Alert, btsvc.Summary, error) {
	sum := btsvc.Summary{Symbol: symbol}
	// One extra candle before the window seeds crossings and the active flag.
	candles, env, err := s.load(ctx, rule, symbol, days+1)
	if err != nil {
		return nil, sum, err
	}
	start := max(len(candles)-days, 0)
	var st condition.State
	var out []Alert
	for i, c := range candles {
		env.candle = c
		fired, values := rule.Compiled.Evaluate(env, &st)
		if i < start {
			sum.TrueBeforeWindow = st.Active
			continue
		}
		sum.Add(c.Date, c.Close, st.Active)
		if fired {
			out = append(out, Alert{Symbol: symbol, TriggeredAt: c.Date, Values: values})
		}
	}
	return out, sum, nil
}

// State is a daily rule's memory for one symbol between live evaluations.
type State struct {
	LastDate string          `json:"last_date"`
	Cond     condition.State `json:"cond"`
}

// Fired is one live daily firing.
type Fired struct {
	Date   string
	Values map[string]float64
}

// Advance evaluates every closed daily candle newer than st.LastDate and
// returns the firings. A new rule starts on the newest closed candle, with
// the candle before it seeding crossings only, so a rule that is already
// true fires once, like a stream rule on its first tick.
func (s *Service) Advance(ctx context.Context, rule *rules.Rule, symbol string, st *State) ([]Fired, bool, error) {
	candles, env, err := s.load(ctx, rule, symbol, liveWindow)
	if err != nil {
		return nil, false, upstream(symbol, err)
	}
	if len(candles) == 0 || candles[len(candles)-1].Date <= st.LastDate {
		return nil, false, nil
	}
	if st.LastDate == "" && len(candles) >= 2 {
		env.candle = candles[len(candles)-2]
		rule.Compiled.Evaluate(env, &st.Cond)
		st.Cond.Active = false
		st.LastDate = env.candle.Date
	}
	var out []Fired
	for _, c := range candles {
		if c.Date <= st.LastDate {
			continue
		}
		env.candle = c
		if fired, values := rule.Compiled.Evaluate(env, &st.Cond); fired {
			out = append(out, Fired{Date: c.Date, Values: values})
		}
		st.LastDate = c.Date
	}
	return out, true, nil
}

// liveWindow is how many recent candles a live evaluation reads.
const liveWindow = 5

// load fetches n closed candles and everything the rule reads on them.
func (s *Service) load(ctx context.Context, rule *rules.Rule, symbol string, n int) ([]mdservice.DayCandle, *dayEnv, error) {
	candles, err := s.md.DailyCandles(ctx, symbol, n)
	if err != nil {
		return nil, nil, err
	}
	env := &dayEnv{indicators: map[string]map[string]float64{}, fields: map[string]fieldValue{}}
	for _, spec := range rule.Compiled.Indicators {
		series, err := s.md.IndicatorSeries(ctx, symbol, spec, n)
		if err != nil {
			return nil, nil, err
		}
		env.indicators[spec.Key] = series
	}
	for _, path := range rule.Compiled.Fields {
		v, ok, err := s.md.Field(ctx, symbol, path)
		if err != nil {
			return nil, nil, err
		}
		env.fields[path] = fieldValue{v: v, ok: ok}
	}
	return candles, env, nil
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
