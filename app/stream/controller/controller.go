// Package controller exposes POST /eval/ticks, which feeds ticks into the
// same engine path as the live stream.
package controller

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	alertsvc "github.com/rajatdubey1019-prog/tickwatch/app/alerts/service"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/apierr"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/httpserver"
	"github.com/rajatdubey1019-prog/tickwatch/app/stream/service"
)

const maxBody = 16 << 20

// Controller serves /eval/ticks.
type Controller struct{ engine *service.Engine }

// New returns the eval ticks controller.
func New(engine *service.Engine) *Controller { return &Controller{engine: engine} }

// Register adds the routes.
func (ctl *Controller) Register(r gin.IRouter) {
	r.POST("/eval/ticks", ctl.ticks)
}

type tickIn struct {
	Symbol    string          `json:"symbol"`
	Price     *float64        `json:"price"`
	Timestamp json.RawMessage `json:"timestamp"`
}

func (ctl *Controller) ticks(c *gin.Context) {
	received := time.Now().UTC()
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxBody))
	if err != nil {
		httpserver.Fail(c, apierr.BadRequest("body: %v", err))
		return
	}
	var req struct {
		Ticks *[]tickIn `json:"ticks"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		httpserver.Fail(c, apierr.BadRequest(`body: invalid JSON (%v); expected {"ticks": [{"symbol": "EVAL:A", "price": 1.0849, "timestamp": "2026-12-12T15:00:00.120Z"}]}`, err))
		return
	}
	if req.Ticks == nil {
		httpserver.Fail(c, apierr.BadRequest(`ticks: required, an array of {"symbol", "price", "timestamp"}`))
		return
	}
	ticks := make([]service.Tick, 0, len(*req.Ticks))
	for i, t := range *req.Ticks {
		sym := strings.TrimSpace(t.Symbol)
		if sym == "" {
			httpserver.Fail(c, apierr.BadRequest("ticks[%d].symbol: required", i))
			return
		}
		if t.Price == nil || math.IsNaN(*t.Price) || math.IsInf(*t.Price, 0) {
			httpserver.Fail(c, apierr.BadRequest("ticks[%d].price: required, a number", i))
			return
		}
		var ts string
		if err := json.Unmarshal(t.Timestamp, &ts); err != nil {
			ts = string(t.Timestamp)
		}
		at, err := alertsvc.ParseTime(ts)
		if err != nil || at.IsZero() {
			httpserver.Fail(c, apierr.BadRequest("ticks[%d].timestamp: required, an RFC 3339 time like 2026-12-12T15:00:00.120Z", i))
			return
		}
		ticks = append(ticks, service.Tick{Symbol: sym, Price: *t.Price, At: at, ReceivedAt: received})
	}
	if err := ctl.engine.Ingest(c.Request.Context(), ticks); err != nil {
		httpserver.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"accepted": len(ticks)})
}
