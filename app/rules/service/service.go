// Package service validates rules and tells the engines when rules come and go.
package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/rajatdubey1019-prog/tickwatch/app/condition"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/apierr"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/ids"
	"github.com/rajatdubey1019-prog/tickwatch/app/rules"
	"github.com/rajatdubey1019-prog/tickwatch/app/rules/repository"
)

// Listener is told when a rule is added or removed.
type Listener interface {
	RuleAdded(r *rules.Rule)
	RuleRemoved(r *rules.Rule)
}

// Service manages rules.
type Service struct {
	repo      *repository.Repository
	listeners []Listener
}

// New returns a rule service.
func New(repo *repository.Repository) *Service { return &Service{repo: repo} }

// Subscribe adds listeners told about every rule added or removed. Call it
// before serving requests.
func (s *Service) Subscribe(listeners ...Listener) { s.listeners = append(s.listeners, listeners...) }

const maxSymbols = 500

type createRequest struct {
	Name      string          `json:"name"`
	Symbols   []string        `json:"symbols"`
	Condition json.RawMessage `json:"condition"`
}

// Create validates body and stores the rule.
func (s *Service) Create(ctx context.Context, userID string, body []byte) (*rules.Rule, error) {
	var req createRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, apierr.BadRequest("body: invalid JSON (%v); expected {\"name\": ..., \"symbols\": [...], \"condition\": {...}}", err)
	}
	symbols, err := normalizeSymbols(req.Symbols)
	if err != nil {
		return nil, err
	}
	compiled, err := condition.Parse(req.Condition)
	if err != nil {
		return nil, apierr.BadRequest("%v", err)
	}
	var cond bytes.Buffer
	if err := json.Compact(&cond, req.Condition); err != nil {
		return nil, apierr.BadRequest("condition: %v", err)
	}
	rule := &rules.Rule{
		ID:        ids.New("r"),
		UserID:    userID,
		Name:      strings.TrimSpace(req.Name),
		Symbols:   symbols,
		Condition: cond.Bytes(),
		Kind:      compiled.Kind,
		CreatedAt: time.Now().UTC(),
		Compiled:  compiled,
	}
	if err := s.repo.Insert(ctx, rule); err != nil {
		return nil, err
	}
	for _, l := range s.listeners {
		l.RuleAdded(rule)
	}
	return rule, nil
}

// List returns a user's rules.
func (s *Service) List(ctx context.Context, userID string) ([]*rules.Rule, error) {
	list, err := s.repo.ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	return compileAll(list)
}

// Get returns one of a user's rules.
func (s *Service) Get(ctx context.Context, userID, ruleID string) (*rules.Rule, error) {
	r, err := s.repo.Get(ctx, userID, ruleID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, apierr.NotFound("rule %q not found for user %q", ruleID, userID)
	}
	if err != nil {
		return nil, err
	}
	if err := compile(r); err != nil {
		return nil, err
	}
	return r, nil
}

// Delete removes one of a user's rules.
func (s *Service) Delete(ctx context.Context, userID, ruleID string) error {
	r, err := s.Get(ctx, userID, ruleID)
	if err != nil {
		return err
	}
	if err := s.repo.Delete(ctx, userID, ruleID); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return apierr.NotFound("rule %q not found for user %q", ruleID, userID)
		}
		return err
	}
	for _, l := range s.listeners {
		l.RuleRemoved(r)
	}
	return nil
}

// All returns every stored rule, compiled, for startup.
func (s *Service) All(ctx context.Context) ([]*rules.Rule, error) {
	list, err := s.repo.All(ctx)
	if err != nil {
		return nil, err
	}
	return compileAll(list)
}

func compileAll(list []*rules.Rule) ([]*rules.Rule, error) {
	out := make([]*rules.Rule, 0, len(list))
	for _, r := range list {
		if err := compile(r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func compile(r *rules.Rule) error {
	c, err := condition.Parse(r.Condition)
	if err != nil {
		return err
	}
	r.Compiled, r.Kind = c, c.Kind
	return nil
}

func normalizeSymbols(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, apierr.BadRequest(`symbols: required, a non-empty array like ["EUR/USD", "AAPL"]`)
	}
	if len(in) > maxSymbols {
		return nil, apierr.BadRequest("symbols: at most %d per rule, got %d", maxSymbols, len(in))
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for i, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, apierr.BadRequest("symbols[%d]: must be a non-empty string", i)
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}
