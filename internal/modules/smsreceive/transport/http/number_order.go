package smsreceivehttp

import (
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/gin-gonic/gin"
	"strconv"
)

func (h *Handler) NumberCountries(c *gin.Context) {
	if _, ok := ginutil.GetUserID(c); !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	v, e := h.service.NumberCountries(c.Request.Context())
	reply(c, v, e)
}
func (h *Handler) QuoteNumber(c *gin.Context) {
	user, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	var in struct {
		CountryID int    `json:"country_id"`
		ServiceID *int   `json:"service_id"`
		Mode      string `json:"pricing_mode"`
	}
	if c.ShouldBindJSON(&in) != nil {
		fail(c, contract.ErrInvalid)
		return
	}
	if in.ServiceID != nil {
		v, e := h.service.QuoteService(c.Request.Context(), user, *in.ServiceID, in.Mode, in.CountryID)
		reply(c, v, e)
		return
	}
	if in.Mode != "" {
		fail(c, contract.ErrInvalid)
		return
	}
	v, e := h.service.QuoteNumber(c.Request.Context(), user, in.CountryID)
	reply(c, v, e)
}
func (h *Handler) BuyNumber(c *gin.Context) {
	user, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	var in struct {
		QuoteID       string `json:"quote_id"`
		PaymentMethod string `json:"payment_method"`
	}
	if c.ShouldBindJSON(&in) != nil {
		fail(c, contract.ErrInvalid)
		return
	}
	v, e := h.service.BuyNumberWithMethod(c.Request.Context(), user, in.QuoteID, in.PaymentMethod)
	reply(c, v, e)
}
func (h *Handler) NumberOrder(c *gin.Context) {
	user, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	v, e := h.service.GetNumber(user, c.Param("id"))
	reply(c, v, e)
}
func (h *Handler) NumberOrders(c *gin.Context) {
	user, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	p, n := ginutil.ParsePagination(c)
	v, total, e := h.service.ListNumbers(user, p, n)
	reply(c, gin.H{"items": v, "total": total}, e)
}
func (h *Handler) AdminNumberOrders(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	f := filter(c)
	v, e := h.service.MonitorNumbers(contract.NumberFilter{UserID: f.UserID, Page: f.Page, PageSize: f.PageSize, Status: c.Query("status"), Search: c.Query("search")})
	reply(c, v, e)
}
func (h *Handler) AdminCheckNumber(c *gin.Context) {
	admin, ok := ginutil.GetAdminID(c)
	if !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	v, e := h.service.AdminCheckNumber(c.Request.Context(), admin, c.Param("id"))
	reply(c, v, e)
}
func (h *Handler) RefreshNumber(c *gin.Context) { h.numberControl(c, false) }
func (h *Handler) CancelNumber(c *gin.Context)  { h.numberControl(c, true) }
func (h *Handler) numberControl(c *gin.Context, cancel bool) {
	user, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	v, e := h.service.RefreshNumber(c.Request.Context(), user, c.Param("id"), cancel)
	reply(c, v, e)
}

func (h *Handler) NumberServices(c *gin.Context) {
	if _, ok := ginutil.GetUserID(c); !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	v, e := h.service.NumberServices(c.Request.Context())
	reply(c, v, e)
}
func (h *Handler) NumberCatalog(c *gin.Context) {
	if _, ok := ginutil.GetUserID(c); !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	id, e := strconv.Atoi(c.Query("service_id"))
	if e != nil {
		fail(c, contract.ErrInvalid)
		return
	}
	v, e := h.service.NumberCatalog(c.Request.Context(), id, c.Query("pricing_mode"))
	reply(c, v, e)
}

func (h *Handler) CountryRate(c *gin.Context) {
	if _, ok := ginutil.GetUserID(c); !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	id, e := strconv.Atoi(c.Query("service_id"))
	country, ce := strconv.Atoi(c.Query("country_id"))
	if e != nil || ce != nil {
		fail(c, contract.ErrInvalid)
		return
	}
	rate, e := h.service.CountryRate(c.Request.Context(), id, country)
	reply(c, gin.H{"success_rate": rate}, e)
}

func (h *Handler) QuoteResend(c *gin.Context) {
	user, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	v, e := h.service.QuoteResend(c.Request.Context(), user, c.Param("id"))
	if e == contract.ErrConflict {
		reply(c, gin.H{"available": false}, nil)
		return
	}
	reply(c, v, e)
}
func (h *Handler) ConfirmResend(c *gin.Context) {
	user, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	var in struct {
		QuoteID string `json:"quote_id"`
	}
	if c.ShouldBindJSON(&in) != nil || in.QuoteID == "" {
		fail(c, contract.ErrInvalid)
		return
	}
	v, e := h.service.ConfirmResend(c.Request.Context(), user, c.Param("id"), in.QuoteID)
	reply(c, v, e)
}
