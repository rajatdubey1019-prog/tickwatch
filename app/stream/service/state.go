package service

import (
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/rajatdubey1019-prog/tickwatch/app/condition"
	"github.com/rajatdubey1019-prog/tickwatch/app/indicator"
	"github.com/rajatdubey1019-prog/tickwatch/app/rules"
	"github.com/rajatdubey1019-prog/tickwatch/app/stream/repository"
)

// symbolState is everything the engine knows about one symbol.
type symbolState struct {
	mu       sync.Mutex
	symbol   string
	lastTime time.Time
	price    float64
	hasPrice bool
	series   map[string]*indicator.Series
	rules    map[string]*condition.State
	dirty    bool
}

func newSymbolState(symbol string) *symbolState {
	st := &symbolState{symbol: symbol, series: map[string]*indicator.Series{}, rules: map[string]*condition.State{}}
	if IsEval(symbol) {
		// EVAL symbols have no warm-up: build every interval from the first tick.
		for _, iv := range indicator.Intervals() {
			s, _ := indicator.NewSeries(iv)
			st.series[iv] = s
		}
	}
	return st
}

// track starts the indicators r needs and returns intervals that need warm-up.
func (st *symbolState) track(r *rules.Rule, log *slog.Logger) []string {
	var warm []string
	for _, spec := range r.Compiled.Indicators {
		s, ok := st.series[spec.Interval]
		if !ok {
			var err error
			if s, err = indicator.NewSeries(spec.Interval); err != nil {
				log.Error("new series", "interval", spec.Interval, "err", err)
				continue
			}
			st.series[spec.Interval] = s
			warm = append(warm, spec.Interval)
		}
		if err := s.Track(spec.Key, spec.Name, spec.Params, spec.Output); err != nil {
			log.Error("track indicator", "key", spec.Key, "err", err)
		}
	}
	return warm
}

type snapshotData struct {
	LastTime time.Time                    `json:"last_time"`
	Price    float64                      `json:"price"`
	HasPrice bool                         `json:"has_price"`
	Series   map[string]*indicator.Series `json:"series,omitempty"`
}

// snapshot encodes the state for storage; the caller holds st.mu.
func (st *symbolState) snapshot() ([]repository.RuleState, repository.SymbolState) {
	st.dirty = false
	data := snapshotData{LastTime: st.lastTime, Price: st.price, HasPrice: st.hasPrice}
	if IsEval(st.symbol) {
		// Live symbols re-warm from the API after a restart instead.
		data.Series = st.series
	}
	sym, _ := json.Marshal(data)
	rows := make([]repository.RuleState, 0, len(st.rules))
	for id, rs := range st.rules {
		b, _ := json.Marshal(rs)
		rows = append(rows, repository.RuleState{RuleID: id, Symbol: st.symbol, Data: b})
	}
	return rows, repository.SymbolState{Symbol: st.symbol, Data: sym}
}

func decodeSymbol(s repository.SymbolState) (*symbolState, error) {
	var data snapshotData
	if err := json.Unmarshal(s.Data, &data); err != nil {
		return nil, err
	}
	st := newSymbolState(s.Symbol)
	st.lastTime, st.price, st.hasPrice = data.LastTime, data.Price, data.HasPrice
	for iv, series := range data.Series {
		if err := series.Init(); err != nil {
			continue
		}
		st.series[iv] = series
	}
	return st, nil
}

// tickEnv reads operand values from a symbol's state at the current tick.
type tickEnv struct{ st *symbolState }

func (e tickEnv) Price() (float64, bool) { return e.st.price, e.st.hasPrice }

func (e tickEnv) Indicator(spec condition.IndicatorSpec) (float64, bool) {
	s, ok := e.st.series[spec.Interval]
	if !ok {
		return 0, false
	}
	return s.Value(spec.Key)
}

func (e tickEnv) Field(string) (float64, bool) { return 0, false }
