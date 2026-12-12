package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/rajatdubey1019-prog/tickwatch/app/indicator"
	mdservice "github.com/rajatdubey1019-prog/tickwatch/app/marketdata/service"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/config"
)

func newCheckCmd() *cobra.Command {
	var symbol, interval string
	var points int
	cmd := &cobra.Command{
		Use:   "check-indicators",
		Short: "Compare the engine's stream indicators with the API's on the same candles",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
			return checkIndicators(cmd.Context(), mdservice.New(cfg.APIKey, cfg.CreditsPerMinute, log), symbol, interval, points)
		},
	}
	cmd.Flags().StringVar(&symbol, "symbol", "BTC/USD", "symbol to check")
	cmd.Flags().StringVar(&interval, "interval", "1min", "stream interval")
	cmd.Flags().IntVar(&points, "points", 30, "latest candles to compare")
	return cmd
}

var checks = []struct {
	name    string
	params  map[string]string
	outputs []string
}{
	{"sma", map[string]string{"time_period": "20"}, []string{"sma"}},
	{"ema", map[string]string{"time_period": "20"}, []string{"ema"}},
	{"rsi", map[string]string{"time_period": "14"}, []string{"rsi"}},
	{"roc", map[string]string{"time_period": "10"}, []string{"roc"}},
	{"macd", map[string]string{}, []string{"macd", "macd_signal", "macd_hist"}},
	{"bbands", map[string]string{"time_period": "20"}, []string{"upper_band", "middle_band", "lower_band"}},
}

func checkIndicators(ctx context.Context, md *mdservice.Client, symbol, interval string, points int) error {
	candles, err := md.Candles(ctx, symbol, interval, 1000)
	if err != nil {
		return err
	}
	fmt.Printf("%s %s: %d closed candles, comparing the latest %d\n", symbol, interval, len(candles), points)
	worst := 0.0
	for _, c := range checks {
		ours := map[string]map[time.Time]float64{}
		inds := map[string]indicator.Indicator{}
		for _, out := range c.outputs {
			ind, err := indicator.New(c.name, c.params, out)
			if err != nil {
				return err
			}
			inds[out], ours[out] = ind, map[time.Time]float64{}
		}
		for _, cd := range candles {
			for out, ind := range inds {
				ind.Add(cd)
				if v, ok := ind.Value(out); ok {
					ours[out][cd.Start] = v
				}
			}
		}
		q := url.Values{"symbol": {symbol}, "interval": {interval}, "outputsize": {strconv.Itoa(points + 2)}, "timezone": {"UTC"}}
		for k, v := range c.params {
			q.Set(k, v)
		}
		body, err := md.Get(ctx, c.name, q, 0)
		if err != nil {
			return err
		}
		var resp struct {
			Values []map[string]string `json:"values"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return err
		}
		for _, out := range c.outputs {
			maxRel, n := 0.0, 0
			for _, row := range resp.Values {
				at, err := time.ParseInLocation(time.DateTime, row["datetime"], time.UTC)
				if err != nil {
					continue
				}
				mine, ok := ours[out][at]
				theirs, err := strconv.ParseFloat(row[out], 64)
				if !ok || err != nil {
					continue
				}
				rel := math.Abs(mine-theirs) / math.Max(math.Abs(theirs), 1e-9)
				maxRel = math.Max(maxRel, rel)
				n++
			}
			worst = math.Max(worst, maxRel)
			fmt.Printf("  %-8s %-12s points=%-3d max diff %.4f%%\n", c.name, out, n, maxRel*100)
		}
	}
	fmt.Printf("worst: %.4f%% (target under 0.5%%)\n", worst*100)
	return nil
}
