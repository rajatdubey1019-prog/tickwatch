// Package rules holds the rule model shared by its controller, service and repository.
package rules

import (
	"encoding/json"
	"time"

	"github.com/rajatdubey1019-prog/tickwatch/app/condition"
)

// Rule is one user's alert definition.
type Rule struct {
	ID        string              `json:"rule_id"`
	UserID    string              `json:"-"`
	Name      string              `json:"name"`
	Symbols   []string            `json:"symbols"`
	Condition json.RawMessage     `json:"condition"`
	Kind      condition.Kind      `json:"kind"`
	CreatedAt time.Time           `json:"created_at"`
	Compiled  *condition.Compiled `json:"-"`
}
