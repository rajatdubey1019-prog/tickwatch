package condition

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/rajatdubey1019-prog/tickwatch/app/indicator"
)

// DailyInterval is the only interval daily rules use.
const DailyInterval = "1day"

// Operand is one side of a comparison.
type Operand interface {
	// Eval returns the operand's value, or false when it is not available.
	Eval(env Env) (float64, bool)
	// Label names the operand in alert values, or "" for constants.
	Label() string
	// kind is the feed the operand needs, or "" when it works on both.
	kind() Kind
}

type operandParser func(raw json.RawMessage, path string) (Operand, error)

// operandParsers is the operand registry: the key is the operand's JSON name.
var operandParsers = map[string]operandParser{
	"value":     parseValue,
	"price":     parsePrice,
	"indicator": parseIndicator,
	"field":     parseField,
}

func operandNames() string {
	names := make([]string, 0, len(operandParsers))
	for k := range operandParsers {
		names = append(names, fmt.Sprintf("%q", k))
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func parseOperand(raw json.RawMessage, path string) (Operand, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || len(obj) != 1 {
		return nil, fmt.Errorf("%s: must be an object with exactly one of %s", path, operandNames())
	}
	for name, body := range obj {
		parse, ok := operandParsers[name]
		if !ok {
			return nil, fmt.Errorf("%s: unknown operand %q; use one of %s", path, name, operandNames())
		}
		return parse(body, path+"."+name)
	}
	return nil, fmt.Errorf("%s: empty operand", path)
}

// Intervals lists every supported interval: stream intervals, then daily.
func Intervals() []string {
	return append(indicator.Intervals(), DailyInterval)
}

// value: a constant.

type valueOperand float64

func parseValue(raw json.RawMessage, path string) (Operand, error) {
	var v float64
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("%s: must be a number", path)
	}
	return valueOperand(v), nil
}

func (v valueOperand) Eval(Env) (float64, bool) { return float64(v), true }
func (v valueOperand) Label() string            { return "" }
func (v valueOperand) kind() Kind               { return "" }

// price: the latest tick on the stream, the close of the daily candle in daily rules.

type priceOperand struct{}

func parsePrice(raw json.RawMessage, path string) (Operand, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf("%s: must be an empty object: {\"price\": {}}", path)
	}
	return priceOperand{}, nil
}

func (priceOperand) Eval(env Env) (float64, bool) { return env.Price() }
func (priceOperand) Label() string                { return "price" }
func (priceOperand) kind() Kind                   { return "" }

// indicator: any Twelve Data indicator with its parameters.

// IndicatorSpec identifies one indicator series.
type IndicatorSpec struct {
	Name     string
	Interval string
	// Params are the API query parameters besides symbol and interval.
	Params map[string]string
	// Output picks one series of a multi-output indicator, "" for the default.
	Output string
	// Key is the canonical identity of the spec.
	Key string
}

type indicatorOperand struct{ spec IndicatorSpec }

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// reserved parameters come from the rule or the engine, not the operand.
var reserved = map[string]bool{"symbol": true, "apikey": true, "outputsize": true, "format": true, "timezone": true}

func parseIndicator(raw json.RawMessage, path string) (Operand, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf(`%s: must be an object like {"name": "rsi", "interval": "5min", "time_period": 14}`, path)
	}
	spec := IndicatorSpec{Params: map[string]string{}}
	if err := json.Unmarshal(obj["name"], &spec.Name); err != nil || !namePattern.MatchString(strings.ToLower(spec.Name)) {
		return nil, fmt.Errorf(`%s.name: required, an indicator name like "rsi", "sma" or "macd"`, path)
	}
	spec.Name = strings.ToLower(spec.Name)
	if err := json.Unmarshal(obj["interval"], &spec.Interval); err != nil || spec.Interval == "" {
		return nil, fmt.Errorf("%s.interval: required, one of %s", path, strings.Join(Intervals(), ", "))
	}
	if !supportedInterval(spec.Interval) {
		return nil, fmt.Errorf("%s.interval: unsupported interval %q; use one of %s", path, spec.Interval, strings.Join(Intervals(), ", "))
	}
	if o, ok := obj["output"]; ok {
		if err := json.Unmarshal(o, &spec.Output); err != nil {
			return nil, fmt.Errorf(`%s.output: must be a string naming one output, like "macd_signal"`, path)
		}
	}
	for k, v := range obj {
		if k == "name" || k == "interval" || k == "output" {
			continue
		}
		if reserved[k] {
			return nil, fmt.Errorf("%s.%s: not allowed here; the engine sets it", path, k)
		}
		s, err := scalar(v)
		if err != nil {
			return nil, fmt.Errorf("%s.%s: must be a number or a string", path, k)
		}
		spec.Params[k] = s
	}
	if spec.Interval == DailyInterval {
		if tp, ok := spec.Params["time_period"]; ok {
			if n, err := strconv.Atoi(tp); err != nil || n < 1 {
				return nil, fmt.Errorf("%s.time_period: must be a whole number of at least 1, got %s", path, tp)
			}
		}
	} else if err := indicator.Validate(spec.Name, spec.Params, spec.Output); err != nil {
		return nil, fmt.Errorf("%s: %v (stream interval %s)", path, err, spec.Interval)
	}
	spec.Key = spec.key()
	return indicatorOperand{spec: spec}, nil
}

func supportedInterval(iv string) bool {
	for _, s := range Intervals() {
		if s == iv {
			return true
		}
	}
	return false
}

func scalar(raw json.RawMessage) (string, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	switch x := v.(type) {
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), nil
	case string:
		return x, nil
	case bool:
		return strconv.FormatBool(x), nil
	}
	return "", fmt.Errorf("not a scalar")
}

func (s IndicatorSpec) key() string {
	params := make([]string, 0, len(s.Params))
	for k, v := range s.Params {
		params = append(params, k+"="+v)
	}
	sort.Strings(params)
	label := fmt.Sprintf("%s(%s)", s.Name, strings.Join(append([]string{s.Interval}, params...), ","))
	if s.Output != "" {
		label += "." + s.Output
	}
	return label
}

func (o indicatorOperand) Eval(env Env) (float64, bool) { return env.Indicator(o.spec) }
func (o indicatorOperand) Label() string                { return o.spec.Key }
func (o indicatorOperand) kind() Kind {
	if o.spec.Interval == DailyInterval {
		return KindDaily
	}
	return KindStream
}

// field: a value from a fundamentals endpoint, "<endpoint>.<path in its response>".

type fieldOperand struct{ path string }

func parseField(raw json.RawMessage, path string) (Operand, error) {
	var p string
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf(`%s: must be a string like "statistics.valuations_metrics.trailing_pe"`, path)
	}
	parts := strings.Split(p, ".")
	if len(parts) < 2 || !namePattern.MatchString(parts[0]) {
		return nil, fmt.Errorf(`%s: must be "<endpoint>.<path>", like "earnings.earnings.0.surprise_prc"`, path)
	}
	for _, part := range parts {
		if part == "" {
			return nil, fmt.Errorf("%s: empty segment in %q", path, p)
		}
	}
	return fieldOperand{path: p}, nil
}

func (o fieldOperand) Eval(env Env) (float64, bool) { return env.Field(o.path) }
func (o fieldOperand) Label() string                { return o.path }
func (o fieldOperand) kind() Kind                   { return KindDaily }
