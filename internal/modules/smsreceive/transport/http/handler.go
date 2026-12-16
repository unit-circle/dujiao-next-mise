package smsreceivehttp

import (
	"errors"
	"strconv"

	"github.com/dujiao-next/internal/modules/smsreceive/application"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
)

type Handler struct{ service *application.Service }

func NewHandler(service *application.Service) *Handler {
	if service == nil {
		panic("sms receive: service required")
	}
	return &Handler{service: service}
}

// Groups must already have the application's user/admin authorization and
// mutation rate limits. No unauthenticated redemption or upstream proxy exists.
func (h *Handler) RegisterUser(group *gin.RouterGroup) {
	g := group.Group("/sms-receive")
	g.GET("/services", h.NumberServices)
	g.GET("/catalog", h.NumberCatalog)
	g.GET("/country-rate", h.CountryRate)
	g.GET("/countries", h.NumberCountries)
	g.POST("/quotes", h.QuoteNumber)
	g.POST("/numbers", h.BuyNumber)
	g.GET("/numbers", h.NumberOrders)
	g.GET("/numbers/:id", h.NumberOrder)
	g.POST("/numbers/:id/refresh", h.RefreshNumber)
	g.POST("/numbers/:id/cancel", h.CancelNumber)
	g.POST("/numbers/:id/resend-quote", h.QuoteResend)
	g.POST("/numbers/:id/resend", h.ConfirmResend)
	g.GET("/me", h.Me)
	g.POST("/redeem", h.Redeem)
	g.POST("/leases", h.Start)
	g.GET("/leases/:id", h.Lease)
	g.POST("/leases/:id/refresh", h.Refresh)
	g.POST("/leases/:id/change", h.Change)
	g.POST("/leases/:id/release", h.Release)
}
func (h *Handler) RegisterAdmin(group *gin.RouterGroup) {
	g := group.Group("/sms-receive")
	g.GET("/numbers", h.AdminNumberOrders)
	g.POST("/numbers/:id/check", h.AdminCheckNumber)
	g.GET("/settings", h.Settings)
	g.PUT("/settings", h.UpdateSettings)
	g.POST("/test", h.TestConnection)
	g.GET("/smspool/settings", h.PricingSettings)
	g.PUT("/smspool/settings", h.UpdatePricingSettings)
	g.POST("/smspool/test", h.PricingBalance)
	g.GET("/smspool/prices", h.PreviewNumberPrices)
	g.GET("/cards", h.Cards)
	g.POST("/cards", h.GenerateCards)
	g.POST("/cards/:id/reveal", h.RevealCard)
	g.POST("/cards/:id/void", h.VoidCard)
	g.GET("/leases", h.Leases)
	g.GET("/logs", h.Logs)
}
func (h *Handler) Me(c *gin.Context) {
	id, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	v, e := h.service.Me(id)
	reply(c, v, e)
}
func (h *Handler) Redeem(c *gin.Context) {
	id, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if c.ShouldBindJSON(&in) != nil {
		fail(c, contract.ErrInvalid)
		return
	}
	v, e := h.service.Redeem(c.Request.Context(), id, in.Code)
	reply(c, v, e)
}
func (h *Handler) Start(c *gin.Context) {
	id, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	v, e := h.service.Start(c.Request.Context(), id, c.GetHeader("Idempotency-Key"))
	reply(c, v, e)
}
func (h *Handler) Lease(c *gin.Context) {
	id, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	v, e := h.service.GetLease(id, c.Param("id"))
	reply(c, v, e)
}
func (h *Handler) Refresh(c *gin.Context) {
	id, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	v, e := h.service.Refresh(c.Request.Context(), id, c.Param("id"))
	reply(c, v, e)
}
func (h *Handler) Change(c *gin.Context)  { h.control(c, "change") }
func (h *Handler) Release(c *gin.Context) { h.control(c, "release") }
func (h *Handler) control(c *gin.Context, action string) {
	id, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	v, e := h.service.Control(c.Request.Context(), id, c.Param("id"), action, c.GetHeader("Idempotency-Key"))
	reply(c, v, e)
}
func (h *Handler) Settings(c *gin.Context) { v, e := h.service.Settings(); reply(c, v, e) }
func (h *Handler) UpdateSettings(c *gin.Context) {
	var in contract.SettingsInput
	if c.ShouldBindJSON(&in) != nil {
		fail(c, contract.ErrInvalid)
		return
	}
	v, e := h.service.UpdateSettings(in)
	reply(c, v, e)
}
func (h *Handler) TestConnection(c *gin.Context) {
	v, e := h.service.TestConnection(c.Request.Context())
	reply(c, v, e)
}

func (h *Handler) PricingSettings(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	v, e := h.service.PricingSettings()
	reply(c, v, e)
}
func (h *Handler) UpdatePricingSettings(c *gin.Context) {
	var in contract.PricingSettingsInput
	if c.ShouldBindJSON(&in) != nil {
		fail(c, contract.ErrInvalid)
		return
	}
	v, e := h.service.UpdatePricingSettings(in)
	reply(c, v, e)
}
func (h *Handler) PricingBalance(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	v, e := h.service.PricingBalance(c.Request.Context())
	reply(c, gin.H{"balance_usd": v}, e)
}
func (h *Handler) PreviewNumberPrices(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	v, e := h.service.PreviewNumberPrices(c.Request.Context())
	reply(c, gin.H{"items": v}, e)
}
func (h *Handler) GenerateCards(c *gin.Context) {
	var in contract.GenerateCardsInput
	if c.ShouldBindJSON(&in) != nil {
		fail(c, contract.ErrInvalid)
		return
	}
	v, e := h.service.GenerateCards(in)
	reply(c, gin.H{"cards": v}, e)
}
func filter(c *gin.Context) contract.ListFilter {
	p, _ := strconv.Atoi(c.Query("page"))
	n, _ := strconv.Atoi(c.Query("page_size"))
	u, _ := strconv.ParseUint(c.Query("user_id"), 10, 32)
	if p < 1 {
		p = 1
	}
	if p > 1000000 {
		p = 1000000
	}
	if n < 1 || n > 100 {
		n = 50
	}
	return contract.ListFilter{Page: p, PageSize: n, UserID: uint(u), Status: c.Query("status")}
}
func (h *Handler) Cards(c *gin.Context) {
	f := filter(c)
	v, n, e := h.service.ListCards(f)
	page(c, v, n, f, e)
}
func adminCardRequest(c *gin.Context) (uint, uint, bool) {
	c.Header("Cache-Control", "no-store, private, max-age=0")
	c.Header("Pragma", "no-cache")
	adminID, ok := ginutil.GetAdminID(c)
	if !ok {
		return 0, 0, false
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 || adminID == 0 {
		fail(c, contract.ErrInvalid)
		return 0, 0, false
	}
	return adminID, uint(id), true
}
func (h *Handler) RevealCard(c *gin.Context) {
	adminID, cardID, ok := adminCardRequest(c)
	if !ok {
		return
	}
	code, err := h.service.RevealCard(adminID, cardID)
	reply(c, gin.H{"code": code}, err)
}
func (h *Handler) VoidCard(c *gin.Context) {
	adminID, cardID, ok := adminCardRequest(c)
	if !ok {
		return
	}
	v, err := h.service.VoidCard(adminID, cardID)
	reply(c, v, err)
}
func (h *Handler) Leases(c *gin.Context) {
	f := filter(c)
	v, n, e := h.service.ListLeases(f)
	page(c, v, n, f, e)
}
func (h *Handler) Logs(c *gin.Context) {
	f := filter(c)
	v, n, e := h.service.ListLogs(f)
	page(c, v, n, f, e)
}
func page(c *gin.Context, v any, n int64, f contract.ListFilter, e error) {
	if e != nil {
		fail(c, e)
		return
	}
	response.SuccessWithPage(c, v, response.BuildPagination(f.Page, f.PageSize, n))
}
func reply(c *gin.Context, v any, e error) {
	if e != nil {
		fail(c, e)
		return
	}
	response.Success(c, v)
}
func fail(c *gin.Context, e error) {
	code := response.CodeBadRequest
	key := "sms_receive_invalid"
	switch {
	case errors.Is(e, wallet.ErrInsufficientBalance):
		key = "sms_number_balance"
	case errors.Is(e, contract.ErrQuoteExpired):
		key = "sms_number_quote_expired"
	case errors.Is(e, contract.ErrInvalid):
	case errors.Is(e, contract.ErrDisabled):
		key = "sms_receive_disabled"
	case errors.Is(e, contract.ErrCapacity):
		key = "sms_receive_capacity"
	case errors.Is(e, contract.ErrCapacityUnavailable):
		key = "sms_receive_capacity_unavailable"
	case errors.Is(e, contract.ErrNotFound):
		key = "sms_receive_not_found"
		code = response.CodeNotFound
	case errors.Is(e, contract.ErrNoUses):
		key = "sms_receive_no_uses"
	case errors.Is(e, contract.ErrUsed):
		key = "sms_receive_code_used"
	case errors.Is(e, contract.ErrExpired):
		key = "sms_receive_code_expired"
	case errors.Is(e, contract.ErrBusy):
		key = "sms_receive_busy"
	case errors.Is(e, contract.ErrConflict):
		key = "sms_receive_conflict"
	case errors.Is(e, contract.ErrRefundBlocked):
		key = "sms_receive_refund_blocked"
	case errors.Is(e, contract.ErrCardOrder):
		key = "sms_receive_card_order_aftersales"
	case errors.Is(e, contract.ErrCardFrozen):
		key = "sms_receive_card_frozen"
	case errors.Is(e, contract.ErrCardNoUnused):
		key = "sms_receive_card_no_unused"
	default:
		key = "sms_receive_upstream_error"
		code = response.CodeInternal
	}
	ginutil.RespondError(c, code, "error."+key, nil)
}
