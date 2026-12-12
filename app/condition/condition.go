// Package condition parses, validates and evaluates rule conditions.
//
// A condition is a tree of "all" and "any" groups whose leaves compare two
// operands. Operands and operators live in registries (operand.go and
// operator.go): adding one is a single entry there.
package condition

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Kind is the data feed a rule runs on.
type Kind string

const (
	// KindStream rules are checked on every tick of the live feed.
	KindStream Kind = "stream"
	// KindDaily rules are checked on closed daily candles and fundamentals.
	KindDaily Kind = "daily"
)

// Env supplies operand values at one moment: a tick or a daily candle.
type Env interface {
	Price() (float64, bool)
	Indicator(spec IndicatorSpec) (float64, bool)
	Field(path string) (float64, bool)
}

// Pair holds both sides of one comparison at one moment.
type Pair struct {
	L  float64 `json:"l"`
	R  float64 `json:"r"`
	OK bool    `json:"ok"`
}

// State is what a rule remembers per symbol between evaluations.
type State struct {
	Prev   []Pair `json:"prev"`
	Active bool   `json:"active"`
}

type comparison struct {
	left, right Operand
	op          Operator
}

type group int

const (
	leaf group = iota
	groupAll
	groupAny
)

type node struct {
	group    group
	children []node
	cmp      int
}

func (n node) eval(results []bool) bool {
	switch n.group {
	case groupAll:
		for _, ch := range n.children {
			if !ch.eval(results) {
				return false
			}
		}
		return true
	case groupAny:
		for _, ch := range n.children {
			if ch.eval(results) {
				return true
			}
		}
		return false
	default:
		return results[n.cmp]
	}
}

// Compiled is a validated condition ready to evaluate.
type Compiled struct {
	root        node
	comparisons []comparison
	// Kind is the feed the rule runs on.
	Kind Kind
	// Indicators lists the distinct indicators the condition reads.
	Indicators []IndicatorSpec
	// Fields lists the distinct fundamentals paths the condition reads.
	Fields []string
}

// Parse validates a condition and compiles it. Errors name the JSON path at fault.
func Parse(raw json.RawMessage) (*Compiled, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, fmt.Errorf(`condition: required, for example {"left": {"price": {}}, "op": "gt", "right": {"value": 1.085}}`)
	}
	c := &Compiled{}
	root, err := c.parseNode(raw, "condition")
	if err != nil {
		return nil, err
	}
	c.root = root
	if err := c.classify(); err != nil {
		return nil, err
	}
	return c, nil
}

// Evaluate checks the condition in env and updates st. It reports whether the
// rule fires now: the condition is true and was not true at the previous
// evaluation. values holds the operand values when it fires.
func (c *Compiled) Evaluate(env Env, st *State) (fired bool, values map[string]float64) {
	n := len(c.comparisons)
	if len(st.Prev) != n {
		st.Prev = make([]Pair, n)
	}
	results := make([]bool, n)
	cur := make([]Pair, n)
	okL := make([]bool, n)
	okR := make([]bool, n)
	// Every comparison is evaluated, with no short circuit, so that crossings
	// always compare against the previous tick.
	for i, cmp := range c.comparisons {
		var l, r float64
		l, okL[i] = cmp.left.Eval(env)
		r, okR[i] = cmp.right.Eval(env)
		p := Pair{L: l, R: r, OK: okL[i] && okR[i]}
		results[i] = p.OK && cmp.op(st.Prev[i], p)
		cur[i] = p
	}
	st.Prev = cur
	truth := c.root.eval(results)
	fired = truth && !st.Active
	st.Active = truth
	if !fired {
		return false, nil
	}
	values = make(map[string]float64, 2*n)
	for i, cmp := range c.comparisons {
		if label := cmp.left.Label(); label != "" && okL[i] {
			values[label] = cur[i].L
		}
		if label := cmp.right.Label(); label != "" && okR[i] {
			values[label] = cur[i].R
		}
	}
	return true, values
}

func (c *Compiled) parseNode(raw json.RawMessage, path string) (node, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return node{}, fmt.Errorf(`%s: must be an object: {"all": [...]}, {"any": [...]} or {"left": ..., "op": ..., "right": ...}`, path)
	}
	for _, g := range []struct {
		key  string
		kind group
	}{{"all", groupAll}, {"any", groupAny}} {
		items, ok := obj[g.key]
		if !ok {
			continue
		}
		if len(obj) != 1 {
			return node{}, fmt.Errorf("%s: %q must be the only key in its object, found %s", path, g.key, keys(obj))
		}
		var list []json.RawMessage
		if err := json.Unmarshal(items, &list); err != nil || len(list) == 0 {
			return node{}, fmt.Errorf("%s.%s: must be a non-empty array of conditions", path, g.key)
		}
		n := node{group: g.kind}
		for i, item := range list {
			child, err := c.parseNode(item, fmt.Sprintf("%s.%s[%d]", path, g.key, i))
			if err != nil {
				return node{}, err
			}
			n.children = append(n.children, child)
		}
		return n, nil
	}
	return c.parseComparison(obj, path)
}

func (c *Compiled) parseComparison(obj map[string]json.RawMessage, path string) (node, error) {
	for k := range obj {
		if k != "left" && k != "op" && k != "right" {
			return node{}, fmt.Errorf(`%s: unknown key %q; a condition is {"all": [...]}, {"any": [...]} or {"left": ..., "op": ..., "right": ...}`, path, k)
		}
	}
	for _, k := range []string{"left", "op", "right"} {
		if v, ok := obj[k]; !ok || string(v) == "null" {
			return node{}, fmt.Errorf("%s.%s: required", path, k)
		}
	}
	var opName string
	if err := json.Unmarshal(obj["op"], &opName); err != nil {
		return node{}, fmt.Errorf("%s.op: must be a string, one of %s", path, operatorNames())
	}
	op, ok := operators[opName]
	if !ok {
		return node{}, fmt.Errorf("%s.op: unknown operator %q; use one of %s", path, opName, operatorNames())
	}
	left, err := parseOperand(obj["left"], path+".left")
	if err != nil {
		return node{}, err
	}
	right, err := parseOperand(obj["right"], path+".right")
	if err != nil {
		return node{}, err
	}
	c.comparisons = append(c.comparisons, comparison{left: left, right: right, op: op})
	return node{group: leaf, cmp: len(c.comparisons) - 1}, nil
}

// classify derives the rule's kind and collects what data it reads.
func (c *Compiled) classify() error {
	var streamOnly, dailyOnly string
	seenInd := map[string]bool{}
	seenField := map[string]bool{}
	for _, cmp := range c.comparisons {
		for _, o := range []Operand{cmp.left, cmp.right} {
			switch o.kind() {
			case KindStream:
				if streamOnly == "" {
					streamOnly = o.Label()
				}
			case KindDaily:
				if dailyOnly == "" {
					dailyOnly = o.Label()
				}
			}
			switch v := o.(type) {
			case indicatorOperand:
				if !seenInd[v.spec.Key] {
					seenInd[v.spec.Key] = true
					c.Indicators = append(c.Indicators, v.spec)
				}
			case fieldOperand:
				if !seenField[v.path] {
					seenField[v.path] = true
					c.Fields = append(c.Fields, v.path)
				}
			}
		}
	}
	if streamOnly != "" && dailyOnly != "" {
		return fmt.Errorf("condition: %s runs on the live stream but %s needs daily data; split them into two rules", streamOnly, dailyOnly)
	}
	c.Kind = KindStream
	if dailyOnly != "" {
		c.Kind = KindDaily
	}
	return nil
}

func keys(m map[string]json.RawMessage) string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, fmt.Sprintf("%q", k))
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}
