package aftersaleshttp

import (
	"errors"
	"github.com/dujiao-next/internal/modules/aftersales/application"
	"github.com/dujiao-next/internal/modules/aftersales/contract"
	"github.com/dujiao-next/internal/modules/aftersales/domain"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
	"strconv"
)

type Handler struct{ s *application.Service }

func New(s *application.Service) *Handler { return &Handler{s: s} }
func noStore(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Next()
}
func (h *Handler) RegisterUser(g *gin.RouterGroup) {
	g = g.Group("/aftersales", noStore)
	g.GET("/orders/:order_no", h.Options)
	g.POST("/orders/:order_no/requests", h.Create)
}
func (h *Handler) RegisterAdmin(g *gin.RouterGroup) {
	g = g.Group("/aftersales", noStore)
	g.GET("/requests", h.List)
	g.GET("/requests/:id", h.Get)
	g.POST("/requests/:id/review", h.Review)
	g.POST("/requests/:id/cash-refund", h.Cash)
}
func (h *Handler) Options(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	v, e := h.s.Options(c.Request.Context(), c.Param("order_no"), uid)
	reply(c, customerOptions(v), e)
}
func (h *Handler) Create(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	var in contract.CreateInput
	if c.ShouldBindJSON(&in) != nil {
		reply(c, nil, contract.ErrInvalid)
		return
	}
	v, e := h.s.Create(c.Request.Context(), c.Param("order_no"), uid, in)
	reply(c, customerRequest(v), e)
}
func id(c *gin.Context) uint {
	n, e := strconv.ParseUint(c.Param("id"), 10, 32)
	if e != nil {
		return 0
	}
	return uint(n)
}

type adminView struct {
	*domain.Request
	UserID          uint   `json:"user_id"`
	WalletUserID    uint   `json:"wallet_user_id"`
	ParentOrderNo   string `json:"parent_order_no"`
	CashRecipient   string `json:"cash_recipient"`
	PayoutReference string `json:"payout_reference"`
	ProcurementID   uint   `json:"procurement_id"`
	ProviderOrderID string `json:"provider_order_id"`
}

func view(r *domain.Request) *adminView {
	if r == nil {
		return nil
	}
	return &adminView{Request: r, UserID: r.UserID, WalletUserID: r.WalletUserID, ParentOrderNo: r.ParentOrderNo, CashRecipient: r.CashRecipient, PayoutReference: r.PayoutReference, ProcurementID: r.ProcurementID, ProviderOrderID: r.ProviderOrderID}
}
func (h *Handler) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	rows, total, e := h.s.List(contract.Filter{Page: page, PageSize: size, OrderNo: c.Query("order_no"), Status: c.Query("status")})
	if e != nil {
		reply(c, nil, e)
		return
	}
	result := make([]*adminView, 0, len(rows))
	for i := range rows {
		result = append(result, view(&rows[i]))
	}
	response.SuccessWithPage(c, result, response.BuildPagination(page, size, total))
}
func (h *Handler) Get(c *gin.Context) {
	v, e := h.s.AdminDetail(c.Request.Context(), id(c))
	reply(c, view(v), e)
}
func (h *Handler) Review(c *gin.Context) {
	admin, ok := ginutil.GetAdminID(c)
	if !ok {
		return
	}
	var in contract.ReviewInput
	if c.ShouldBindJSON(&in) != nil {
		reply(c, nil, contract.ErrInvalid)
		return
	}
	v, e := h.s.Review(c.Request.Context(), admin, id(c), in)
	reply(c, view(v), e)
}
func (h *Handler) Cash(c *gin.Context) {
	admin, ok := ginutil.GetAdminID(c)
	if !ok {
		return
	}
	var in contract.CashInput
	if c.ShouldBindJSON(&in) != nil {
		reply(c, nil, contract.ErrInvalid)
		return
	}
	v, e := h.s.Cash(admin, id(c), in)
	reply(c, view(v), e)
}
func reply(c *gin.Context, v any, e error) {
	if e == nil {
		response.Success(c, v)
		return
	}
	key := "error.aftersales_failed"
	code := response.CodeBadRequest
	switch {
	case errors.Is(e, contract.ErrNotFound):
		key = "error.aftersales_not_found"
		code = response.CodeNotFound
	case errors.Is(e, contract.ErrInvalid):
		key = "error.aftersales_invalid"
	case errors.Is(e, contract.ErrConflict):
		key = "error.aftersales_conflict"
	case errors.Is(e, contract.ErrIneligible):
		key = "error.aftersales_ineligible"
	case errors.Is(e, contract.ErrFunds):
		key = "error.aftersales_funds"
	}
	ginutil.RespondError(c, code, key, nil)
}
