package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	alertctl "github.com/rajatdubey1019-prog/tickwatch/app/alerts/controller"
	alertrepo "github.com/rajatdubey1019-prog/tickwatch/app/alerts/repository"
	alertsvc "github.com/rajatdubey1019-prog/tickwatch/app/alerts/service"
	dailyctl "github.com/rajatdubey1019-prog/tickwatch/app/daily/controller"
	dailysvc "github.com/rajatdubey1019-prog/tickwatch/app/daily/service"
	mdservice "github.com/rajatdubey1019-prog/tickwatch/app/marketdata/service"
	mdworker "github.com/rajatdubey1019-prog/tickwatch/app/marketdata/worker"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/config"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/database"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/httpserver"
	rulectl "github.com/rajatdubey1019-prog/tickwatch/app/rules/controller"
	rulerepo "github.com/rajatdubey1019-prog/tickwatch/app/rules/repository"
	rulesvc "github.com/rajatdubey1019-prog/tickwatch/app/rules/service"
	streamctl "github.com/rajatdubey1019-prog/tickwatch/app/stream/controller"
	streamrepo "github.com/rajatdubey1019-prog/tickwatch/app/stream/repository"
	streamsvc "github.com/rajatdubey1019-prog/tickwatch/app/stream/service"
)

func newServeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Run the HTTP API, the live price stream and the rule engines",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			return serve(cmd.Context(), cfg)
		},
	}
}

func serve(ctx context.Context, cfg config.Config) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)

	db, err := database.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()

	md := mdservice.New(cfg.APIKey, cfg.CreditsPerMinute, log)
	feed := mdworker.New(cfg.APIKey, log)
	alerts := alertrepo.New(db)
	engine := streamsvc.New(log, streamrepo.New(db, alerts), feed, md)
	rules := rulesvc.New(rulerepo.New(db), engine)

	all, err := rules.All(ctx)
	if err != nil {
		return fmt.Errorf("load rules: %w", err)
	}
	if err := engine.Restore(ctx, all); err != nil {
		return err
	}
	engineDone := make(chan struct{})
	go func() {
		engine.Run(ctx)
		close(engineDone)
	}()
	go feed.Run(ctx, engine.Submit)

	router := httpserver.New(log,
		rulectl.New(rules),
		alertctl.New(alertsvc.New(alerts)),
		dailyctl.New(dailysvc.New(md, rules)),
		streamctl.New(engine),
	)
	srv := &http.Server{Addr: cfg.Addr, Handler: router, ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("listening", "addr", cfg.Addr, "db", cfg.DBPath)

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
	stop()
	<-engineDone
	log.Info("stopped")
	return nil
}
