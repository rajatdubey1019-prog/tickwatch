// Package service backtests stream rules on recent intraday bars. Bars are
// replayed in time order through the same candle series, indicators and
// condition evaluation the live engine uses; each bar is one evaluation at
// its close, with the bar's close as the price.
package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rajatdubey1019-prog/tickwatch/app/condition"
	"github.com/rajatdubey1019-prog/tickwatch/app/indicator"
	mdservice "github.com/rajatdubey1019-prog/tickwatch/app/marketdata/service"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/apierr"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/ids"
	"github.com/rajatdubey1019-prog/tickwatch/app/rules"
)

const (
	// MaxBars bounds a backtest window; the API returns at most 5000 bars per call.
	MaxBars = 4000
	// DefaultBars is the window when the request names none.
	DefaultBars = 500
	// warmup bars are fed to the indicators before the window starts.
	warmup  = 300
	apiMax  = 5000
	evalSym = "EVAL:"
)

// Candles loads closed intraday bars, oldest first.
type Candles interface {
	Candles(ctx context.Context, symbol, interval string, n int) ([]indicator.Candle, error)
}

// Intraday runs intraday backtests.
type Intraday struct{ md Candles }

// NewIntraday returns the intraday backtester.
func NewIntraday(md Candles) *Intraday { return &Intraday{md: md} }

// Alert is one backtest firing; TriggeredAt is the bar's start time.
type Alert struct {
	Symbol      string             `json:"symbol"`
	TriggeredAt string             `json:"triggered_at"`
	Values      map[string]float64 `json:"values"`
}

// Run replays the last bars bars of interval for every symbol of the rule.
func (s *Intraday) Run(ctx context.Context, rule *rules.Rule, interval string, bars int) ([]Alert, []Summary, error) {
	step, ok := indicator.Duration(interval)
	if !ok {
		return nil, nil, apierr.BadRequest("interval: unsupported %q; use 1day for daily backtests or one of %s", interval, strings.Join(indicator.Intervals(), ", "))
	}
	if bars < 1 || bars > MaxBars {
		return nil, nil, apierr.BadRequest("bars: must be from 1 to %d, got %d", MaxBars, bars)
	}
	if rule.Kind != condition.KindStream {
		return nil, nil, apierr.BadRequest("this rule uses daily data (1day indicators or fields); backtest it with interval=1day")
	}
	for _, spec := range rule.Compiled.Indicators {
		if d, _ := indicator.Duration(spec.Interval); d < step {
			return nil, nil, apierr.BadRequest("interval: the rule uses %s, so replay bars must be %s or shorter, got %s", spec.Key, spec.Interval, interval)
		}
	}
	for _, sym := range rule.Symbols {
		if strings.HasPrefix(sym, evalSym) {
			return nil, nil, apierr.BadRequest("symbol %s: EVAL symbols have no history to backtest", sym)
		}
	}

	results := make([][]Alert, len(rule.Symbols))
	summaries := make([]Summary, len(rule.Symbols))
	errs := make([]error, len(rule.Symbols))
	var wg sync.WaitGroup
	for i, sym := range rule.Symbols {
		wg.Add(1)
		go func(i int, sym string) {
			defer wg.Done()
			results[i], summaries[i], errs[i] = s.runSymbol(ctx, rule, sym, interval, step, bars)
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

func (s *Intraday) runSymbol(ctx context.Context, rule *rules.Rule, symbol, interval string, step time.Duration, bars int) ([]Alert, Summary, error) {
	sum := Summary{Symbol: symbol}
	base, err := s.md.Candles(ctx, symbol, interval, min(bars+1+warmup, apiMax))
	if err != nil || len(base) == 0 {
		return nil, sum, err
	}
	span := base[len(base)-1].Start.Add(step).Sub(base[0].Start)

	// One series per indicator interval, fed from that interval's own bars.
	type feed struct {
		series *indicator.Series
		bars   []indicator.Candle
		dur    time.Duration
		next   int
	}
	feeds := map[string]*feed{}
	for _, spec := range rule.Compiled.Indicators {
		f, ok := feeds[spec.Interval]
		if !ok {
			ser, err := indicator.NewSeries(spec.Interval)
			if err != nil {
				return nil, sum, err
			}
			dur, _ := indicator.Duration(spec.Interval)
			f = &feed{series: ser, dur: dur}
			if spec.Interval == interval {
				f.bars = base
			} else if f.bars, err = s.md.Candles(ctx, symbol, spec.Interval, min(int(span/dur)+warmup, apiMax)); err != nil {
				return nil, sum, err
			}
			feeds[spec.Interval] = f
		}
		if err := f.series.Track(spec.Key, spec.Name, spec.Params, spec.Output); err != nil {
			return nil, sum, apierr.BadRequest("%s: %v", spec.Key, err)
		}
	}

	// The bar before the window seeds crossings; firings count inside the window.
	start := max(len(base)-bars, 1)
	env := &replayEnv{series: map[string]*indicator.Series{}}
	for iv, f := range feeds {
		env.series[iv] = f.series
	}
	var st condition.State
	var out []Alert
	for i, b := range base {
		closeAt := b.Start.Add(step)
		for _, f := range feeds {
			for f.next < len(f.bars) && !f.bars[f.next].Start.Add(f.dur).After(closeAt) {
				f.series.AddClosed(f.bars[f.next])
				f.next++
			}
		}
		if i < start-1 {
			continue
		}
		env.price = b.Close
		fired, values := rule.Compiled.Evaluate(env, &st)
		if i < start {
			sum.TrueBeforeWindow = st.Active
			continue
		}
		at := ids.FormatTime(b.Start)
		sum.Add(at, b.Close, st.Active)
		if fired {
			out = append(out, Alert{Symbol: symbol, TriggeredAt: at, Values: values})
		}
	}
	return out, sum, nil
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

// replayEnv reads operand values at the close of one replayed bar.
type replayEnv struct {
	price  float64
	series map[string]*indicator.Series
}

func (e *replayEnv) Price() (float64, bool) { return e.price, true }

func (e *replayEnv) Indicator(spec condition.IndicatorSpec) (float64, bool) {
	s, ok := e.series[spec.Interval]
	if !ok {
		return 0, false
	}
	return s.Value(spec.Key)
}

func (e *replayEnv) Field(string) (float64, bool) { return 0, false }
