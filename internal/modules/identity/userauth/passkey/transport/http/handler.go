package passkeyhttp

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
	passkeyapp "github.com/dujiao-next/internal/modules/identity/userauth/passkey/application"
	passkeydomain "github.com/dujiao-next/internal/modules/identity/userauth/passkey/domain"
	userhttp "github.com/dujiao-next/internal/modules/identity/userauth/transport/http"
	userpresenter "github.com/dujiao-next/internal/modules/identity/userauth/transport/presenter"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	cfg      config.PasskeyConfig
	service  *passkeyapp.Service
	recorder userhttp.LoginRecorder
}

func New(cfg config.PasskeyConfig, service *passkeyapp.Service, recorder userhttp.LoginRecorder) *Handler {
	return &Handler{cfg: cfg, service: service, recorder: recorder}
}

func (h *Handler) RegisterLogin(routes gin.IRoutes, beginLimit, finishLimit gin.HandlerFunc) {
	routes.POST("/passkeys/login/options", h.requireSite, beginLimit, h.loginOptions)
	routes.POST("/passkeys/login/verify", h.requireSite, finishLimit, h.loginVerify)
}

func (h *Handler) RegisterAccount(routes gin.IRoutes, mutationLimit gin.HandlerFunc) {
	routes.GET("/me/passkeys", h.requireSite, h.list)
	routes.POST("/me/passkeys/register/options", h.requireSite, mutationLimit, h.registerOptions)
	routes.POST("/me/passkeys/register/verify", h.requireSite, mutationLimit, h.registerVerify)
	routes.PATCH("/me/passkeys/:id", h.requireSite, mutationLimit, h.rename)
	routes.DELETE("/me/passkeys/:id", h.requireSite, mutationLimit, h.delete)
}

func (h *Handler) requireSite(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if !h.cfg.AllowsHost(c.Request.Host) || reseller.RequestResellerID(c.Request.Context()) != 0 || h.service == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	if c.Request.Method != http.MethodGet && c.GetHeader("Origin") != h.cfg.Origin {
		ginutil.RespondError(c, response.CodeForbidden, "error.passkey_invalid", nil)
		c.Abort()
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64*1024)
	c.Next()
}

type verificationRequest struct {
	CeremonyID string          `json:"ceremony_id" binding:"required"`
	Credential json.RawMessage `json:"credential" binding:"required"`
}

type nameRequest struct {
	Name string `json:"name" binding:"required"`
}

func (h *Handler) loginOptions(c *gin.Context) {
	var req struct {
		RememberMe bool `json:"remember_me"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}
	options, err := h.service.BeginLogin(c.Request.Context(), req.RememberMe)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, options)
}

func (h *Handler) loginVerify(c *gin.Context) {
	var req verificationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondError(c, response.CodeUnauthorized, "error.passkey_invalid", nil)
		return
	}
	result, err := h.service.FinishLogin(c.Request.Context(), req.CeremonyID, req.Credential)
	if err != nil {
		h.recordLogin(c, "", 0, constants.LoginLogStatusFailed, constants.LoginLogFailReasonInvalidCredentials)
		ginutil.RespondError(c, response.CodeUnauthorized, "error.passkey_invalid", nil)
		return
	}
	if result.RequiresTOTP {
		h.recordLogin(c, result.User.Email, result.User.ID, constants.LoginLogStatusSuccess, constants.LoginLogPasswordOK2FAPending)
		response.Success(c, gin.H{"requires_totp": true, "challenge_token": result.ChallengeToken, "challenge_expires_at": result.ChallengeExpiresAt})
		return
	}
	h.recordLogin(c, result.User.Email, result.User.ID, constants.LoginLogStatusSuccess, "")
	response.Success(c, gin.H{"requires_totp": false, "user": userpresenter.NewUserAuthBriefResp(result.User), "token": result.Token, "expires_at": result.ExpiresAt})
}

func (h *Handler) list(c *gin.Context) {
	uid, token, ok := getSession(c)
	if !ok {
		return
	}
	items, reauth, err := h.service.List(c.Request.Context(), uid, token)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, gin.H{"items": items, "requires_reauth": reauth})
}

func (h *Handler) registerOptions(c *gin.Context) {
	uid, token, ok := getSession(c)
	if !ok {
		return
	}
	var req nameRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, passkeyapp.ErrInvalidName)
		return
	}
	options, err := h.service.BeginRegistration(c.Request.Context(), uid, token, req.Name)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, options)
}

func (h *Handler) registerVerify(c *gin.Context) {
	uid, token, ok := getSession(c)
	if !ok {
		return
	}
	var req verificationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, passkeyapp.ErrInvalid)
		return
	}
	result, err := h.service.FinishRegistration(c.Request.Context(), uid, token, req.CeremonyID, req.Credential)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, result)
}

func (h *Handler) rename(c *gin.Context) {
	uid, token, ok := getSession(c)
	if !ok {
		return
	}
	var req nameRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, passkeyapp.ErrInvalidName)
		return
	}
	item, err := h.service.Rename(c.Request.Context(), uid, token, c.Param("id"), req.Name)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, gin.H{"item": item})
}

func (h *Handler) delete(c *gin.Context) {
	uid, token, ok := getSession(c)
	if !ok {
		return
	}
	result, err := h.service.Delete(c.Request.Context(), uid, token, c.Param("id"))
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, result)
}

func (h *Handler) recordLogin(c *gin.Context, email string, uid uint, status, reason string) {
	if h.recorder != nil {
		h.recorder.Record(email, uid, status, reason, constants.LoginLogSourcePasskey, c.ClientIP(), c.Request.UserAgent(), c.Writer.Header().Get("X-Request-ID"))
	}
}

func getSession(c *gin.Context) (uint, string, bool) {
	uid, ok := ginutil.GetUserID(c)
	_, token, _ := strings.Cut(c.GetHeader("Authorization"), " ")
	return uid, token, ok
}

func respondError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, passkeyapp.ErrRecentAuth):
		ginutil.RespondError(c, response.CodeForbidden, "error.passkey_recent_auth", nil)
	case errors.Is(err, passkeyapp.ErrInvalidName):
		ginutil.RespondError(c, response.CodeBadRequest, "error.passkey_invalid_name", nil)
	case errors.Is(err, passkeyapp.ErrTooMany):
		ginutil.RespondError(c, response.CodeBadRequest, "error.passkey_limit", nil)
	case errors.Is(err, usercontract.ErrAuthStateChanged):
		ginutil.RespondError(c, response.CodeUnauthorized, "error.passkey_invalid", nil)
	case errors.Is(err, passkeyapp.ErrInvalid), errors.Is(err, passkeydomain.ErrCredentialChanged):
		ginutil.RespondError(c, response.CodeBadRequest, "error.passkey_invalid", nil)
	default:
		ginutil.RespondError(c, response.CodeInternal, "error.passkey_unavailable", nil)
	}
}
