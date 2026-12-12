package service

// Summary describes one symbol's backtest window, so a result with no
// firings explains itself: a rule fires only when its condition turns from
// false to true, so a condition that is true on every bar, or on none,
// fires nothing inside the window.
type Summary struct {
	Symbol string `json:"symbol"`
	// Bars is how many bars or daily candles were evaluated in the window.
	Bars int `json:"bars"`
	// TrueBars is how many of them had the condition true.
	TrueBars int `json:"true_bars"`
	// TrueBeforeWindow is the condition on the bar just before the window.
	TrueBeforeWindow bool    `json:"true_before_window"`
	From             string  `json:"from"`
	To               string  `json:"to"`
	PriceMin         float64 `json:"price_min"`
	PriceMax         float64 `json:"price_max"`
}

// Add records one evaluated bar inside the window.
func (s *Summary) Add(at string, price float64, conditionTrue bool) {
	if s.Bars == 0 {
		s.From, s.PriceMin, s.PriceMax = at, price, price
	}
	s.Bars++
	if conditionTrue {
		s.TrueBars++
	}
	s.To = at
	s.PriceMin = min(s.PriceMin, price)
	s.PriceMax = max(s.PriceMax, price)
}
