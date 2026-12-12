// Package worker keeps a WebSocket connection to the Twelve Data price stream
// open, resubscribes after every reconnect and hands each tick to a sink.
package worker

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	wsURL          = "wss://ws.twelvedata.com/v1/quotes/price"
	heartbeatEvery = 10 * time.Second
	readTimeout    = 30 * time.Second
	maxBackoff     = 5 * time.Second
	subscribeChunk = 100
)

// Sink receives every price tick.
type Sink func(symbol string, price float64, at time.Time)

// Feed is the live price stream.
type Feed struct {
	key string
	log *slog.Logger

	mu      sync.Mutex
	symbols map[string]struct{}
	conn    *websocket.Conn
	writeMu sync.Mutex
}

// New returns a feed for the API key.
func New(key string, log *slog.Logger) *Feed {
	return &Feed{key: key, log: log, symbols: map[string]struct{}{}}
}

// Subscribe adds symbols to the stream; it is safe to call at any time.
func (f *Feed) Subscribe(symbols ...string) {
	f.mu.Lock()
	var fresh []string
	for _, s := range symbols {
		if _, ok := f.symbols[s]; !ok {
			f.symbols[s] = struct{}{}
			fresh = append(fresh, s)
		}
	}
	conn := f.conn
	f.mu.Unlock()
	if conn != nil && len(fresh) > 0 {
		f.subscribe(conn, fresh)
	}
}

// Run keeps the stream connected until ctx ends.
func (f *Feed) Run(ctx context.Context, sink Sink) {
	backoff := 500 * time.Millisecond
	for ctx.Err() == nil {
		started := time.Now()
		err := f.session(ctx, sink)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > time.Minute {
			backoff = 500 * time.Millisecond
		}
		f.log.Warn("price stream disconnected, reconnecting", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func (f *Feed) session(ctx context.Context, sink Sink) error {
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := dialer.DialContext(ctx, wsURL+"?apikey="+f.key, nil)
	if err != nil {
		return err
	}
	defer conn.Close()

	f.mu.Lock()
	f.conn = conn
	all := make([]string, 0, len(f.symbols))
	for s := range f.symbols {
		all = append(all, s)
	}
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.conn = nil
		f.mu.Unlock()
	}()
	f.log.Info("price stream connected", "symbols", len(all))
	f.subscribe(conn, all)

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(heartbeatEvery)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				_ = conn.Close()
				return
			case <-t.C:
				f.write(conn, map[string]string{"action": "heartbeat"})
			}
		}
	}()

	for {
		_ = conn.SetReadDeadline(time.Now().Add(readTimeout))
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		var ev struct {
			Event     string          `json:"event"`
			Symbol    string          `json:"symbol"`
			Price     float64         `json:"price"`
			Timestamp float64         `json:"timestamp"`
			Status    string          `json:"status"`
			Fails     json.RawMessage `json:"fails"`
		}
		if err := json.Unmarshal(data, &ev); err != nil {
			continue
		}
		switch ev.Event {
		case "price":
			if ev.Symbol == "" || ev.Price <= 0 || ev.Timestamp <= 0 {
				continue
			}
			sec, frac := math.Modf(ev.Timestamp)
			at := time.Unix(int64(sec), int64(frac*1e9)).UTC()
			f.log.Debug("tick", "symbol", ev.Symbol, "price", ev.Price, "lag_ms", time.Since(at).Milliseconds(), "raw", string(data))
			sink(ev.Symbol, ev.Price, at)
		case "subscribe-status":
			f.log.Info("subscribe status", "status", ev.Status, "fails", string(ev.Fails))
		}
	}
}

func (f *Feed) subscribe(conn *websocket.Conn, symbols []string) {
	for i := 0; i < len(symbols); i += subscribeChunk {
		chunk := symbols[i:min(i+subscribeChunk, len(symbols))]
		f.write(conn, map[string]any{"action": "subscribe", "params": map[string]string{"symbols": strings.Join(chunk, ",")}})
	}
}

func (f *Feed) write(conn *websocket.Conn, msg any) {
	f.writeMu.Lock()
	defer f.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := conn.WriteJSON(msg); err != nil {
		f.log.Warn("price stream write failed", "err", err)
	}
}
