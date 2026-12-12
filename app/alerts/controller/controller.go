// Package controller exposes the alerts API.
package controller

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/rajatdubey1019-prog/tickwatch/app/alerts/service"
	"github.com/rajatdubey1019-prog/tickwatch/app/platform/httpserver"
)

// Controller serves /users/{user_id}/alerts.
type Controller struct{ svc *service.Service }

// New returns the alerts controller.
func New(svc *service.Service) *Controller { return &Controller{svc: svc} }

// Register adds the routes.
func (ctl *Controller) Register(r gin.IRouter) {
	r.GET("/users/:user_id/alerts", ctl.list)
}

func (ctl *Controller) list(c *gin.Context) {
	list, err := ctl.svc.List(c.Request.Context(), c.Param("user_id"), c.Query("since"))
	if err != nil {
		httpserver.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"alerts": list})
}
