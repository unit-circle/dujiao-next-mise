package withdrawalhttp

import (
	"context"
	"errors"
	"fmt"
	contract "github.com/dujiao-next/internal/modules/wallet/withdrawal/contract"
	domain "github.com/dujiao-next/internal/modules/wallet/withdrawal/domain"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"strconv"
)

type Service interface {
	UserList(context.Context, uint, int, int) (*contract.ListResult, error)
	AdminList(context.Context, uint, int, int) (*contract.ListResult, error)
	Apply(context.Context, uint, contract.ApplyInput) (*domain.Withdrawal, error)
	SendCode(context.Context, uint, uint) error
	Confirm(context.Context, uint, uint, string) (*domain.Withdrawal, error)
	Cancel(context.Context, uint, uint) (*domain.Withdrawal, error)
	Review(context.Context, uint, uint, contract.ReviewInput) (*domain.Withdrawal, error)
	UploadReceipt(context.Context, uint, []byte) (*domain.Receipt, error)
	UserReceipt(context.Context, uint, uint) (*domain.Receipt, error)
	AdminReceipt(context.Context, uint, uint) (*domain.Receipt, error)
	AlertPreference(context.Context, uint) (*domain.UserState, error)
	SetAlertPreference(context.Context, uint, bool, string) (*domain.UserState, error)
}
type Handler struct{ service Service }

func New(service Service) *Handler {
	if service == nil {
		panic("wallet withdrawal service is nil")
	}
	return &Handler{service: service}
}
func routeID(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		respond(c, contract.ErrInvalid)
		return 0, false
	}
	return uint(id), true
}
func page(c *gin.Context) (int, int) {
	p, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if p < 1 || p > 100000 {
		p = 1
	}
	return p, 20
}
func respond(c *gin.Context, err error) {
	code, key := response.CodeInternal, "error.wallet_withdraw_failed"
	switch {
	case errors.Is(err, contract.ErrDisabled):
		code, key = response.CodeBadRequest, "error.wallet_withdraw_disabled"
	case errors.Is(err, contract.ErrInvalid):
		code, key = response.CodeBadRequest, "error.wallet_withdraw_invalid"
	case errors.Is(err, contract.ErrNotFound):
		code, key = response.CodeNotFound, "error.wallet_withdraw_not_found"
	case errors.Is(err, contract.ErrConflict):
		code, key = response.CodeBadRequest, "error.wallet_withdraw_conflict"
	case errors.Is(err, contract.ErrFunds):
		code, key = response.CodeBadRequest, "error.wallet_withdraw_funds"
	case errors.Is(err, contract.ErrCode):
		code, key = response.CodeBadRequest, "error.wallet_withdraw_code"
	case errors.Is(err, contract.ErrEmail):
		code, key = response.CodeBadRequest, "error.wallet_withdraw_email"
	case errors.Is(err, contract.ErrRate):
		code, key = 429, "error.wallet_withdraw_rate"
	case errors.Is(err, contract.ErrMail):
		code, key = response.CodeBadRequest, "error.wallet_withdraw_mail"
	}
	// Do not log request bodies, email codes, account details, or image content.
	ginutil.RespondError(c, code, key, nil)
}
func (h *Handler) UserList(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	p, n := page(c)
	r, err := h.service.UserList(c.Request.Context(), uid, p, n)
	if err != nil {
		respond(c, err)
		return
	}
	response.Success(c, r)
}
func (h *Handler) AdminList(c *gin.Context) {
	uid, ok := ginutil.GetAdminID(c)
	if !ok {
		return
	}
	p, n := page(c)
	r, err := h.service.AdminList(c.Request.Context(), uid, p, n)
	if err != nil {
		respond(c, err)
		return
	}
	response.Success(c, r)
}
func (h *Handler) Apply(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	var input contract.ApplyInput
	if c.ShouldBindJSON(&input) != nil {
		respond(c, contract.ErrInvalid)
		return
	}
	r, err := h.service.Apply(c.Request.Context(), uid, input)
	if err != nil {
		respond(c, err)
		return
	}
	response.Success(c, r)
}
func (h *Handler) SendCode(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	id, ok := routeID(c)
	if !ok {
		return
	}
	if err := h.service.SendCode(c.Request.Context(), uid, id); err != nil {
		respond(c, err)
		return
	}
	response.Success(c, gin.H{"sent": true, "retry_after": 60})
}
func (h *Handler) Confirm(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	id, ok := routeID(c)
	if !ok {
		return
	}
	var input struct {
		Code string `json:"code"`
	}
	if c.ShouldBindJSON(&input) != nil {
		respond(c, contract.ErrInvalid)
		return
	}
	r, err := h.service.Confirm(c.Request.Context(), uid, id, input.Code)
	if err != nil {
		respond(c, err)
		return
	}
	response.Success(c, r)
}
func (h *Handler) Cancel(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	id, ok := routeID(c)
	if !ok {
		return
	}
	r, err := h.service.Cancel(c.Request.Context(), uid, id)
	if err != nil {
		respond(c, err)
		return
	}
	response.Success(c, r)
}
func (h *Handler) Review(c *gin.Context) {
	uid, ok := ginutil.GetAdminID(c)
	if !ok {
		return
	}
	id, ok := routeID(c)
	if !ok {
		return
	}
	var input contract.ReviewInput
	if c.ShouldBindJSON(&input) != nil {
		respond(c, contract.ErrInvalid)
		return
	}
	r, err := h.service.Review(c.Request.Context(), uid, id, input)
	if err != nil {
		respond(c, err)
		return
	}
	response.Success(c, r)
}
func (h *Handler) UploadReceipt(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, contract.MaxReceiptBytes+65536)
	file, err := c.FormFile("file")
	if err != nil || file.Size > contract.MaxReceiptBytes {
		respond(c, contract.ErrInvalid)
		return
	}
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	stream, err := file.Open()
	if err != nil {
		respond(c, contract.ErrInvalid)
		return
	}
	defer stream.Close()
	raw, err := io.ReadAll(io.LimitReader(stream, contract.MaxReceiptBytes+1))
	if err != nil {
		respond(c, contract.ErrInvalid)
		return
	}
	r, err := h.service.UploadReceipt(c.Request.Context(), uid, raw)
	if err != nil {
		respond(c, err)
		return
	}
	response.Success(c, r)
}
func privateImage(c *gin.Context, r *domain.Receipt) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("Pragma", "no-cache")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"withdrawal-receipt-%d.png\"", r.ID))
	c.Data(http.StatusOK, r.MIME, r.Content)
}
func (h *Handler) UserReceipt(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	id, ok := routeID(c)
	if !ok {
		return
	}
	r, err := h.service.UserReceipt(c.Request.Context(), uid, id)
	if err != nil {
		respond(c, err)
		return
	}
	privateImage(c, r)
}
func (h *Handler) AdminReceipt(c *gin.Context) {
	uid, ok := ginutil.GetAdminID(c)
	if !ok {
		return
	}
	id, ok := routeID(c)
	if !ok {
		return
	}
	r, err := h.service.AdminReceipt(c.Request.Context(), uid, id)
	if err != nil {
		respond(c, err)
		return
	}
	privateImage(c, r)
}
func (h *Handler) GetAlert(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	r, err := h.service.AlertPreference(c.Request.Context(), uid)
	if err != nil {
		respond(c, err)
		return
	}
	response.Success(c, r)
}
func (h *Handler) SetAlert(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	var input struct {
		Enabled   bool   `json:"enabled"`
		Threshold string `json:"threshold"`
	}
	if c.ShouldBindJSON(&input) != nil {
		respond(c, contract.ErrInvalid)
		return
	}
	r, err := h.service.SetAlertPreference(c.Request.Context(), uid, input.Enabled, input.Threshold)
	if err != nil {
		respond(c, err)
		return
	}
	response.Success(c, r)
}

// Call only under authenticated groups; admin additionally requires finance RBAC.
func RegisterUserRoutes(user gin.IRoutes, h *Handler, writeMiddleware ...gin.HandlerFunc) {
	write := func(handler gin.HandlerFunc) []gin.HandlerFunc {
		return append(append([]gin.HandlerFunc{}, writeMiddleware...), handler)
	}
	user.GET("/wallet/withdrawals", h.UserList)
	user.POST("/wallet/withdrawals", write(h.Apply)...)
	user.POST("/wallet/withdrawals/:id/send-code", write(h.SendCode)...)
	user.POST("/wallet/withdrawals/:id/confirm", write(h.Confirm)...)
	user.POST("/wallet/withdrawals/:id/cancel", write(h.Cancel)...)
	user.POST("/wallet/withdrawal-receipts", write(h.UploadReceipt)...)
	user.GET("/wallet/withdrawal-receipts/:id", h.UserReceipt)
	user.GET("/wallet/balance-alert", h.GetAlert)
	user.PUT("/wallet/balance-alert", write(h.SetAlert)...)
}
func RegisterAdminRoutes(admin gin.IRoutes, h *Handler) {
	admin.GET("/wallet/withdrawals", h.AdminList)
	admin.POST("/wallet/withdrawals/:id/review", h.Review)
	admin.GET("/wallet/withdrawal-receipts/:id", h.AdminReceipt)
}
