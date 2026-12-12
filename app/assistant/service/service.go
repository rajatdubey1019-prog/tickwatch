package service

import (
	"context"

	"github.com/rajatdubey1019-prog/tickwatch/app/platform/apierr"
	"github.com/rajatdubey1019-prog/tickwatch/app/rules"
)

// RuleCreator creates rules through the normal rules API path.
type RuleCreator interface {
	Create(ctx context.Context, userID string, body []byte) (*rules.Rule, error)
}

// Service sets alerts from plain-language requests.
type Service struct{ rules RuleCreator }

// New returns the assistant service.
func New(rules RuleCreator) *Service { return &Service{rules: rules} }

// Ask parses text, creates the rule and returns it with a one-line reply.
func (s *Service) Ask(ctx context.Context, userID, text string) (*rules.Rule, string, error) {
	draft, err := Parse(text)
	if err != nil {
		return nil, "", apierr.BadRequest("%v", err)
	}
	rule, err := s.rules.Create(ctx, userID, draft.Body)
	if err != nil {
		return nil, "", err
	}
	return rule, "I set an alert for " + draft.Summary + ".", nil
}
