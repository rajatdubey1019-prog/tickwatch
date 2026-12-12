// Package controller exposes the rules API.
package controller

import (
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/rajatdubey1019-prog/tickwatch/app/platform/apierr"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/httpserver"
	"github.com/rajatdubey1019-prog/tickwatch/app/rules"
	"github.com/rajatdubey1019-prog/tickwatch/app/rules/service"
)

const maxBody = 1 << 20

// Controller serves /users/{user_id}/rules.
type Controller struct{ svc *service.Service }

// New returns the rules controller.
func New(svc *service.Service) *Controller { return &Controller{svc: svc} }

// Register adds the routes.
func (ctl *Controller) Register(r gin.IRouter) {
	g := r.Group("/users/:user_id/rules")
	g.POST("", ctl.create)
	g.GET("", ctl.list)
	g.GET("/:rule_id", ctl.get)
	g.DELETE("/:rule_id", ctl.remove)
}

func (ctl *Controller) create(c *gin.Context) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxBody))
	if err != nil {
		httpserver.Fail(c, apierr.BadRequest("body: %v", err))
		return
	}
	rule, err := ctl.svc.Create(c.Request.Context(), c.Param("user_id"), body)
	if err != nil {
		httpserver.Fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, rule)
}

func (ctl *Controller) list(c *gin.Context) {
	list, err := ctl.svc.List(c.Request.Context(), c.Param("user_id"))
	if err != nil {
		httpserver.Fail(c, err)
		return
	}
	if list == nil {
		list = []*rules.Rule{}
	}
	c.JSON(http.StatusOK, gin.H{"rules": list})
}

func (ctl *Controller) get(c *gin.Context) {
	rule, err := ctl.svc.Get(c.Request.Context(), c.Param("user_id"), c.Param("rule_id"))
	if err != nil {
		httpserver.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, rule)
}

func (ctl *Controller) remove(c *gin.Context) {
	if err := ctl.svc.Delete(c.Request.Context(), c.Param("user_id"), c.Param("rule_id")); err != nil {
		httpserver.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": c.Param("rule_id")})
}
