// Package service is the Twelve Data REST client: every call goes through one
// credit limiter, answers are cached by freshness, and identical calls in
// flight are shared.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const baseURL = "https://api.twelvedata.com"

// APIError is an error answer from Twelve Data.
type APIError struct {
	Code    int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("twelve data %d: %s", e.Code, e.Message) }

// Client calls the Twelve Data REST API.
type Client struct {
	key     string
	http    *http.Client
	log     *slog.Logger
	limiter *Limiter

	mu       sync.Mutex
	cache    map[string]cacheEntry
	inflight map[string]*call
}

type cacheEntry struct {
	body    []byte
	err     error
	expires time.Time
}

type call struct {
	done chan struct{}
	body []byte
	err  error
}

// New returns a client spending at most creditsPerMinute.
func New(key string, creditsPerMinute int, log *slog.Logger) *Client {
	return &Client{
		key:      key,
		http:     &http.Client{Timeout: 30 * time.Second},
		log:      log,
		limiter:  NewLimiter(creditsPerMinute),
		cache:    map[string]cacheEntry{},
		inflight: map[string]*call{},
	}
}

// Get calls endpoint with q. Answers, including API errors, are cached for ttl.
func (c *Client) Get(ctx context.Context, endpoint string, q url.Values, ttl time.Duration) ([]byte, error) {
	return c.GetFor(ctx, endpoint, q, func([]byte) time.Duration { return ttl })
}

// GetFor is Get with a cache lifetime that depends on the answer.
func (c *Client) GetFor(ctx context.Context, endpoint string, q url.Values, ttlOf func(body []byte) time.Duration) ([]byte, error) {
	key := endpoint + "?" + q.Encode()
	c.mu.Lock()
	if e, ok := c.cache[key]; ok && time.Now().Before(e.expires) {
		c.mu.Unlock()
		return e.body, e.err
	}
	if cl, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		select {
		case <-cl.done:
			return cl.body, cl.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	cl := &call{done: make(chan struct{})}
	c.inflight[key] = cl
	c.mu.Unlock()

	cl.body, cl.err = c.fetch(ctx, endpoint, q)

	c.mu.Lock()
	delete(c.inflight, key)
	var apiErr *APIError
	ttl := ttlOf(cl.body)
	if cl.err != nil {
		ttl = min(ttl, 10*time.Minute)
	}
	if ttl > 0 && (cl.err == nil || errors.As(cl.err, &apiErr) && apiErr.Code != http.StatusTooManyRequests) {
		c.cache[key] = cacheEntry{body: cl.body, err: cl.err, expires: time.Now().Add(ttl)}
	}
	c.mu.Unlock()
	close(cl.done)
	return cl.body, cl.err
}

func (c *Client) fetch(ctx context.Context, endpoint string, q url.Values) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		if err := c.limiter.Wait(ctx); err != nil {
			return nil, err
		}
		u := baseURL + "/" + endpoint + "?" + q.Encode() + "&apikey=" + url.QueryEscape(c.key)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		resp, err := c.http.Do(req)
		if err != nil {
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err // the URL carries the API key
			}
			return nil, fmt.Errorf("twelve data %s: %w", endpoint, err)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("twelve data %s: read: %w", endpoint, err)
		}
		code := resp.StatusCode
		var status struct {
			Status  string `json:"status"`
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &status)
		if status.Status == "error" && status.Code != 0 {
			code = status.Code
		}
		if code == http.StatusTooManyRequests && attempt < 3 {
			c.log.Warn("credits used up, waiting for the next minute", "endpoint", endpoint)
			c.limiter.Exhaust()
			continue
		}
		if code >= 400 || status.Status == "error" {
			return nil, &APIError{Code: code, Message: status.Message}
		}
		return body, nil
	}
}

// Limiter allows a fixed number of credits per wall-clock minute.
type Limiter struct {
	mu     sync.Mutex
	limit  int
	minute int64
	used   int
}

// NewLimiter returns a limiter for perMinute credits.
func NewLimiter(perMinute int) *Limiter { return &Limiter{limit: perMinute} }

// Wait blocks until a credit is available in the current minute.
func (l *Limiter) Wait(ctx context.Context) error {
	for {
		l.mu.Lock()
		now := time.Now()
		m := now.Unix() / 60
		if m != l.minute {
			l.minute, l.used = m, 0
		}
		if l.used < l.limit {
			l.used++
			l.mu.Unlock()
			return nil
		}
		wait := time.Unix((m+1)*60, 0).Sub(now) + 200*time.Millisecond
		l.mu.Unlock()
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

// Exhaust marks this minute's credits as used, after a 429 from the API.
func (l *Limiter) Exhaust() {
	l.mu.Lock()
	l.minute = time.Now().Unix() / 60
	l.used = l.limit
	l.mu.Unlock()
}
