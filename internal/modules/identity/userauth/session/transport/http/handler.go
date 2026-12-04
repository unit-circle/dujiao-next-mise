package sessionhttp

import (
	"context"
	userauthapp "github.com/dujiao-next/internal/modules/identity/userauth/application"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
	"strings"
)

type UserSessionsService interface {
	ListUserSessions(context.Context, uint, string) ([]userauthapp.UserSessionItem, error)
	RevokeUserSession(context.Context, uint, string, string, bool) (bool, error)
}
type UserSessionsHandler struct{ service UserSessionsService }

func NewUserSessionsHandler(service UserSessionsService) *UserSessionsHandler {
	return &UserSessionsHandler{service: service}
}

// All routes, including logout, belong to the authenticated storefront group.
func RegisterUserSessionRoutes(user gin.IRoutes, handler *UserSessionsHandler) {
	user.GET("/me/sessions", handler.List)
	user.DELETE("/me/sessions/:id", handler.Revoke)
	user.POST("/me/sessions/revoke-all", handler.RevokeAll)
	user.POST("/auth/logout", handler.Logout)
}
func sessionRequest(c *gin.Context) (uint, string, bool) {
	c.Header("Cache-Control", "no-store")
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return 0, "", false
	}
	return uid, strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer "), true
}
func (h *UserSessionsHandler) List(c *gin.Context) {
	uid, token, ok := sessionRequest(c)
	if !ok {
		return
	}
	items, err := h.service.ListUserSessions(c.Request.Context(), uid, token)
	if err != nil {
		ginutil.RespondError(c, response.CodeUnauthorized, "error.token_revoked", nil)
		return
	}
	response.Success(c, gin.H{"items": items})
}
func (h *UserSessionsHandler) Revoke(c *gin.Context)    { h.revoke(c, c.Param("id"), false) }
func (h *UserSessionsHandler) RevokeAll(c *gin.Context) { h.revoke(c, "", true) }
func (h *UserSessionsHandler) Logout(c *gin.Context)    { h.revoke(c, "", false) }
func (h *UserSessionsHandler) revoke(c *gin.Context, id string, all bool) {
	uid, token, ok := sessionRequest(c)
	if !ok {
		return
	}
	current, err := h.service.RevokeUserSession(c.Request.Context(), uid, token, id, all)
	if err != nil {
		ginutil.RespondError(c, response.CodeForbidden, "error.token_invalid", nil)
		return
	}
	response.Success(c, gin.H{"revoked": true, "current": current})
}
