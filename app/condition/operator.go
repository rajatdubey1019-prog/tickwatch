package condition

import (
	"sort"
	"strings"
)

// Operator decides a comparison from its previous and current sides.
type Operator func(prev, cur Pair) bool

// operators is the operator registry: the key is the operator's JSON name.
var operators = map[string]Operator{
	"gt":  func(_, c Pair) bool { return c.L > c.R },
	"gte": func(_, c Pair) bool { return c.L >= c.R },
	"lt":  func(_, c Pair) bool { return c.L < c.R },
	"lte": func(_, c Pair) bool { return c.L <= c.R },
	// A crossing needs a previous value: the first tick is never a crossing.
	"crosses_above": func(p, c Pair) bool { return p.OK && p.L <= p.R && c.L > c.R },
	"crosses_below": func(p, c Pair) bool { return p.OK && p.L >= p.R && c.L < c.R },
}

func operatorNames() string {
	names := make([]string, 0, len(operators))
	for k := range operators {
		names = append(names, k)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}
