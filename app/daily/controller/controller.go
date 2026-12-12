// Package controller exposes daily backtests.
package controller

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/rajatdubey1019-prog/tickwatch/app/daily/service"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/apierr"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/httpserver"
)

// Controller serves /users/{user_id}/rules/{rule_id}/backtest.
type Controller struct{ svc *service.Service }

// New returns the backtest controller.
func New(svc *service.Service) *Controller { return &Controller{svc: svc} }

// Register adds the routes.
func (ctl *Controller) Register(r gin.IRouter) {
	r.GET("/users/:user_id/rules/:rule_id/backtest", ctl.backtest)
}

func (ctl *Controller) backtest(c *gin.Context) {
	days := 30
	if s := c.Query("days"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil {
			httpserver.Fail(c, apierr.BadRequest("days: must be a whole number from 1 to %d, got %q", service.MaxDays, s))
			return
		}
		days = n
	}
	list, err := ctl.svc.Backtest(c.Request.Context(), c.Param("user_id"), c.Param("rule_id"), days)
	if err != nil {
		httpserver.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"alerts": list})
}
