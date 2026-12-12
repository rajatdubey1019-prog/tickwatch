// Package service reads alerts for the API.
package service

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/rajatdubey1019-prog/tickwatch/app/alerts"
	"github.com/rajatdubey1019-prog/tickwatch/app/alerts/repository"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/apierr"
)

const maxAlerts = 5000

// Service reads alerts.
type Service struct{ repo *repository.Repository }

// New returns the alerts service.
func New(repo *repository.Repository) *Service { return &Service{repo: repo} }

// List returns a user's alerts detected at or after since ("" means all).
func (s *Service) List(ctx context.Context, userID, since string) ([]alerts.Alert, error) {
	t, err := ParseTime(since)
	if err != nil {
		return nil, apierr.BadRequest("since: %v", err)
	}
	return s.repo.ListSince(ctx, userID, t, maxAlerts)
}

// ParseTime accepts RFC 3339 or unix seconds or milliseconds; "" is the zero time.
func ParseTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if f > 1e11 {
			return time.UnixMilli(int64(f)).UTC(), nil
		}
		return time.Unix(0, int64(f*1e9)).UTC(), nil
	}
	return time.Time{}, &apierr.Error{Message: "must be an RFC 3339 time like 2026-12-12T15:00:00Z or unix seconds, got " + strconv.Quote(s)}
}
