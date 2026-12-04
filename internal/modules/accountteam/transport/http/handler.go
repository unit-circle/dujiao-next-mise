package accountteamhttp

import (
	"errors"
	"github.com/dujiao-next/internal/i18n"
	"github.com/dujiao-next/internal/modules/accountteam/application"
	"github.com/dujiao-next/internal/modules/accountteam/contract"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
	"net/http"
	"strconv"
	"strings"
)

type Handler struct{ service *application.Service }

func New(service *application.Service) *Handler { return &Handler{service: service} }
func (h *Handler) Register(routes gin.IRoutes, limit gin.HandlerFunc) {
	routes.GET("/me/team", h.overview)
	routes.GET("/me/team/wallet", h.wallet)
	routes.GET("/me/team/order-wallet/:order_no", h.orderWallet)
	routes.POST("/me/team", limit, h.create)
	routes.POST("/me/team/members", limit, h.invite)
	routes.PATCH("/me/team/members/:id", limit, h.update)
	routes.POST("/me/team/invitations/:id/accept", limit, h.accept)
}

func (h *Handler) wallet(c *gin.Context) {
	uid, rid, _, ok := identity(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Query("team_id"), 10, 32)
	if err != nil || id == 0 {
		fail(c, contract.ErrInvalid)
		return
	}
	amount, err := h.service.Wallet(c.Request.Context(), uid, rid, uint(id), "")
	if err != nil {
		fail(c, err)
		return
	}
	response.Success(c, gin.H{"balance": amount, "available_balance": amount, "currency": "CNY", "account_team_id": id})
}
func (h *Handler) orderWallet(c *gin.Context) {
	uid, rid, _, ok := identity(c)
	if !ok {
		return
	}
	amount, err := h.service.Wallet(c.Request.Context(), uid, rid, 0, c.Param("order_no"))
	if err != nil {
		fail(c, err)
		return
	}
	response.Success(c, gin.H{"balance": amount, "available_balance": amount, "currency": "CNY"})
}
func identity(c *gin.Context) (uint, uint, string, bool) {
	c.Header("Cache-Control", "no-store")
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return 0, 0, "", false
	}
	rid := reseller.RequestResellerID(c.Request.Context())
	if rid != 0 {
		fail(c, contract.ErrForbidden)
		return 0, 0, "", false
	}
	parts := strings.Fields(c.GetHeader("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		fail(c, contract.ErrForbidden)
		return 0, 0, "", false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16*1024)
	return uid, rid, parts[1], true
}
func (h *Handler) overview(c *gin.Context) {
	uid, rid, token, ok := identity(c)
	if !ok {
		return
	}
	result, err := h.service.Overview(c.Request.Context(), uid, rid, token)
	if err != nil {
		fail(c, err)
		return
	}
	response.Success(c, result)
}
func (h *Handler) create(c *gin.Context) {
	uid, rid, token, ok := identity(c)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name" binding:"required"`
	}
	if c.ShouldBindJSON(&req) != nil {
		fail(c, contract.ErrInvalid)
		return
	}
	result, err := h.service.Create(c.Request.Context(), uid, rid, token, req.Name)
	if err != nil {
		fail(c, err)
		return
	}
	response.Success(c, result)
}
func (h *Handler) invite(c *gin.Context) {
	uid, rid, token, ok := identity(c)
	if !ok {
		return
	}
	var req struct {
		Email       string `json:"email" binding:"required"`
		SpendLimit  string `json:"spend_limit" binding:"required"`
		CanPurchase bool   `json:"can_purchase"`
	}
	if c.ShouldBindJSON(&req) != nil {
		fail(c, contract.ErrInvalid)
		return
	}
	result, err := h.service.Invite(c.Request.Context(), uid, rid, token, req.Email, req.SpendLimit, req.CanPurchase)
	if err != nil {
		fail(c, err)
		return
	}
	response.Success(c, result)
}
func (h *Handler) update(c *gin.Context) {
	uid, rid, token, ok := identity(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		fail(c, contract.ErrInvalid)
		return
	}
	var req struct {
		SpendLimit  string `json:"spend_limit" binding:"required"`
		CanPurchase bool   `json:"can_purchase"`
		Enabled     bool   `json:"enabled"`
		Version     uint64 `json:"version"`
	}
	if c.ShouldBindJSON(&req) != nil {
		fail(c, contract.ErrInvalid)
		return
	}
	result, err := h.service.Update(c.Request.Context(), uid, rid, token, uint(id), req.SpendLimit, req.CanPurchase, req.Enabled, req.Version)
	if err != nil {
		fail(c, err)
		return
	}
	response.Success(c, result)
}
func (h *Handler) accept(c *gin.Context) {
	uid, rid, token, ok := identity(c)
	if !ok {
		return
	}
	result, err := h.service.Accept(c.Request.Context(), uid, rid, token, c.Param("id"))
	if err != nil {
		fail(c, err)
		return
	}
	response.Success(c, result)
}
func fail(c *gin.Context, err error) {
	status, code := response.CodeBadRequest, "invalid"
	switch {
	case errors.Is(err, contract.ErrForbidden):
		status, code = response.CodeForbidden, "forbidden"
	case errors.Is(err, contract.ErrRecentAuthentication):
		status, code = response.CodeForbidden, "recent_authentication"
	case errors.Is(err, contract.ErrMemberExists):
		code = "member_exists"
	case errors.Is(err, contract.ErrInvitationExpired):
		code = "invitation_expired"
	case errors.Is(err, contract.ErrLimitExceeded):
		code = "limit_exceeded"
	case errors.Is(err, contract.ErrConflict):
		code = "conflict"
	case errors.Is(err, contract.ErrInvalid):
	default:
		status, code = response.CodeInternal, "failed"
	}
	c.JSON(status, response.Response{StatusCode: status, Msg: i18n.T(i18n.ResolveLocale(c), "error.account_team_"+code), Data: gin.H{"error_code": "account_team_" + code}})
}
