package upstreamfunding

import (
	"context"
	"errors"
	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/i18n"
	fundingapp "github.com/dujiao-next/internal/modules/upstreamfunding/application"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	gw "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gateway"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"strconv"
	"strings"
	"time"
)

func Register(admin gin.IRoutes, c *container.Container) {
	s := New(c)
	admin.GET("/upstream-funding/:id", s.handle("view"))
	admin.PUT("/upstream-funding/:id", s.handle("save"))
	admin.GET("/upstream-funding/:id/orders/:order/withdrawal", s.handle("receipt"))
	admin.GET("/upstream-funding/:id/balances", s.handle("balances"))
	admin.GET("/upstream-funding/:id/terms", s.handle("terms"))
	admin.POST("/upstream-funding/:id/preview", s.handle("preview"))
	admin.POST("/upstream-funding/:id/confirm", s.handle("confirm"))
	admin.POST("/upstream-funding/:id/finish-review", s.handle("finish-review"))
	admin.POST("/upstream-funding/:id/cancel", s.handle("cancel"))
	admin.GET("/upstream-funding/:id/bitget", s.handle("bitget-view"))
	admin.PUT("/upstream-funding/:id/bitget/credentials", s.handle("bitget-credentials"))
	admin.POST("/upstream-funding/:id/bitget/preview", s.handle("bitget-preview"))
	admin.POST("/upstream-funding/:id/bitget/confirm", s.handle("bitget-confirm"))
	admin.POST("/upstream-funding/:id/bitget/cancel", s.handle("bitget-cancel"))
	admin.POST("/upstream-funding/:id/bitget/lookup", s.handle("bitget-lookup"))
}

func balanceMessage(locale string, err error) string {
	var diag *gw.BalanceError
	if !errors.As(err, &diag) {
		return ""
	}
	msg := i18n.T(locale, "funding.okx."+diag.Kind)
	if diag.IP != "" {
		msg += " (IP: " + diag.IP + ")"
	}
	if diag.Code != "" {
		msg += " [OKX " + diag.Code + "]"
	}
	if diag.Status != 0 {
		msg += " [HTTP " + strconv.Itoa(diag.Status) + "]"
	}
	return msg
}

type reading struct {
	err     error
	Message string     `json:"message,omitempty"`
	Value   string     `json:"value"`
	At      *time.Time `json:"at"`
}

func readAmount(read func() (string, error)) reading {
	v, e := read()
	if e != nil {
		return reading{err: e}
	}
	t := time.Now().UTC()
	return reading{Value: v, At: &t}
}
func (s *Service) balances(ctx context.Context, g gw.Client) map[string]reading {
	ch := make(chan reading, 1)
	go func() {
		ch <- readAmount(func() (string, error) { n, e := g.SupplierBalance(ctx); return n.StringFixed(2), e })
	}()
	var okx reading
	if g.Keys.Key != "" {
		okx = readAmount(func() (string, error) { return g.AvailableUSDT(ctx) })
	}
	return map[string]reading{"supplier": <-ch, "okx": okx}
}
func (s *Service) handle(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, e := ginutil.ParseParamUint(c, "id")
		if e != nil {
			ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
			return
		}
		p, e := s.db.FundingPolicy(id)
		var g gw.Client
		if e == nil {
			g, e = s.gateway(id, p)
		}
		if e != nil {
			ginutil.RespondError(c, response.CodeBadRequest, "error.connection_fetch_failed", nil)
			return
		}
		c.Header("Cache-Control", "no-store")
		ctx := c.Request.Context()
		var result any
		switch action {
		case "bitget-view":
			result, e = fundingapp.NewBitgetService(s.db).View(id)
		case "bitget-credentials":
			var in struct {
				gw.BitgetCredentials
				Revision uint
			}
			if e = c.ShouldBindJSON(&in); e == nil {
				e = s.configureWalletReader(ctx, p, g, in.BitgetCredentials, in.Revision)
			}
		case "bitget-preview", "bitget-confirm", "bitget-cancel", "bitget-lookup":
			result, e = s.bitgetCommand(c, action, p, g)
		case "view":
			var orders []d.FundingOrder
			orders, e = s.db.FundingHistory(id)
			result = gin.H{"settings": p, "configured": p.Secrets != "", "bitget_configured": p.BitgetSecrets != "", "orders": orders}
		case "save":
			var in settings
			if e = c.ShouldBindJSON(&in); e == nil {
				e = s.configure(ctx, id, in)
			}
		case "receipt":
			order, err := s.db.OrderForConnection(id, c.Param("order"))
			if err != nil {
				e = err
				break
			}
			receipt, err := g.WithdrawalReceipt(ctx, order.ID)
			if err != nil {
				message := i18n.T(i18n.ResolveLocale(c), "funding.lookup_failed") + " (" + strings.TrimPrefix(gw.WithdrawalIssue(err), "wd:") + ")"
				response.Error(c, response.CodeBadRequest, message)
				return
			}
			result = gin.H{"receipt": receipt}
		case "terms":
			if g.Keys.Key == "" {
				e = errors.New("keys")
				break
			}
			if amount := strings.TrimSpace(c.Query("amount")); amount != "" {
				net, err := number(amount, 6)
				if err != nil {
					result = gw.TermsReport{Issue: "terms:invalid_amount"}
					break
				}
				result = g.CheckWithdrawalTerms(ctx, &net)
			} else {
				result = g.CheckWithdrawalTerms(ctx, nil)
			}
		case "balances":
			readings := s.balances(ctx, g)
			okx := readings["okx"]
			okx.Message = balanceMessage(i18n.ResolveLocale(c), okx.err)
			readings["okx"] = okx
			result = readings
		default:
			var in struct{ ID, USD string }
			if e = c.ShouldBindJSON(&in); e != nil {
				break
			}
			parsed, err := uuid.Parse(in.ID)
			if err != nil || parsed == uuid.Nil {
				e = errors.New("id")
				break
			}
			key := strings.ReplaceAll(parsed.String(), "-", "")
			var row d.FundingOrder
			row, e = s.db.ActiveFunding(id)
			if e != nil {
				break
			}
			if action == "preview" {
				n, err := number(in.USD, 2)
				if err != nil {
					e = err
					break
				}
				if row.ID != "" {
					if row.ID != key {
						e = errors.New("active")
					}
					break
				}
				_, e = s.start(ctx, p, g, n, false, key)
				break
			}
			if row.ID != key {
				e = errors.New("state")
				break
			}
			if action == "confirm" && !row.Automatic {
				e = s.pay(ctx, p, g, row)
				break
			}
			if action == "finish-review" {
				review := fundingapp.ManualReview{Store: s.db, Gateway: g}
				result, e = review.Finish(ctx, p, row)
				break
			}
			if action == "cancel" && (row.State == "preparing" || row.State == "ready" || row.State == "blocked") {
				prev := row.State
				row.State = "cancelled"
				row.Slot = nil
				e = s.db.MoveFunding(row, prev)
				break
			}
			e = errors.New("state")
		}
		if e != nil {
			var readErr *gw.BitgetReadError
			if errors.As(e, &readErr) {
				key := "error.bitget_read"
				if readErr.Service == "polygon" {
					key = "error.polygon_read"
				}
				message := i18n.T(i18n.ResolveLocale(c), key)
				if readErr.Code != "" {
					message += " [" + readErr.Code + "]"
				}
				if readErr.Status != 0 {
					message += " [HTTP " + strconv.Itoa(readErr.Status) + "]"
				}
				response.Error(c, response.CodeBadRequest, message)
				return
			}
			if msg := balanceMessage(i18n.ResolveLocale(c), e); msg != "" {
				response.Error(c, response.CodeBadRequest, msg)
				return
			}
			key := "error.funding_request"
			if strings.HasPrefix(action, "bitget-") {
				key = "error.bitget_request"
			}
			switch e.Error() {
			case "bitget_credentials":
				key = "error.bitget_credentials"
			case "withdrawal in flight":
				key = "error.funding_rotation"
			case "wallet_address":
				key = "error.bitget_address"
			case "bitget_insufficient":
				key = "error.bitget_balance"
			case "network_limits":
				key = "error.funding_network"
			case "amount":
				key = "error.funding_amount"
			case "withdrawal_pending":
				key = "funding.submit_pending"
			case "active":
				if strings.HasPrefix(action, "bitget-") {
					key = "error.bitget_active"
				} else {
					key = "error.funding_active"
				}
			case "keys":
				key = "error.funding_keys"
			case "settings", "address", "setup":
				key = "error.funding_settings"
			}
			ginutil.RespondError(c, response.CodeBadRequest, key, nil)
			return
		}
		response.Success(c, result)
	}
}

func (s *Service) bitgetCommand(c *gin.Context, action string, p d.FundingPolicy, g gw.Client) (any, error) {
	// All money and recipient details on confirmation come from the saved preview.
	var in struct{ ID, Amount string }
	if err := c.ShouldBindJSON(&in); err != nil {
		return nil, err
	}
	id, err := uuid.Parse(in.ID)
	if err != nil || id == uuid.Nil {
		return nil, errors.New("id")
	}
	key := strings.ReplaceAll(id.String(), "-", "")
	ctx := c.Request.Context()
	wallet := fundingapp.NewBitgetService(s.db)
	switch action {
	case "bitget-preview":
		return wallet.Preview(ctx, p, g, key, in.Amount)
	case "bitget-confirm":
		return wallet.Confirm(ctx, p, g, key)
	case "bitget-cancel":
		return wallet.Cancel(p.ConnectionID, key)
	case "bitget-lookup":
		reader, err := s.bitgetReader(p)
		if err != nil {
			return nil, err
		}
		return wallet.CheckReceipt(ctx, p.ConnectionID, g, reader, key)
	}
	return nil, errors.New("state")
}
