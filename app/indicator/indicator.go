// Package indicator computes price indicators incrementally on closed candles.
//
// Each indicator is one entry in the registry below: its parameters, its
// outputs (the first is the default) and a constructor.
package indicator

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Indicator consumes closed candles and exposes its latest values.
type Indicator interface {
	Add(c Candle)
	Value(output string) (float64, bool)
}

type params map[string]string

type factory struct {
	params  []string
	outputs []string
	build   func(p params) (Indicator, error)
}

// registry holds the indicators computed on the stream.
var registry = map[string]factory{
	"sma": {[]string{"time_period", "series_type"}, []string{"sma"}, func(p params) (Indicator, error) {
		return single(p, "time_period", 9, func(n int) calc { return newSMA(n) })
	}},
	"ema": {[]string{"time_period", "series_type"}, []string{"ema"}, func(p params) (Indicator, error) {
		return single(p, "time_period", 9, func(n int) calc { return newEMA(n) })
	}},
	"rsi": {[]string{"time_period", "series_type"}, []string{"rsi"}, func(p params) (Indicator, error) {
		return single(p, "time_period", 14, func(n int) calc { return &rsi{n: n} })
	}},
	"roc": {[]string{"time_period", "series_type"}, []string{"roc"}, func(p params) (Indicator, error) {
		return single(p, "time_period", 9, func(n int) calc { return &roc{n: n} })
	}},
	"macd":   {[]string{"fast_period", "slow_period", "signal_period", "series_type"}, []string{"macd", "macd_signal", "macd_hist"}, newMACD},
	"bbands": {[]string{"time_period", "sd", "ma_type", "series_type"}, []string{"upper_band", "middle_band", "lower_band"}, newBBands},
}

// Names lists the indicators computed on the stream.
func Names() []string {
	out := make([]string, 0, len(registry))
	for k := range registry {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Validate checks that the indicator can be built with these parameters.
func Validate(name string, p map[string]string, output string) error {
	_, err := New(name, p, output)
	return err
}

// New builds an indicator. output must be one of its outputs or "".
func New(name string, p map[string]string, output string) (Indicator, error) {
	f, ok := registry[name]
	if !ok {
		return nil, fmt.Errorf("indicator %q is not computed on the stream; use one of %s, or interval 1day for any API indicator", name, strings.Join(Names(), ", "))
	}
	for k := range p {
		if !contains(f.params, k) {
			return nil, fmt.Errorf("%s: unknown parameter %q; allowed: %s", name, k, strings.Join(f.params, ", "))
		}
	}
	if output != "" && !contains(f.outputs, output) {
		return nil, fmt.Errorf("%s: unknown output %q; use one of %s", name, output, strings.Join(f.outputs, ", "))
	}
	return f.build(params(p))
}

// DefaultOutput is the output used when a rule names none.
func DefaultOutput(name string) string {
	if f, ok := registry[name]; ok {
		return f.outputs[0]
	}
	return ""
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func (p params) int(name string, def int) (int, error) {
	s, ok := p[name]
	if !ok {
		return def, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f != math.Trunc(f) || f < 1 || f > 1000 {
		return 0, fmt.Errorf("%s: must be a whole number from 1 to 1000, got %q", name, s)
	}
	return int(f), nil
}

func (p params) float(name string, def float64) (float64, error) {
	s, ok := p[name]
	if !ok {
		return def, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f <= 0 {
		return 0, fmt.Errorf("%s: must be a positive number, got %q", name, s)
	}
	return f, nil
}

type source func(c Candle) float64

func (p params) source() (source, error) {
	switch strings.ToLower(p["series_type"]) {
	case "", "close":
		return func(c Candle) float64 { return c.Close }, nil
	case "open":
		return func(c Candle) float64 { return c.Open }, nil
	case "high":
		return func(c Candle) float64 { return c.High }, nil
	case "low":
		return func(c Candle) float64 { return c.Low }, nil
	}
	return nil, fmt.Errorf("series_type: must be open, high, low or close, got %q", p["series_type"])
}

// calc is a single-output computation over a stream of numbers.
type calc interface {
	add(v float64)
	value() (float64, bool)
}

type singleIndicator struct {
	src source
	c   calc
}

func (s *singleIndicator) Add(c Candle)                 { s.c.add(s.src(c)) }
func (s *singleIndicator) Value(string) (float64, bool) { return s.c.value() }

func single(p params, periodParam string, def int, mk func(n int) calc) (Indicator, error) {
	n, err := p.int(periodParam, def)
	if err != nil {
		return nil, err
	}
	src, err := p.source()
	if err != nil {
		return nil, err
	}
	return &singleIndicator{src: src, c: mk(n)}, nil
}

// sma is a simple moving average over a ring buffer.
type sma struct {
	n     int
	buf   []float64
	i     int
	sum   float64
	count int
}

func newSMA(n int) *sma { return &sma{n: n, buf: make([]float64, n)} }

func (s *sma) add(v float64) {
	s.sum += v - s.buf[s.i]
	s.buf[s.i] = v
	s.i = (s.i + 1) % s.n
	if s.count < s.n {
		s.count++
	}
}

func (s *sma) value() (float64, bool) {
	if s.count < s.n {
		return 0, false
	}
	return s.sum / float64(s.n), true
}

// ema is an exponential moving average seeded with the SMA of its first n values.
type ema struct {
	n     int
	k     float64
	sum   float64
	count int
	val   float64
}

func newEMA(n int) *ema { return &ema{n: n, k: 2 / float64(n+1)} }

func (e *ema) add(v float64) {
	e.count++
	switch {
	case e.count < e.n:
		e.sum += v
	case e.count == e.n:
		e.sum += v
		e.val = e.sum / float64(e.n)
	default:
		e.val = v*e.k + e.val*(1-e.k)
	}
}

func (e *ema) value() (float64, bool) { return e.val, e.count >= e.n }

// rsi is Wilder's relative strength index.
type rsi struct {
	n                int
	prev             float64
	hasPrev          bool
	count            int
	avgGain, avgLoss float64
}

func (r *rsi) add(v float64) {
	if !r.hasPrev {
		r.prev, r.hasPrev = v, true
		return
	}
	ch := v - r.prev
	r.prev = v
	gain, loss := math.Max(ch, 0), math.Max(-ch, 0)
	r.count++
	if r.count <= r.n {
		r.avgGain += gain / float64(r.n)
		r.avgLoss += loss / float64(r.n)
		return
	}
	r.avgGain = (r.avgGain*float64(r.n-1) + gain) / float64(r.n)
	r.avgLoss = (r.avgLoss*float64(r.n-1) + loss) / float64(r.n)
}

func (r *rsi) value() (float64, bool) {
	if r.count < r.n {
		return 0, false
	}
	if r.avgLoss == 0 {
		if r.avgGain == 0 {
			return 50, true
		}
		return 100, true
	}
	return 100 - 100/(1+r.avgGain/r.avgLoss), true
}

// roc is the percentage change over n candles.
type roc struct {
	n   int
	buf []float64
}

func (r *roc) add(v float64) {
	r.buf = append(r.buf, v)
	if len(r.buf) > r.n+1 {
		r.buf = r.buf[1:]
	}
}

func (r *roc) value() (float64, bool) {
	if len(r.buf) < r.n+1 || r.buf[0] == 0 {
		return 0, false
	}
	return (r.buf[len(r.buf)-1] - r.buf[0]) / r.buf[0] * 100, true
}

// macd follows the TA-Lib convention: both EMAs become valid on the same
// candle, the fast one seeded with the SMA of the last fast_period values of
// the slow seed window.
type macd struct {
	src          source
	fastN, slowN int
	seed         []float64
	fast, slow   float64
	ready        bool
	signal       *ema
}

func newMACD(p params) (Indicator, error) {
	fast, err := p.int("fast_period", 12)
	if err != nil {
		return nil, err
	}
	slow, err := p.int("slow_period", 26)
	if err != nil {
		return nil, err
	}
	sig, err := p.int("signal_period", 9)
	if err != nil {
		return nil, err
	}
	if fast >= slow {
		return nil, fmt.Errorf("fast_period (%d) must be less than slow_period (%d)", fast, slow)
	}
	src, err := p.source()
	if err != nil {
		return nil, err
	}
	return &macd{src: src, fastN: fast, slowN: slow, signal: newEMA(sig)}, nil
}

func (m *macd) Add(c Candle) {
	v := m.src(c)
	if !m.ready {
		m.seed = append(m.seed, v)
		if len(m.seed) < m.slowN {
			return
		}
		m.slow = mean(m.seed)
		m.fast = mean(m.seed[m.slowN-m.fastN:])
		m.seed, m.ready = nil, true
	} else {
		kf, ks := 2/float64(m.fastN+1), 2/float64(m.slowN+1)
		m.fast = v*kf + m.fast*(1-kf)
		m.slow = v*ks + m.slow*(1-ks)
	}
	m.signal.add(m.fast - m.slow)
}

func mean(vals []float64) float64 {
	var s float64
	for _, v := range vals {
		s += v
	}
	return s / float64(len(vals))
}

func (m *macd) line() (float64, bool) { return m.fast - m.slow, m.ready }

func (m *macd) Value(output string) (float64, bool) {
	line, ok := m.line()
	sig, okSig := m.signal.value()
	switch output {
	case "macd_signal":
		return sig, okSig
	case "macd_hist":
		return line - sig, ok && okSig
	default:
		return line, ok
	}
}

type bbands struct {
	src source
	n   int
	sd  float64
	buf []float64
}

func newBBands(p params) (Indicator, error) {
	n, err := p.int("time_period", 20)
	if err != nil {
		return nil, err
	}
	sd, err := p.float("sd", 2)
	if err != nil {
		return nil, err
	}
	if mt, ok := p["ma_type"]; ok && !strings.EqualFold(mt, "SMA") {
		return nil, fmt.Errorf("ma_type: only SMA is computed on the stream, got %q", mt)
	}
	src, err := p.source()
	if err != nil {
		return nil, err
	}
	return &bbands{src: src, n: n, sd: sd}, nil
}

func (b *bbands) Add(c Candle) {
	b.buf = append(b.buf, b.src(c))
	if len(b.buf) > b.n {
		b.buf = b.buf[1:]
	}
}

func (b *bbands) Value(output string) (float64, bool) {
	if len(b.buf) < b.n {
		return 0, false
	}
	var sum float64
	for _, v := range b.buf {
		sum += v
	}
	mean := sum / float64(b.n)
	var sq float64
	for _, v := range b.buf {
		sq += (v - mean) * (v - mean)
	}
	dev := b.sd * math.Sqrt(sq/float64(b.n))
	switch output {
	case "middle_band":
		return mean, true
	case "lower_band":
		return mean - dev, true
	default:
		return mean + dev, true
	}
}
