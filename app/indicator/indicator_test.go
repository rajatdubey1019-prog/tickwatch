package indicator

import (
	"math"
	"testing"
	"time"
)

func feed(t *testing.T, name string, p map[string]string, out string, closes []float64) (float64, bool) {
	t.Helper()
	ind, err := New(name, p, out)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range closes {
		ind.Add(Candle{Close: c})
	}
	return ind.Value(out)
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestSMAAndROC(t *testing.T) {
	closes := []float64{1, 2, 3, 4, 5}
	if v, ok := feed(t, "sma", map[string]string{"time_period": "3"}, "", closes); !ok || !near(v, 4) {
		t.Errorf("sma = %v %v, want 4", v, ok)
	}
	if _, ok := feed(t, "sma", map[string]string{"time_period": "6"}, "", closes); ok {
		t.Error("sma ready before time_period candles")
	}
	if v, ok := feed(t, "roc", map[string]string{"time_period": "2"}, "", closes); !ok || !near(v, (5-3)/3.0*100) {
		t.Errorf("roc = %v %v", v, ok)
	}
}

func TestEMASeededWithSMA(t *testing.T) {
	v, ok := feed(t, "ema", map[string]string{"time_period": "3"}, "", []float64{1, 2, 3, 4})
	// seed = mean(1,2,3) = 2; then 4*0.5 + 2*0.5 = 3
	if !ok || !near(v, 3) {
		t.Errorf("ema = %v %v, want 3", v, ok)
	}
}

func TestRSIBounds(t *testing.T) {
	up := make([]float64, 30)
	for i := range up {
		up[i] = float64(i)
	}
	if v, ok := feed(t, "rsi", nil, "", up); !ok || v != 100 {
		t.Errorf("rsi on a rising series = %v %v, want 100", v, ok)
	}
	if _, ok := feed(t, "rsi", nil, "", up[:14]); ok {
		t.Error("rsi ready after 13 changes")
	}
}

func TestBBandsAndMACDOutputs(t *testing.T) {
	closes := []float64{2, 4, 4, 4, 5, 5, 7, 9}
	p := map[string]string{"time_period": "8"}
	mid, _ := feed(t, "bbands", p, "middle_band", closes)
	up, _ := feed(t, "bbands", p, "upper_band", closes)
	if !near(mid, 5) || !near(up, 9) { // population sd = 2
		t.Errorf("bbands middle %v upper %v, want 5 and 9", mid, up)
	}
	if _, err := New("macd", nil, "nope"); err == nil {
		t.Error("unknown output accepted")
	}
	flat := make([]float64, 40)
	for i := range flat {
		flat[i] = 10
	}
	if v, ok := feed(t, "macd", nil, "macd_hist", flat); !ok || !near(v, 0) {
		t.Errorf("macd_hist on a flat series = %v %v", v, ok)
	}
}

func TestSeriesClosesOnNextInterval(t *testing.T) {
	s, _ := NewSeries("1min")
	if err := s.Track("sma2", "sma", map[string]string{"time_period": "2"}, ""); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 12, 15, 0, 0, 0, time.UTC)
	s.Tick(base.Add(1*time.Second), 10)
	s.Tick(base.Add(30*time.Second), 12)
	if _, ok := s.Value("sma2"); ok {
		t.Fatal("value before any candle closed")
	}
	s.Tick(base.Add(61*time.Second), 20)  // closes 15:00 at 12
	s.Tick(base.Add(121*time.Second), 30) // closes 15:01 at 20
	if v, ok := s.Value("sma2"); !ok || !near(v, 16) {
		t.Errorf("sma2 = %v %v, want 16", v, ok)
	}
	if c := s.History[0]; c.Open != 10 || c.High != 12 || c.Close != 12 {
		t.Errorf("first candle = %+v", c)
	}
}
