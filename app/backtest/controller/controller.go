// Package controller exposes backtests: daily candles by default, or recent
// intraday bars when the request names a stream interval.
package controller

import (
	"context"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/rajatdubey1019-prog/tickwatch/app/backtest/service"
	dailysvc "github.com/rajatdubey1019-prog/tickwatch/app/daily/service"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/apierr"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/httpserver"
	"github.com/rajatdubey1019-prog/tickwatch/app/rules"
)

// Daily runs backtests on daily candles.
type Daily interface {
	Backtest(ctx context.Context, userID, ruleID string, days int) ([]dailysvc.Alert, []service.Summary, error)
}

// RuleGetter finds a user's rule.
type RuleGetter interface {
	Get(ctx context.Context, userID, ruleID string) (*rules.Rule, error)
}

// Controller serves /users/{user_id}/rules/{rule_id}/backtest.
type Controller struct {
	daily    Daily
	intraday *service.Intraday
	rules    RuleGetter
}

// New returns the backtest controller.
func New(daily Daily, intraday *service.Intraday, rules RuleGetter) *Controller {
	return &Controller{daily: daily, intraday: intraday, rules: rules}
}

// Register adds the routes.
func (ctl *Controller) Register(r gin.IRouter) {
	r.GET("/users/:user_id/rules/:rule_id/backtest", ctl.backtest)
}

func (ctl *Controller) backtest(c *gin.Context) {
	ctx, user, ruleID := c.Request.Context(), c.Param("user_id"), c.Param("rule_id")
	interval := c.DefaultQuery("interval", "1day")
	if interval == "1day" {
		days, err := intQuery(c, "days", 30, dailysvc.MaxDays)
		if err != nil {
			httpserver.Fail(c, err)
			return
		}
		list, summaries, err := ctl.daily.Backtest(ctx, user, ruleID, days)
		if err != nil {
			httpserver.Fail(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"alerts": list, "symbols": summaries})
		return
	}
	bars, err := intQuery(c, "bars", service.DefaultBars, service.MaxBars)
	if err != nil {
		httpserver.Fail(c, err)
		return
	}
	rule, err := ctl.rules.Get(ctx, user, ruleID)
	if err != nil {
		httpserver.Fail(c, err)
		return
	}
	list, summaries, err := ctl.intraday.Run(ctx, rule, interval, bars)
	if err != nil {
		httpserver.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"alerts": list, "symbols": summaries, "interval": interval, "bars": bars})
}

func intQuery(c *gin.Context, name string, def, maxVal int) (int, error) {
	s := c.Query(name)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, apierr.BadRequest("%s: must be a whole number from 1 to %d, got %q", name, maxVal, s)
	}
	return n, nil
}
