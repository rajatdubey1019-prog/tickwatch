// Package worker evaluates daily rules live: every minute, and right after a
// daily rule is created, it checks each rule and symbol for closed daily
// candles it has not seen yet and saves firings as alerts.
package worker

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/rajatdubey1019-prog/tickwatch/app/alerts"
	"github.com/rajatdubey1019-prog/tickwatch/app/condition"
	"github.com/rajatdubey1019-prog/tickwatch/app/daily/repository"
	"github.com/rajatdubey1019-prog/tickwatch/app/daily/service"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/ids"
	"github.com/rajatdubey1019-prog/tickwatch/app/rules"
)

const (
	every       = time.Minute
	concurrency = 8
)

type key struct{ rule, symbol string }

// Worker runs daily rules.
type Worker struct {
	log  *slog.Logger
	svc  *service.Service
	repo *repository.Repository

	mu     sync.Mutex
	rules  map[string]*rules.Rule
	states map[key]service.State
	kick   chan struct{}
}

// New returns a daily worker.
func New(log *slog.Logger, svc *service.Service, repo *repository.Repository) *Worker {
	return &Worker{log: log, svc: svc, repo: repo, rules: map[string]*rules.Rule{}, states: map[key]service.State{}, kick: make(chan struct{}, 1)}
}

// Restore loads saved state and the daily rules, before Run.
func (w *Worker) Restore(ctx context.Context, all []*rules.Rule) error {
	saved, err := w.repo.LoadAll(ctx)
	if err != nil {
		return err
	}
	for _, s := range saved {
		var st service.State
		if json.Unmarshal(s.Data, &st) == nil {
			w.states[key{s.RuleID, s.Symbol}] = st
		}
	}
	for _, r := range all {
		w.RuleAdded(r)
	}
	return nil
}

// RuleAdded starts evaluating a daily rule.
func (w *Worker) RuleAdded(r *rules.Rule) {
	if r.Kind != condition.KindDaily {
		return
	}
	w.mu.Lock()
	w.rules[r.ID] = r
	w.mu.Unlock()
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// RuleRemoved stops evaluating a rule.
func (w *Worker) RuleRemoved(r *rules.Rule) {
	w.mu.Lock()
	delete(w.rules, r.ID)
	for _, sym := range r.Symbols {
		delete(w.states, key{r.ID, sym})
	}
	w.mu.Unlock()
}

// Run evaluates until ctx ends.
func (w *Worker) Run(ctx context.Context) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		w.cycle(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-w.kick:
		}
	}
}

func (w *Worker) cycle(ctx context.Context) {
	w.mu.Lock()
	var jobs []key
	for _, r := range w.rules {
		for _, sym := range r.Symbols {
			jobs = append(jobs, key{r.ID, sym})
		}
	}
	w.mu.Unlock()

	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for _, k := range jobs {
		sem <- struct{}{}
		wg.Add(1)
		go func(k key) {
			defer func() { <-sem; wg.Done() }()
			w.advance(ctx, k)
		}(k)
	}
	wg.Wait()
}

func (w *Worker) advance(ctx context.Context, k key) {
	w.mu.Lock()
	r, ok := w.rules[k.rule]
	st := w.states[k]
	w.mu.Unlock()
	if !ok {
		return
	}
	fired, changed, err := w.svc.Advance(ctx, r, k.symbol, &st)
	if err != nil {
		w.log.Warn("daily evaluation failed", "rule", k.rule, "symbol", k.symbol, "err", err)
		return
	}
	if !changed {
		return
	}
	now := time.Now().UTC()
	list := make([]alerts.Alert, 0, len(fired))
	for _, f := range fired {
		day, _ := time.Parse(time.DateOnly, f.Date)
		list = append(list, alerts.Alert{ID: ids.New("a"), UserID: r.UserID, RuleID: r.ID, Symbol: k.symbol,
			TriggeredAt: day, ReceivedAt: now, DetectedAt: now, Values: f.Values})
	}
	data, _ := json.Marshal(st)
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, still := w.rules[k.rule]; !still {
		return
	}
	if err := w.repo.Save(ctx, list, repository.State{RuleID: k.rule, Symbol: k.symbol, Data: data}); err != nil {
		w.log.Error("save daily alerts", "rule", k.rule, "symbol", k.symbol, "err", err)
		return
	}
	w.states[k] = st
}
