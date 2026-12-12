// Package controller exposes the alert assistant: plain words in, a rule out.
package controller

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/rajatdubey1019-prog/tickwatch/app/assistant/service"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/apierr"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/httpserver"
)

// Controller serves /users/{user_id}/assistant.
type Controller struct{ svc *service.Service }

// New returns the assistant controller.
func New(svc *service.Service) *Controller { return &Controller{svc: svc} }

// Register adds the routes.
func (ctl *Controller) Register(r gin.IRouter) {
	r.POST("/users/:user_id/assistant", ctl.ask)
}

func (ctl *Controller) ask(c *gin.Context) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 4096))
	if err != nil {
		httpserver.Fail(c, apierr.BadRequest("body: %v", err))
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		httpserver.Fail(c, apierr.BadRequest(`body: invalid JSON; expected {"text": "alert me when BTC crosses 100k"}`))
		return
	}
	rule, reply, err := ctl.svc.Ask(c.Request.Context(), c.Param("user_id"), req.Text)
	if err != nil {
		httpserver.Fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"reply": reply, "rule": rule})
}
