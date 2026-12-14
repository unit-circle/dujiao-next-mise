package directquotehttp

import (
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
	"net/http"
)

type DirectQuoteHandler struct{ quotes ordercontract.DirectQuotes }

func NewDirectQuoteHandler(q ordercontract.DirectQuotes) *DirectQuoteHandler {
	return &DirectQuoteHandler{quotes: q}
}

func (h *DirectQuoteHandler) Describe(c *gin.Context) {
	if !reseller.TenantOrMain(c.Request.Context()).IsMain {
		response.Success(c, gin.H{"available": false})
		return
	}
	t, err := h.quotes.Describe(c.Request.Context(), c.Query("sku_code"), c.Query("upgrade_tier"))
	if err != nil {
		response.Success(c, gin.H{"available": false})
		return
	}
	fields, ok := publicFields(t.Fields)
	if !ok {
		response.Success(c, gin.H{"available": false})
		return
	}
	response.Success(c, gin.H{"available": true, "fields": fields})
}
func (h *DirectQuoteHandler) Create(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	if !reseller.TenantOrMain(c.Request.Context()).IsMain {
		ginutil.RespondError(c, 403, "error.mise_quote", nil)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256*1024)
	var input ordercontract.DirectQuoteInput
	// Never log bind errors or request bodies containing customer credentials.
	if c.ShouldBindJSON(&input) != nil {
		ginutil.RespondError(c, 400, "error.mise_quote", nil)
		return
	}
	r, err := h.quotes.Create(c.Request.Context(), uid, input)
	if err != nil {
		ginutil.RespondError(c, 400, "error.mise_quote", nil)
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, publicQuote(r))
}
func (h *DirectQuoteHandler) Status(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	if !reseller.TenantOrMain(c.Request.Context()).IsMain {
		ginutil.RespondError(c, 403, "error.mise_quote", nil)
		return
	}
	r, err := h.quotes.Status(c.Request.Context(), uid, c.Param("ticket"))
	if err != nil {
		ginutil.RespondError(c, 400, "error.mise_quote", nil)
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, publicQuote(r))
}
func (h *DirectQuoteHandler) Order(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	if !reseller.TenantOrMain(c.Request.Context()).IsMain {
		ginutil.RespondError(c, 403, "error.mise_quote", nil)
		return
	}
	o, err := h.quotes.Order(c.Request.Context(), uid, c.Param("ticket"), c.ClientIP())
	if err != nil {
		ginutil.RespondError(c, 400, "error.mise_quote", nil)
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, gin.H{"id": o.ID, "order_no": o.OrderNo, "total_amount": o.TotalAmount, "currency": o.Currency, "expires_at": o.ExpiresAt})
}

func (h *DirectQuoteHandler) Delivery(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	if !reseller.TenantOrMain(c.Request.Context()).IsMain {
		ginutil.RespondError(c, 403, "error.mise_quote", nil)
		return
	}
	result, err := h.quotes.Delivery(c.Request.Context(), uid, c.Param("order_no"))
	if err != nil {
		ginutil.RespondError(c, 400, "error.mise_quote", nil)
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, publicDelivery(result))
}
func (h *DirectQuoteHandler) UpdateInput(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	if !reseller.TenantOrMain(c.Request.Context()).IsMain {
		ginutil.RespondError(c, 403, "error.mise_quote", nil)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256*1024)
	var input struct {
		FieldKey string `json:"fieldKey"`
		Value    string `json:"value"`
		Consent  bool   `json:"consent"`
	}
	if c.ShouldBindJSON(&input) != nil {
		ginutil.RespondError(c, 400, "error.mise_quote", nil)
		return
	}
	result, err := h.quotes.UpdateInput(c.Request.Context(), uid, c.Param("order_no"), input.FieldKey, input.Value, input.Consent)
	if err != nil {
		ginutil.RespondError(c, 400, "error.mise_quote", nil)
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, publicDelivery(result))
}
