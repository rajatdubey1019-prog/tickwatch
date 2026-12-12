package service

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	alertrepo "github.com/rajatdubey1019-prog/tickwatch/app/alerts/repository"
	"github.com/rajatdubey1019-prog/tickwatch/app/condition"
	"github.com/rajatdubey1019-prog/tickwatch/app/indicator"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/apierr"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/database"
	"github.com/rajatdubey1019-prog/tickwatch/app/rules"
	"github.com/rajatdubey1019-prog/tickwatch/app/stream/repository"
)

type noFeed struct{}

func (noFeed) Subscribe(...string) {}

type noWarm struct{}

func (noWarm) Candles(context.Context, string, string, int) ([]indicator.Candle, error) {
	return nil, nil
}

func newEngine(t *testing.T, path string) (*Engine, *alertrepo.Repository) {
	t.Helper()
	db, err := database.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	alerts := alertrepo.New(db)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(log, repository.New(db, alerts), noFeed{}, noWarm{}), alerts
}

func rule(t *testing.T, id, cond string, symbols ...string) *rules.Rule {
	t.Helper()
	c, err := condition.Parse(json.RawMessage(cond))
	if err != nil {
		t.Fatal(err)
	}
	return &rules.Rule{ID: id, UserID: "u1", Symbols: symbols, Condition: json.RawMessage(cond), Kind: c.Kind, Compiled: c}
}

func ticks(start time.Time, sym string, prices ...float64) []Tick {
	out := make([]Tick, len(prices))
	for i, p := range prices {
		out[i] = Tick{Symbol: sym, Price: p, At: start.Add(time.Duration(i) * time.Second)}
	}
	return out
}

func TestIngestFiresOnceAndSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	start := time.Date(2026, 12, 12, 15, 0, 0, 0, time.UTC)
	r := rule(t, "r1", `{"left": {"price": {}}, "op": "crosses_above", "right": {"value": 1.085}}`, "EVAL:A")

	e, alerts := newEngine(t, path)
	if err := e.Restore(ctx, []*rules.Rule{r}); err != nil {
		t.Fatal(err)
	}
	if err := e.Ingest(ctx, ticks(start, "EVAL:A", 1.0849, 1.0852, 1.0853)); err != nil {
		t.Fatal(err)
	}
	got, _ := alerts.ListSince(ctx, "u1", time.Time{}, 100)
	if len(got) != 1 || !got[0].TriggeredAt.Equal(start.Add(time.Second)) {
		t.Fatalf("alerts = %+v, want one at the second tick", got)
	}

	// A new engine on the same database keeps the crossing state: the next
	// tick above the level is not a new crossing.
	e2, alerts2 := newEngine(t, path)
	if err := e2.Restore(ctx, []*rules.Rule{r}); err != nil {
		t.Fatal(err)
	}
	if err := e2.Ingest(ctx, ticks(start.Add(time.Minute), "EVAL:A", 1.0860, 1.0800, 1.0900)); err != nil {
		t.Fatal(err)
	}
	got, _ = alerts2.ListSince(ctx, "u1", time.Time{}, 100)
	if len(got) != 2 {
		t.Fatalf("after restart got %d alerts, want 2 (one old, one new crossing)", len(got))
	}
}

func TestIngestRejectsOutOfOrderAllOrNothing(t *testing.T) {
	ctx := context.Background()
	e, alerts := newEngine(t, filepath.Join(t.TempDir(), "t.db"))
	r := rule(t, "r1", `{"left": {"price": {}}, "op": "gt", "right": {"value": 0}}`, "EVAL:B")
	if err := e.Restore(ctx, []*rules.Rule{r}); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 12, 15, 0, 0, 0, time.UTC)
	bad := []Tick{{Symbol: "EVAL:B", Price: 1, At: start.Add(time.Second)}, {Symbol: "EVAL:B", Price: 2, At: start}}
	err := e.Ingest(ctx, bad)
	if status, _ := apierr.Status(err); status != 400 {
		t.Fatalf("err = %v, want a 400", err)
	}
	if got, _ := alerts.ListSince(ctx, "u1", time.Time{}, 10); len(got) != 0 {
		t.Fatalf("a rejected request saved %d alerts", len(got))
	}
}

func TestTickOnlyReachesItsSymbolsRules(t *testing.T) {
	ctx := context.Background()
	e, alerts := newEngine(t, filepath.Join(t.TempDir(), "t.db"))
	a := rule(t, "ra", `{"left": {"price": {}}, "op": "gt", "right": {"value": 0}}`, "EVAL:A")
	b := rule(t, "rb", `{"left": {"price": {}}, "op": "gt", "right": {"value": 0}}`, "EVAL:B")
	if err := e.Restore(ctx, []*rules.Rule{a, b}); err != nil {
		t.Fatal(err)
	}
	if err := e.Ingest(ctx, ticks(time.Now(), "EVAL:A", 5)); err != nil {
		t.Fatal(err)
	}
	got, _ := alerts.ListSince(ctx, "u1", time.Time{}, 10)
	if len(got) != 1 || got[0].RuleID != "ra" {
		t.Fatalf("alerts = %+v, want only rule ra", got)
	}
}
