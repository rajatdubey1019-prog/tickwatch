package condition

import (
	"encoding/json"
	"strings"
	"testing"
)

type env struct {
	price float64
	ind   map[string]float64
	field map[string]float64
}

func (e env) Price() (float64, bool) { return e.price, true }
func (e env) Indicator(s IndicatorSpec) (float64, bool) {
	v, ok := e.ind[s.Key]
	return v, ok
}
func (e env) Field(p string) (float64, bool) {
	v, ok := e.field[p]
	return v, ok
}

func mustParse(t *testing.T, s string) *Compiled {
	t.Helper()
	c, err := Parse(json.RawMessage(s))
	if err != nil {
		t.Fatalf("parse %s: %v", s, err)
	}
	return c
}

func TestParseErrorsNameThePath(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"left": {"indicator": {"name": "rsi", "interval": "13min", "time_period": 14}}, "op": "lt", "right": {"value": 30}}`, `condition.left.indicator.interval: unsupported interval "13min"`},
		{`{"left": {"price": {}}, "op": "between", "right": {"value": 1}}`, `condition.op: unknown operator "between"`},
		{`{"left": {"vibes": {}}, "op": "gt", "right": {"value": 1}}`, `condition.left: unknown operand "vibes"`},
		{`{"left": {"price": {}}, "op": "gt"}`, `condition.right: required`},
		{`{"all": [{"any": [{"left": {"price": {}}, "op": "gt", "right": {"value": "x"}}]}]}`, `condition.all[0].any[0].right.value: must be a number`},
		{`{"all": []}`, `condition.all: must be a non-empty array`},
		{`{"left": {"indicator": {"name": "adx", "interval": "5min"}}, "op": "gt", "right": {"value": 1}}`, `is not computed on the stream`},
		{`{"all": [{"left": {"price": {}}, "op": "gt", "right": {"indicator": {"name": "rsi", "interval": "5min"}}}, {"left": {"field": "earnings.earnings.0.eps"}, "op": "gt", "right": {"value": 0}}]}`, `split them into two rules`},
	}
	for _, c := range cases {
		_, err := Parse(json.RawMessage(c.in))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Parse(%s) error = %v, want it to contain %q", c.in, err, c.want)
		}
	}
}

func TestKind(t *testing.T) {
	if k := mustParse(t, `{"left": {"price": {}}, "op": "gt", "right": {"value": 1}}`).Kind; k != KindStream {
		t.Errorf("price rule kind = %s, want stream", k)
	}
	if k := mustParse(t, `{"left": {"indicator": {"name": "rsi", "interval": "1day", "time_period": 14}}, "op": "lt", "right": {"value": 30}}`).Kind; k != KindDaily {
		t.Errorf("1day rule kind = %s, want daily", k)
	}
}

func TestFiresOnceUntilFalseAgain(t *testing.T) {
	c := mustParse(t, `{"left": {"price": {}}, "op": "gt", "right": {"value": 10}}`)
	var st State
	prices := []float64{11, 12, 9, 13, 14}
	want := []bool{true, false, false, true, false}
	for i, p := range prices {
		fired, _ := c.Evaluate(env{price: p}, &st)
		if fired != want[i] {
			t.Errorf("tick %d price %v: fired = %v, want %v", i, p, fired, want[i])
		}
	}
}

func TestCrossesNeedsAPreviousTick(t *testing.T) {
	c := mustParse(t, `{"left": {"price": {}}, "op": "crosses_above", "right": {"value": 10}}`)
	var st State
	for i, tc := range []struct {
		price float64
		want  bool
	}{{11, false}, {12, false}, {10, false}, {10.5, true}, {9, false}, {11, true}} {
		if fired, _ := c.Evaluate(env{price: tc.price}, &st); fired != tc.want {
			t.Errorf("tick %d price %v: fired = %v, want %v", i, tc.price, fired, tc.want)
		}
	}
}

func TestAllAnyAndValues(t *testing.T) {
	c := mustParse(t, `{"all": [
		{"any": [{"left": {"price": {}}, "op": "lt", "right": {"value": 5}}, {"left": {"field": "statistics.x"}, "op": "gte", "right": {"value": 2}}]},
		{"left": {"indicator": {"name": "rsi", "interval": "1day", "time_period": 14}}, "op": "lt", "right": {"value": 30}}]}`)
	key := c.Indicators[0].Key
	var st State
	fired, values := c.Evaluate(env{price: 7, ind: map[string]float64{key: 25}, field: map[string]float64{"statistics.x": 2}}, &st)
	if !fired {
		t.Fatal("want fired")
	}
	if values["price"] != 7 || values[key] != 25 || values["statistics.x"] != 2 {
		t.Errorf("values = %v", values)
	}
	// A missing operand makes its comparison false, never an error.
	st = State{}
	if fired, _ := c.Evaluate(env{price: 7, ind: map[string]float64{}}, &st); fired {
		t.Error("fired with a missing indicator")
	}
}
