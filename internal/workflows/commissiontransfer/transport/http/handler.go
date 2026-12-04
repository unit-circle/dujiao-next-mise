package commissionhttp

import (
	"context"
	"encoding/json"
	"errors"
	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
	sessioncontract "github.com/dujiao-next/internal/modules/identity/userauth/session/contract"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/contract"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/domain"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"strings"
)

type Service interface {
	Summary(context.Context, contract.Actor) (*contract.Summary, error)
	Transfer(context.Context, contract.Actor, contract.Input) (*domain.Receipt, error)
}
type Handler struct{ service Service }

func New(service Service) *Handler { return &Handler{service: service} }
func (h *Handler) Register(user gin.IRoutes, limit gin.HandlerFunc) {
	user.GET("/me/wallet/commission-transfer", h.summary)
	user.POST("/me/wallet/commission-transfer", limit, h.transfer)
}
func actor(c *gin.Context) (contract.Actor, bool) {
	c.Header("Cache-Control", "no-store")
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return contract.Actor{}, false
	}
	return contract.Actor{UserID: uid, ResellerID: reseller.RequestResellerID(c.Request.Context()), Token: strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")}, true
}
func (h *Handler) summary(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	result, err := h.service.Summary(c.Request.Context(), a)
	if err != nil {
		respond(c, err)
		return
	}
	response.Success(c, result)
}
func (h *Handler) transfer(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var input contract.Input
	if err := decoder.Decode(&input); err != nil {
		respond(c, contract.ErrInvalid)
		return
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		respond(c, contract.ErrInvalid)
		return
	}
	result, err := h.service.Transfer(c.Request.Context(), a, input)
	if err != nil {
		respond(c, err)
		return
	}
	response.Success(c, result)
}
func respond(c *gin.Context, err error) {
	code, key := response.CodeInternal, "error.account_operation_failed"
	switch {
	case errors.Is(err, sessioncontract.ErrRecentAuthentication):
		code, key = response.CodeForbidden, "error.account_recent_auth"
	case errors.Is(err, usercontract.ErrAuthStateChanged):
		code, key = response.CodeUnauthorized, "error.token_revoked"
	case errors.Is(err, contract.ErrForbidden):
		code, key = response.CodeForbidden, "error.token_invalid"
	case errors.Is(err, contract.ErrInvalid):
		code, key = response.CodeBadRequest, "error.bad_request"
	case errors.Is(err, contract.ErrFunds):
		code, key = response.CodeBadRequest, "error.commission_transfer_funds"
	case errors.Is(err, contract.ErrConflict):
		code, key = response.CodeBadRequest, "error.commission_transfer_conflict"
	}
	ginutil.RespondError(c, code, key, nil)
}
