package guestclaimhttp

import (
	"errors"
	"github.com/dujiao-next/internal/i18n"
	guestclaimapp "github.com/dujiao-next/internal/modules/order/guestclaim/application"
	resellercontract "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
)

type Handler struct{ service *guestclaimapp.Service }

func New(service *guestclaimapp.Service) *Handler { return &Handler{service: service} }
func scope(c *gin.Context) (guestclaimapp.Scope, bool) {
	id, ok := ginutil.GetUserID(c)
	if !ok {
		return guestclaimapp.Scope{}, false
	}
	value := guestclaimapp.Scope{UserID: id}
	if tenant, exists := resellercontract.TenantFromContext(c.Request.Context()); exists && tenant.IsReseller() && tenant.ResellerID != nil {
		value.TenantID = *tenant.ResellerID
	}
	return value, true
}
func (h *Handler) Register(user gin.IRoutes, limit gin.HandlerFunc) {
	user.GET("/me/guest-orders", h.Summary)
	user.POST("/me/guest-orders/send-code", limit, h.Send)
	user.POST("/me/guest-orders/claim", limit, h.Claim)
}
func (h *Handler) Summary(c *gin.Context) {
	value, ok := scope(c)
	if !ok {
		return
	}
	result, err := h.service.Summary(c.Request.Context(), value)
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.account_operation_failed", nil)
		return
	}
	response.Success(c, result)
}

type request struct {
	Email string `json:"email" binding:"required,max=254"`
	Code  string `json:"code"`
}

func (h *Handler) Send(c *gin.Context) {
	value, ok := scope(c)
	if !ok {
		return
	}
	var input request
	if c.ShouldBindJSON(&input) != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}
	if err := h.service.Send(c.Request.Context(), value, input.Email, i18n.ResolveLocale(c)); err != nil {
		h.failure(c, err)
		return
	}
	response.Success(c, gin.H{"sent": true, "retry_after": 60})
}
func (h *Handler) Claim(c *gin.Context) {
	value, ok := scope(c)
	if !ok {
		return
	}
	var input request
	if c.ShouldBindJSON(&input) != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}
	result, err := h.service.Claim(c.Request.Context(), value, input.Email, input.Code)
	if err != nil {
		h.failure(c, err)
		return
	}
	response.Success(c, result)
}
func (h *Handler) failure(c *gin.Context, err error) {
	switch {
	case errors.Is(err, guestclaimapp.ErrFrequent):
		ginutil.RespondError(c, response.CodeBadRequest, "error.rate_limited", nil)
	case errors.Is(err, guestclaimapp.ErrInvalid):
		ginutil.RespondError(c, response.CodeBadRequest, "error.guest_claim_invalid", nil)
	default:
		ginutil.RespondError(c, response.CodeInternal, "error.account_operation_failed", nil)
	}
}
