// Package service is the stream engine. Every tick goes to the rules of its
// own symbol only (an index from symbol to rules), updates that symbol's
// candles and indicators, and each rule that turns true is saved as an alert
// in the same transaction as the state that says it fired.
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log/slog"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rajatdubey1019-prog/tickwatch/app/alerts"
	"github.com/rajatdubey1019-prog/tickwatch/app/condition"
	"github.com/rajatdubey1019-prog/tickwatch/app/indicator"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/apierr"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/ids"
	"github.com/rajatdubey1019-prog/tickwatch/app/rules"
	"github.com/rajatdubey1019-prog/tickwatch/app/stream/repository"
)

const (
	evalPrefix  = "EVAL:"
	warmupSize  = 500
	flushEvery  = 2 * time.Second
	shardBuffer = 4096
)

// IsEval reports whether a symbol only gets ticks from POST /eval/ticks.
func IsEval(symbol string) bool { return strings.HasPrefix(symbol, evalPrefix) }

// Feed is the live price stream.
type Feed interface {
	Subscribe(symbols ...string)
}

// Warmer loads closed candles to warm indicators up.
type Warmer interface {
	Candles(ctx context.Context, symbol, interval string, n int) ([]indicator.Candle, error)
}

// Tick is one trade price.
type Tick struct {
	Symbol string
	Price  float64
	// At is the tick's own timestamp.
	At time.Time
	// ReceivedAt is when the engine received it.
	ReceivedAt time.Time
}

// Engine evaluates stream rules on ticks.
type Engine struct {
	log    *slog.Logger
	repo   *repository.Repository
	feed   Feed
	warmer Warmer

	mu      sync.RWMutex
	symbols map[string]*symbolState
	index   map[string][]*rules.Rule

	shards []chan Tick
}

// New returns an engine. Call Restore, then Run.
func New(log *slog.Logger, repo *repository.Repository, feed Feed, warmer Warmer) *Engine {
	e := &Engine{
		log:     log,
		repo:    repo,
		feed:    feed,
		warmer:  warmer,
		symbols: map[string]*symbolState{},
		index:   map[string][]*rules.Rule{},
		shards:  make([]chan Tick, max(4, runtime.NumCPU()*2)),
	}
	for i := range e.shards {
		e.shards[i] = make(chan Tick, shardBuffer)
	}
	return e
}

// Run processes live ticks and flushes state until ctx ends.
func (e *Engine) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, ch := range e.shards {
		wg.Add(1)
		go func(ch chan Tick) {
			defer wg.Done()
			e.consume(ctx, ch)
		}(ch)
	}
	t := time.NewTicker(flushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			e.flush(context.Background())
			return
		case <-t.C:
			e.flush(ctx)
		}
	}
}

// Submit queues a live tick. Ticks of one symbol keep their order.
func (e *Engine) Submit(symbol string, price float64, at time.Time) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(symbol))
	e.shards[h.Sum32()%uint32(len(e.shards))] <- Tick{Symbol: symbol, Price: price, At: at, ReceivedAt: time.Now().UTC()}
}

func (e *Engine) consume(ctx context.Context, ch chan Tick) {
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-ch:
			st := e.state(t.Symbol)
			st.mu.Lock()
			if t.At.Before(st.lastTime) {
				st.mu.Unlock()
				continue
			}
			fired, states := e.apply(st, t)
			if len(fired) > 0 {
				if err := e.repo.Save(ctx, fired, states, nil); err != nil {
					e.log.Error("save alerts", "symbol", t.Symbol, "err", err)
				}
			}
			st.mu.Unlock()
		}
	}
}

// Ingest applies ticks all or nothing, through the same path as live ticks,
// and returns once their alerts and state are saved.
func (e *Engine) Ingest(ctx context.Context, ticks []Tick) error {
	names := map[string]bool{}
	for _, t := range ticks {
		names[t.Symbol] = true
	}
	order := make([]string, 0, len(names))
	for n := range names {
		order = append(order, n)
	}
	sort.Strings(order)
	states := make(map[string]*symbolState, len(order))
	for _, n := range order {
		st := e.state(n)
		st.mu.Lock()
		defer st.mu.Unlock()
		states[n] = st
	}

	last := make(map[string]time.Time, len(order))
	for n, st := range states {
		last[n] = st.lastTime
	}
	for i, t := range ticks {
		if prev := last[t.Symbol]; t.At.Before(prev) {
			return apierr.BadRequest("ticks[%d]: %s timestamp %s is before the previous tick at %s",
				i, t.Symbol, ids.FormatTime(t.At), ids.FormatTime(prev))
		}
		last[t.Symbol] = t.At
	}

	var fired []alerts.Alert
	for _, t := range ticks {
		f, _ := e.apply(states[t.Symbol], t)
		fired = append(fired, f...)
	}
	var ruleRows []repository.RuleState
	var symRows []repository.SymbolState
	for _, st := range states {
		r, s := st.snapshot()
		ruleRows = append(ruleRows, r...)
		symRows = append(symRows, s)
	}
	if err := e.repo.Save(ctx, fired, ruleRows, symRows); err != nil {
		return fmt.Errorf("save eval ticks: %w", err)
	}
	return nil
}

// apply runs one tick on st, which the caller holds locked.
func (e *Engine) apply(st *symbolState, t Tick) ([]alerts.Alert, []repository.RuleState) {
	for _, s := range st.series {
		s.Tick(t.At, t.Price)
	}
	st.lastTime, st.price, st.hasPrice, st.dirty = t.At, t.Price, true, true

	e.mu.RLock()
	list := e.index[st.symbol]
	e.mu.RUnlock()

	var fired []alerts.Alert
	var states []repository.RuleState
	env := tickEnv{st: st}
	for _, r := range list {
		rs, ok := st.rules[r.ID]
		if !ok {
			rs = &condition.State{}
			st.rules[r.ID] = rs
		}
		ok, values := r.Compiled.Evaluate(env, rs)
		if !ok {
			continue
		}
		fired = append(fired, alerts.Alert{
			ID:          ids.New("a"),
			UserID:      r.UserID,
			RuleID:      r.ID,
			Symbol:      st.symbol,
			TriggeredAt: t.At,
			ReceivedAt:  t.ReceivedAt,
			DetectedAt:  time.Now().UTC(),
			Values:      values,
		})
		data, _ := json.Marshal(rs)
		states = append(states, repository.RuleState{RuleID: r.ID, Symbol: st.symbol, Data: data})
	}
	return fired, states
}

// RuleAdded indexes a stream rule and prepares its symbols.
func (e *Engine) RuleAdded(r *rules.Rule) {
	if r.Kind != condition.KindStream {
		return
	}
	e.mu.Lock()
	for _, sym := range r.Symbols {
		list := e.index[sym]
		next := make([]*rules.Rule, 0, len(list)+1)
		next = append(next, list...)
		e.index[sym] = append(next, r)
	}
	e.mu.Unlock()

	var live []string
	for _, sym := range r.Symbols {
		st := e.state(sym)
		st.mu.Lock()
		warm := st.track(r, e.log)
		st.mu.Unlock()
		if IsEval(sym) {
			continue
		}
		live = append(live, sym)
		for _, iv := range warm {
			go e.warm(sym, iv)
		}
	}
	if len(live) > 0 {
		e.feed.Subscribe(live...)
	}
}

// RuleRemoved drops a rule from the index and its state.
func (e *Engine) RuleRemoved(r *rules.Rule) {
	e.mu.Lock()
	for _, sym := range r.Symbols {
		list := e.index[sym]
		next := make([]*rules.Rule, 0, len(list))
		for _, x := range list {
			if x.ID != r.ID {
				next = append(next, x)
			}
		}
		if len(next) == 0 {
			delete(e.index, sym)
		} else {
			e.index[sym] = next
		}
	}
	e.mu.Unlock()
	for _, sym := range r.Symbols {
		st := e.state(sym)
		st.mu.Lock()
		delete(st.rules, r.ID)
		st.mu.Unlock()
	}
}

// Restore loads saved state and the rules, before Run.
func (e *Engine) Restore(ctx context.Context, all []*rules.Rule) error {
	syms, err := e.repo.LoadSymbols(ctx)
	if err != nil {
		return fmt.Errorf("load symbol state: %w", err)
	}
	for _, s := range syms {
		st, err := decodeSymbol(s)
		if err != nil {
			e.log.Warn("skip symbol state", "symbol", s.Symbol, "err", err)
			continue
		}
		e.symbols[s.Symbol] = st
	}
	states, err := e.repo.LoadRules(ctx)
	if err != nil {
		return fmt.Errorf("load rule state: %w", err)
	}
	for _, rs := range states {
		var cs condition.State
		if err := json.Unmarshal(rs.Data, &cs); err != nil {
			continue
		}
		e.state(rs.Symbol).rules[rs.RuleID] = &cs
	}
	for _, r := range all {
		e.RuleAdded(r)
	}
	e.log.Info("stream state restored", "symbols", len(syms), "rule_states", len(states), "rules", len(all))
	return nil
}

func (e *Engine) warm(symbol, interval string) {
	for attempt := 0; attempt < 3; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		candles, err := e.warmer.Candles(ctx, symbol, interval, warmupSize)
		cancel()
		if err != nil {
			e.log.Warn("warm-up failed", "symbol", symbol, "interval", interval, "err", err)
			time.Sleep(5 * time.Second)
			continue
		}
		st := e.state(symbol)
		st.mu.Lock()
		if s := st.series[interval]; s != nil {
			s.Seed(candles)
		}
		st.mu.Unlock()
		e.log.Info("warmed up", "symbol", symbol, "interval", interval, "candles", len(candles))
		return
	}
}

// flush saves the state of every symbol that changed.
func (e *Engine) flush(ctx context.Context) {
	e.mu.RLock()
	list := make([]*symbolState, 0, len(e.symbols))
	for _, st := range e.symbols {
		list = append(list, st)
	}
	e.mu.RUnlock()
	var ruleRows []repository.RuleState
	var symRows []repository.SymbolState
	for _, st := range list {
		st.mu.Lock()
		if st.dirty {
			r, s := st.snapshot()
			ruleRows = append(ruleRows, r...)
			symRows = append(symRows, s)
		}
		st.mu.Unlock()
	}
	if err := e.repo.Save(ctx, nil, ruleRows, symRows); err != nil {
		e.log.Error("flush state", "err", err)
	}
}

func (e *Engine) state(symbol string) *symbolState {
	e.mu.RLock()
	st, ok := e.symbols[symbol]
	e.mu.RUnlock()
	if ok {
		return st
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if st, ok := e.symbols[symbol]; ok {
		return st
	}
	st = newSymbolState(symbol)
	e.symbols[symbol] = st
	return st
}
