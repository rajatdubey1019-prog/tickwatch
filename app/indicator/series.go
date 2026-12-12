package indicator

import (
	"fmt"
	"time"
)

// Candle is one OHLC bar.
type Candle struct {
	Start time.Time `json:"t"`
	Open  float64   `json:"o"`
	High  float64   `json:"h"`
	Low   float64   `json:"l"`
	Close float64   `json:"c"`
}

var intervals = []struct {
	name string
	d    time.Duration
}{
	{"1min", time.Minute},
	{"5min", 5 * time.Minute},
	{"15min", 15 * time.Minute},
	{"30min", 30 * time.Minute},
	{"1h", time.Hour},
}

// Intervals lists the stream intervals, shortest first.
func Intervals() []string {
	out := make([]string, len(intervals))
	for i, iv := range intervals {
		out[i] = iv.name
	}
	return out
}

// Duration returns the length of a stream interval.
func Duration(name string) (time.Duration, bool) {
	for _, iv := range intervals {
		if iv.name == name {
			return iv.d, true
		}
	}
	return 0, false
}

// historyCap bounds the closed candles a series keeps.
const historyCap = 600

type tracked struct {
	name   string
	params map[string]string
	output string
	ind    Indicator
}

// Series builds candles of one interval from ticks and feeds every closed
// candle to its indicators. A candle closes when the first tick of the next
// interval arrives. It is not safe for concurrent use.
type Series struct {
	Interval string   `json:"interval"`
	Current  *Candle  `json:"current,omitempty"`
	History  []Candle `json:"history,omitempty"`

	dur  time.Duration
	inds map[string]*tracked
}

// NewSeries returns an empty series for a stream interval.
func NewSeries(interval string) (*Series, error) {
	s := &Series{Interval: interval}
	if err := s.Init(); err != nil {
		return nil, err
	}
	return s, nil
}

// Init prepares a series decoded from storage.
func (s *Series) Init() error {
	d, ok := Duration(s.Interval)
	if !ok {
		return fmt.Errorf("unknown interval %q", s.Interval)
	}
	s.dur = d
	if s.inds == nil {
		s.inds = map[string]*tracked{}
	}
	return nil
}

// Tick adds one trade price at time ts.
func (s *Series) Tick(ts time.Time, price float64) {
	start := ts.UTC().Truncate(s.dur)
	if s.Current != nil && start.After(s.Current.Start) {
		s.close()
	}
	if s.Current == nil {
		s.Current = &Candle{Start: start, Open: price, High: price, Low: price, Close: price}
		return
	}
	c := s.Current
	c.High = max(c.High, price)
	c.Low = min(c.Low, price)
	c.Close = price
}

func (s *Series) close() {
	c := *s.Current
	s.Current = nil
	s.History = append(s.History, c)
	if len(s.History) > historyCap {
		s.History = append([]Candle(nil), s.History[len(s.History)-historyCap:]...)
	}
	for _, t := range s.inds {
		t.ind.Add(c)
	}
}

// AddClosed appends a candle that is already closed, such as a historical
// bar in a backtest, and feeds it to the indicators.
func (s *Series) AddClosed(c Candle) {
	s.Current = &c
	s.close()
}

// Track starts computing an indicator under key, replaying the history.
func (s *Series) Track(key, name string, params map[string]string, output string) error {
	if _, ok := s.inds[key]; ok {
		return nil
	}
	ind, err := New(name, params, output)
	if err != nil {
		return err
	}
	for _, c := range s.History {
		ind.Add(c)
	}
	s.inds[key] = &tracked{name: name, params: params, output: output, ind: ind}
	return nil
}

// Value returns the indicator under key on the last closed candle.
func (s *Series) Value(key string) (float64, bool) {
	t, ok := s.inds[key]
	if !ok {
		return 0, false
	}
	return t.ind.Value(t.output)
}

// Seed merges closed candles fetched from the API, older than anything the
// series built itself, and rebuilds every indicator from the result.
func (s *Series) Seed(candles []Candle) {
	var limit time.Time
	switch {
	case len(s.History) > 0:
		limit = s.History[0].Start
	case s.Current != nil:
		limit = s.Current.Start
	}
	merged := make([]Candle, 0, len(candles)+len(s.History))
	for _, c := range candles {
		if limit.IsZero() || c.Start.Before(limit) {
			merged = append(merged, c)
		}
	}
	merged = append(merged, s.History...)
	if len(merged) > historyCap {
		merged = merged[len(merged)-historyCap:]
	}
	s.History = merged
	for key, t := range s.inds {
		ind, err := New(t.name, t.params, t.output)
		if err != nil {
			delete(s.inds, key)
			continue
		}
		for _, c := range s.History {
			ind.Add(c)
		}
		t.ind = ind
	}
}
