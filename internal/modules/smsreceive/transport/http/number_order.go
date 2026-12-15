package smsreceivehttp

import (
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/gin-gonic/gin"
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
		CountryID int `json:"country_id"`
	}
	if c.ShouldBindJSON(&in) != nil {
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
