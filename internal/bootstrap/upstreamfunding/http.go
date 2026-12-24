package upstreamfunding

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/crypto"
	"github.com/dujiao-next/internal/i18n"
	fundingapp "github.com/dujiao-next/internal/modules/upstreamfunding/application"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/anysh"
	gw "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gateway"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"strconv"
	"strings"
	"time"
)

func Register(admin gin.IRoutes, c *container.Container) {
	s := New(c)
	admin.GET("/upstream-funding/:id/binance/anysh", s.handle("anysh-topup-list"))
	admin.GET("/upstream-funding/:id/binance/anysh/config", s.handle("anysh-topup-config"))
	for _, action := range []string{"create", "preview", "confirm", "check", "cancel"} {
		admin.POST("/upstream-funding/:id/binance/anysh/"+action, s.handle("anysh-topup-"+action))
	}
	admin.GET("/upstream-funding/:id", s.handle("view"))
	admin.PUT("/upstream-funding/:id", s.handle("save"))
	admin.GET("/upstream-funding/:id/orders/:order/withdrawal", s.handle("receipt"))
	admin.GET("/upstream-funding/:id/balances", s.handle("balances"))
	admin.GET("/upstream-funding/:id/terms", s.handle("terms"))
	admin.POST("/upstream-funding/:id/preview", s.handle("preview"))
	admin.POST("/upstream-funding/:id/recheck-recipient", s.handle("recheck-recipient"))
	admin.POST("/upstream-funding/:id/confirm", s.handle("confirm"))
	admin.POST("/upstream-funding/:id/finish-review", s.handle("finish-review"))
	admin.POST("/upstream-funding/:id/cancel", s.handle("cancel"))
	admin.GET("/upstream-funding/:id/supplier-networks", s.handle("supplier-networks"))
	admin.GET("/upstream-funding/:id/anysh/deposits", s.handle("anysh-list"))
	admin.POST("/upstream-funding/:id/anysh/deposits/:deposit/check", s.handle("anysh-check"))
	admin.GET("/upstream-funding/:id/anysh/wallet", s.handle("anysh-wallet"))
	admin.PUT("/upstream-funding/:id/anysh/credentials", s.handle("anysh-credentials"))
	admin.GET("/upstream-funding/:id/exchange/payout", s.handle("payout-view"))
	admin.PUT("/upstream-funding/:id/exchange/payout/credentials", s.handle("payout-credentials"))
	admin.POST("/upstream-funding/:id/exchange/payout/preview", s.handle("payout-preview"))
	admin.POST("/upstream-funding/:id/exchange/payout/confirm", s.handle("payout-confirm"))
	admin.POST("/upstream-funding/:id/exchange/payout/cancel", s.handle("payout-cancel"))
	admin.POST("/upstream-funding/:id/exchange/payout/lookup", s.handle("payout-lookup"))
	admin.POST("/upstream-funding/:id/exchange/preview", s.handle("exchange-preview"))
	admin.GET("/upstream-funding/:id/exchange", s.handle("exchange"))
	admin.PUT("/upstream-funding/:id/exchange/credentials", s.handle("exchange-credentials"))
	admin.GET("/upstream-funding/:id/books/:source", s.handle("book-list"))
	admin.GET("/upstream-funding/:id/books/:source/networks", s.handle("book-networks"))
	admin.POST("/upstream-funding/:id/books/:source", s.handle("book-add"))
	admin.DELETE("/upstream-funding/:id/books/:source/:binding", s.handle("book-remove"))
	admin.GET("/upstream-funding/:id/binance", s.handle("bn-view"))
	admin.PUT("/upstream-funding/:id/binance/credentials", s.handle("bn-credentials"))
	admin.POST("/upstream-funding/:id/binance/preview", s.handle("bn-preview"))
	admin.POST("/upstream-funding/:id/binance/supplier/preview", s.handle("bn-supplier-preview"))
	admin.POST("/upstream-funding/:id/binance/supplier/confirm", s.handle("bn-supplier-confirm"))
	admin.POST("/upstream-funding/:id/binance/supplier/cancel", s.handle("bn-supplier-cancel"))
	admin.POST("/upstream-funding/:id/binance/supplier/lookup", s.handle("bn-supplier-lookup"))
	admin.POST("/upstream-funding/:id/binance/confirm", s.handle("bn-confirm"))
	admin.POST("/upstream-funding/:id/binance/cancel", s.handle("bn-cancel"))
	admin.POST("/upstream-funding/:id/binance/lookup", s.handle("bn-lookup"))
	admin.GET("/upstream-funding/:id/evm", s.handle("evm-view"))
	admin.GET("/upstream-funding/:id/evm/networks", s.handle("evm-networks"))
	admin.POST("/upstream-funding/:id/evm/bindings", s.handle("evm-bind"))
	admin.DELETE("/upstream-funding/:id/evm/bindings/:binding", s.handle("evm-remove"))
	admin.POST("/upstream-funding/:id/evm/preview", s.handle("evm-preview"))
	admin.POST("/upstream-funding/:id/evm/confirm", s.handle("evm-confirm"))
	admin.POST("/upstream-funding/:id/evm/cancel", s.handle("evm-cancel"))
	admin.POST("/upstream-funding/:id/evm/lookup", s.handle("evm-lookup"))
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
			gatewayPolicy := p
			// Independent exchange operations do not require the OKX credentials.
			if strings.HasPrefix(action, "anysh-") || strings.HasPrefix(action, "payout-") || strings.HasPrefix(action, "bn-") || strings.HasPrefix(action, "book-") || strings.HasPrefix(action, "exchange") {
				gatewayPolicy.Secrets = ""
			}
			g, e = s.gateway(id, gatewayPolicy)
		}
		if e != nil {
			ginutil.RespondError(c, response.CodeBadRequest, "error.connection_fetch_failed", nil)
			return
		}
		c.Header("Cache-Control", "no-store")
		ctx := c.Request.Context()
		var result any
		switch action {
		case "anysh-topup-list", "anysh-topup-config", "anysh-topup-create", "anysh-topup-preview", "anysh-topup-confirm", "anysh-topup-check", "anysh-topup-cancel":
			result, e = s.anyshTopupCommand(c, p, strings.TrimPrefix(action, "anysh-topup-"), g.Active)
		case "bn-supplier-preview", "bn-supplier-confirm", "bn-supplier-cancel", "bn-supplier-lookup":
			admin, ok := ginutil.GetAdminID(c)
			var input binanceSupplierInput
			if !ok || admin == 0 || c.ShouldBindJSON(&input) != nil {
				e = errors.New("bn_state")
				break
			}
			e = s.binanceSupplierCommand(ctx, p, g, action, admin, input)
		case "anysh-list", "anysh-check":
			if _, ok := ginutil.GetAdminID(c); !ok {
				return
			}
			if action == "anysh-list" {
				result, e = s.db.AnyshHistory(id)
			} else {
				var v d.AnyshDeposit
				v, e = s.db.AnyshByID(id, c.Param("deposit"))
				if e == nil {
					e = s.checkDeposit(ctx, p, v)
				}
				if e == nil {
					result, e = s.db.AnyshByID(id, v.ID)
				}
			}
		case "anysh-wallet", "anysh-credentials":
			if _, ok := ginutil.GetAdminID(c); !ok {
				return
			}
			result, e = s.anysh(c, p, g, action)
		case "payout-view", "payout-credentials", "payout-preview", "payout-confirm", "payout-cancel", "payout-lookup":
			admin, ok := ginutil.GetAdminID(c)
			if !ok {
				return
			}
			result, e = s.payoutCommand(c, p, g, action, admin)
		case "book-list", "book-networks", "book-add", "book-remove", "bn-view", "bn-credentials", "bn-preview", "bn-confirm", "bn-cancel", "bn-lookup":
			admin, ok := ginutil.GetAdminID(c)
			if !ok {
				return
			}
			result, e = s.exchangeOps(c, p, g, action, admin)
		case "evm-view", "evm-networks", "evm-bind", "evm-remove", "evm-preview", "evm-confirm", "evm-cancel", "evm-lookup":
			result, e = s.evmCommand(c, action, p, g)
		case "supplier-networks":
			if !g.WithdrawalsEnabled() {
				e = errors.New("keys")
				break
			}
			result, e = g.SupplierRoutes(ctx)
		case "exchange", "exchange-credentials", "exchange-preview":
			if action == "exchange-credentials" && p.Revision == 0 {
				p.SupplierKeyHash = g.SupplierKeyHash()
			}
			result, e = s.exchangeCommand(c, p, action)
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
			result = gin.H{"settings": p, "configured": p.Secrets != "", "anysh_configured": p.AnyshSecrets != "", "payout_configured": p.PayoutSecrets != "", "binance_configured": p.BinanceSecrets != "", "exchange_configured": p.ExchangeSecrets != "", "bitget_configured": p.BitgetSecrets != "", "orders": orders}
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
			if order.Source != "" {
				e = errors.New("state")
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
			var in struct{ ID, USD, Chain string }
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
				_, e = s.startOnChain(ctx, p, g, n, false, key, in.Chain)
				break
			}
			if row.Source != "" || row.ID != key {
				e = errors.New("state")
				break
			}
			if action == "recheck-recipient" {
				e = s.recheckRecipient(ctx, p, g, row)
				break
			}
			if action == "confirm" && (!row.Automatic || row.ReviewRequired) {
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
			var rejection *d.BinanceRejection
			if errors.As(e, &rejection) {
				response.Error(c, response.CodeBadRequest, i18n.T(i18n.ResolveLocale(c), "error.bn_rejected")+" ["+strconv.Itoa(rejection.Code)+"]")
				return
			}
			var readErr *gw.BitgetReadError
			if errors.As(e, &readErr) {
				key := "error.bitget_read"
				if readErr.Service == "exchange" {
					key = "error.exchange_read"
				}
				if strings.HasPrefix(action, "payout-") {
					key = "error.payout_read"
				}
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
			if e.Error() == "exchange_balance" || e.Error() == "exchange_read" || e.Error() == "exchange_mismatch" {
				ginutil.RespondError(c, response.CodeBadRequest, "error."+e.Error(), nil)
				return
			}
			switch e.Error() {
			case "anysh_topup_permission", "anysh_topup_read", "anysh_topup_state", "anysh_topup_amount", "anysh_topup_network", "anysh_topup_current", "anysh_topup_changed", "anysh_topup_expired", "anysh_topup_rejected", "anysh_topup_unknown", "anysh_read", "anysh_changed", "payout_rejected", "payout_unknown", "payout_read", "payout_amount", "payout_state", "payout_changed", "bn_state", "bn_read", "bn_amount", "bn_permission", "bn_whitelist", "bn_changed", "bn_unknown", "bn_travel", "book_entry", "evm_network":
				ginutil.RespondError(c, response.CodeBadRequest, "error."+e.Error(), nil)
				return
			}
			key := "error.funding_request"
			if strings.HasPrefix(action, "bitget-") {
				key = "error.bitget_request"
			}
			if strings.HasPrefix(action, "evm-") {
				key = "error.evm_request"
				switch e.Error() {
				case "evm_binding", "evm_amount", "evm_balance", "evm_network", "evm_active":
					key = "error." + e.Error()
				case "keys":
					key = "error.funding_keys"
				}
				ginutil.RespondError(c, response.CodeBadRequest, key, nil)
				return
			}
			switch e.Error() {
			case "supplier_addresses":
				key = "error.supplier_addresses"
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

func (s *Service) evmCommand(c *gin.Context, action string, p d.FundingPolicy, g gw.Client) (any, error) {
	wallet := fundingapp.NewEVMService(s.db, g, p)
	wallet.Sample = s.sampler(p)
	if action == "evm-lookup" && p.BitgetSecrets != "" {
		reader, err := s.bitgetReader(p)
		if err == nil {
			wallet.SetWalletReader(reader)
		}
	}
	if p.ExchangeSecrets != "" {
		if reader, e := s.exchangeReader(p); e == nil {
			wallet.SetDeposits(reader)
		}
	}
	ctx := c.Request.Context()
	switch action {
	case "evm-view":
		return wallet.View()
	case "evm-remove":
		return nil, wallet.Remove(c.Param("binding"))
	case "evm-networks":
		asset := strings.TrimSpace(c.Query("asset"))
		if g.Keys.Key == "" {
			return nil, errors.New("keys")
		}
		networks, err := g.EVMNetworks(ctx, asset)
		if err != nil || len(networks) == 0 {
			return gin.H{"networks": networks}, err
		}
		balance, err := g.EVMAvailable(ctx, asset)
		result := gin.H{"networks": networks, "available": balance}
		if p.ExchangeAddress != "" && err == nil {
			allowed := []string{}
			routes, e := gw.NewExchangeReader(s.client, gw.Credentials{}).Routes(ctx, asset)
			if e == nil {
				for _, n := range networks {
					for _, route := range routes {
						if route.Accepts(asset, n.Chain, n.Contract) {
							allowed = append(allowed, n.Chain)
						}
					}
				}
			}
			result["exchange_chains"] = allowed
		}
		return result, err
	case "evm-bind":
		var in struct {
			Anysh                 bool
			Label, Address, Asset string
			Networks              []d.EVMNetwork
			Acknowledged          bool
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			return nil, err
		}
		return nil, wallet.Bind(ctx, in.Label, in.Address, in.Asset, in.Networks, in.Acknowledged, in.Anysh)
	}
	var in struct {
		ID, Binding, Amount string
		ExchangeOnly        bool
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		return nil, err
	}
	id, err := uuid.Parse(in.ID)
	if err != nil || id == uuid.Nil {
		return nil, errors.New("id")
	}
	if action == "evm-preview" && in.ExchangeOnly {
		dest, err := s.db.EVMBinding(p.ConnectionID, g.AccountFingerprint(), in.Binding)
		if err != nil || p.ExchangeAddress == "" || !strings.EqualFold(dest.Address, p.ExchangeAddress) {
			return nil, errors.New("exchange_mismatch")
		}
	}
	return wallet.Command(ctx, action, strings.ReplaceAll(id.String(), "-", ""), in.Binding, in.Amount)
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
	if action != "bitget-preview" {
		row, err := s.db.BitgetByID(p.ConnectionID, key)
		if err != nil || row.BindingID != "" {
			return nil, errors.New("state")
		}
	}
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

func (s *Service) exchangeReader(p d.FundingPolicy) (*gw.ExchangeReader, error) {
	if p.ExchangeSecrets == "" {
		return nil, errors.New("exchange_read")
	}
	raw, e := s.c.SiteConnectionService.DecryptSecret(p.ExchangeSecrets)
	var keys gw.Credentials
	if e != nil || json.Unmarshal([]byte(raw), &keys) != nil {
		return nil, errors.New("exchange_read")
	}
	return gw.NewExchangeReader(s.client, keys), nil
}

func (s *Service) exchangeCommand(c *gin.Context, p d.FundingPolicy, action string) (any, error) {
	ctx := c.Request.Context()
	if action == "exchange-credentials" {
		var in struct {
			gw.Credentials
			Revision uint
		}
		if c.ShouldBindJSON(&in) != nil || in.Revision != p.Revision {
			return nil, errors.New("exchange_read")
		}
		for _, v := range []string{in.Key, in.Secret, in.Passphrase} {
			if v == "" || len(v) > 512 || strings.TrimSpace(v) != v || strings.ContainsAny(v, "\r\n") {
				return nil, errors.New("exchange_read")
			}
		}
		if _, e := gw.NewExchangeReader(s.client, in.Credentials).Balance(ctx, "USDT"); e != nil {
			return nil, e
		}
		raw, e := json.Marshal(in.Credentials)
		if e != nil {
			return nil, e
		}
		p.ExchangeSecrets, e = crypto.Encrypt(crypto.DeriveKey(s.c.Config.App.SecretKey), string(raw))
		if e != nil {
			return nil, e
		}
		return nil, s.db.SaveFundingPolicy(p)
	}
	coin := c.DefaultQuery("asset", "USDT")
	chain := c.Query("chain")
	var draft struct {
		Asset, Chain, Amount, Address, Binding string
		Revision                               uint
	}
	var saved d.EVMBinding
	if action == "exchange-preview" {
		if c.ShouldBindJSON(&draft) != nil || draft.Revision != p.Revision || !fundingapp.ValidEVMAddress(draft.Address) || strings.EqualFold(p.ExchangeAddress, draft.Address) || isSupplierRecipient(p, draft.Address) {
			return nil, errors.New("address")
		}
		coin, chain = draft.Asset, draft.Chain
		if draft.Binding != "" {
			var err error
			saved, err = s.db.EVMBinding(p.ConnectionID, bitgetBook, draft.Binding)
			if err != nil || saved.Address != draft.Address || saved.Asset != coin || saved.Chain != chain {
				return nil, errors.New("book_entry")
			}
		} else if !strings.EqualFold(p.BitgetAddress, draft.Address) {
			return nil, errors.New("address")
		} else {
			draft.Address = p.BitgetAddress
		}
	}
	r, err := s.exchangeReader(p)
	if err != nil {
		return nil, err
	}
	balance, err := r.Balance(ctx, coin)
	if err != nil {
		return nil, err
	}
	routes, err := r.Routes(ctx, coin)
	if err != nil {
		return nil, err
	}
	if action == "exchange-preview" {
		for _, route := range routes {
			if route.Chain != chain || draft.Binding != "" && route.Contract != saved.Contract || !route.Withdraw || strings.EqualFold(draft.Address, route.Contract) {
				continue
			}
			n, e := number(draft.Amount, int32(route.Scale))
			step, _ := decimal.NewFromString(route.Step)
			min, _ := decimal.NewFromString(route.Minimum)
			fee, _ := decimal.NewFromString(route.Fee)
			bal, _ := decimal.NewFromString(balance)
			if e != nil || n.LessThan(min) || n.LessThanOrEqual(fee) || step.IsPositive() && !n.Mod(step).IsZero() {
				return nil, errors.New("amount")
			}
			if n.Add(fee).GreaterThan(bal) {
				return nil, errors.New("exchange_balance")
			}
			return gin.H{"preview_only": true, "asset": coin, "chain": chain, "address": draft.Address, "amount": n.String(), "fee": fee.String(), "available": balance, "contract": route.Contract}, nil
		}
		return nil, errors.New("exchange_mismatch")
	}
	result := gin.H{"available": balance, "routes": routes, "asset": coin}
	if chain == "" {
		return result, nil
	}
	for _, route := range routes {
		if route.Chain == chain && route.Deposit {
			addr, err := r.Address(ctx, coin, chain)
			if err != nil {
				return nil, err
			}
			result["address"] = addr
			result["matches"] = strings.EqualFold(addr, p.ExchangeAddress)
			return result, nil
		}
	}
	return nil, errors.New("exchange_mismatch")
}

const bitgetBook = d.BitgetBook

func (s *Service) exchangeOps(c *gin.Context, p d.FundingPolicy, g gw.Client, action string, admin uint) (any, error) {
	ctx := c.Request.Context()
	if admin == 0 || !g.Active && action != "bn-view" && action != "bn-lookup" && action != "bn-cancel" {
		return nil, errors.New("bn_state")
	}
	if action == "bn-credentials" {
		var in struct {
			Key, Secret string
			Revision    uint
		}
		if c.ShouldBindJSON(&in) != nil || p.Revision != in.Revision {
			return nil, errors.New("bn_state")
		}
		for _, v := range []string{in.Key, in.Secret} {
			if len(v) == 0 || len(v) > 512 || strings.ContainsAny(v, " \t\r\n") {
				return nil, errors.New("bn_read")
			}
		}
		keys := gw.Credentials{Key: in.Key, Secret: in.Secret}
		enabled, e := gw.NewBinance(s.client, keys).Access(ctx)
		if e != nil {
			return nil, e
		}
		raw, e := json.Marshal(keys)
		if e != nil {
			return nil, e
		}
		p.BinanceSecrets, e = crypto.Encrypt(crypto.DeriveKey(s.c.Config.App.SecretKey), string(raw))
		if e != nil {
			return nil, e
		}
		if p.Revision == 0 {
			p.SupplierKeyHash = g.SupplierKeyHash()
		}
		return gin.H{"enabled": enabled}, s.db.SaveFundingPolicy(p)
	}
	if strings.HasPrefix(action, "book-") && c.Param("source") == "bitget" {
		return s.book(c, p, action, nil)
	}
	if strings.HasPrefix(action, "book-") && c.Param("source") != "binance" {
		return nil, errors.New("book_entry")
	}
	service, e := s.binanceService(p, action == "bn-lookup")
	if e != nil {
		return nil, e
	}
	if strings.HasPrefix(action, "book-") {
		return s.book(c, p, action, service.API)
	}
	var in fundingapp.BinanceInput
	if action != "bn-view" && c.ShouldBindJSON(&in) != nil {
		return nil, errors.New("bn_state")
	}

	return service.Command(ctx, action, in, admin)
}
func (s *Service) book(c *gin.Context, p d.FundingPolicy, action string, bn fundingapp.BinanceAPI) (any, error) {
	ctx := c.Request.Context()
	acct := bitgetBook
	if bn != nil {
		acct = bn.Account()
	}
	switch action {
	case "book-list":
		return s.db.EVMBindings(p.ConnectionID, acct)
	case "book-remove":
		return nil, s.db.RemoveEVMBinding(p.ConnectionID, acct, c.Param("binding"))
	}
	invalid := errors.New("book_entry")
	var in struct {
		Anysh                                  bool
		Label, Address, Chain, Asset, Contract string
		Acknowledged                           bool
	}
	in.Asset = c.Query("asset")
	if action == "book-add" {
		if c.ShouldBindJSON(&in) != nil || !in.Acknowledged {
			return nil, invalid
		}
		in.Label = strings.TrimSpace(in.Label)
		if in.Anysh && (strings.EqualFold(in.Address, p.ExchangeAddress) || strings.EqualFold(in.Address, p.BitgetAddress)) || !fundingapp.ValidBookEntry(in.Label, in.Address, p) || strings.EqualFold(in.Address, in.Contract) || bn == nil && strings.EqualFold(in.Address, p.ExchangeAddress) {
			return nil, invalid
		}
	}
	var nets []d.BinanceNetwork
	var balance string
	if bn != nil {
		var e error
		nets, balance, e = bn.Networks(ctx, in.Asset)
		if e != nil {
			return nil, e
		}
	} else {
		routes, e := gw.NewExchangeReader(s.client, gw.Credentials{}).Routes(ctx, in.Asset)
		if e != nil {
			return nil, e
		}
		for _, r := range routes {
			if r.Withdraw {
				nets = append(nets, d.BinanceNetwork{Chain: r.Chain, Contract: r.Contract, Minimum: r.Minimum, Fee: r.Fee})
			}
		}
	}
	if len(nets) == 0 {
		return nil, errors.New("evm_network")
	}
	if action == "book-networks" {
		return gin.H{"networks": nets, "available": balance}, nil
	}
	for _, n := range nets {
		if n.Chain != in.Chain || n.Contract != in.Contract {
			continue
		}
		entry := d.EVMBinding{ID: strings.ReplaceAll(uuid.NewString(), "-", ""), ConnectionID: p.ConnectionID, Account: acct, Label: in.Label, Anysh: in.Anysh, Address: strings.ToLower(in.Address), Asset: in.Asset, Chain: n.Chain, Contract: n.Contract}
		if bn != nil {
			if e := bn.Allowed(ctx, entry); e != nil {
				return nil, e
			}
		}
		if err := s.db.SaveEVMBindings([]d.EVMBinding{entry}); err != nil {
			return nil, invalid
		}
		return entry, nil
	}
	return nil, invalid
}

type binanceSupplierInput struct {
	ID, USD, Suffix, Chain string
	Acknowledged           bool
}

func (s *Service) binanceSupplierCommand(ctx context.Context, p d.FundingPolicy, g gw.Client, action string, admin uint, in binanceSupplierInput) error {
	stale := errors.New("bn_state")
	if admin == 0 {
		return stale
	}
	// A stale UI that still labels this transfer Polygon cannot authorize BSC.
	if (action == "bn-supplier-preview" || action == "bn-supplier-confirm") && in.Chain != d.BinanceSupplierChain {
		return errors.New("bn_changed")
	}
	if action == "bn-supplier-preview" {
		usd, err := number(in.USD, 2)
		if err != nil {
			return err
		}
		_, err = s.startBinanceFunding(ctx, p, g, usd, admin)
		return err
	}
	row, err := s.db.ActiveFunding(p.ConnectionID)
	if err != nil {
		return err
	}
	if row.ID == "" || row.Source != "binance" || row.ID != in.ID || row.Automatic {
		return stale
	}
	switch action {
	case "bn-supplier-confirm":
		if row.Chain != in.Chain || row.BinanceChain != "BSC" || admin != row.BinanceAdmin || row.State != "ready" || !in.Acknowledged || len(row.Address) != 42 || !strings.EqualFold(in.Suffix, row.Address[36:]) {
			return stale
		}
		return s.pay(ctx, p, g, row)
	case "bn-supplier-cancel":
		if row.State != "preparing" && row.State != "ready" && row.State != "blocked" {
			return stale
		}
		prev := row.State
		row.State, row.Slot = "cancelled", nil
		return s.db.MoveFunding(row, prev)
	case "bn-supplier-lookup":
		if row.State != "submitting" && row.State != "sent" {
			return stale
		}
		return s.reconcile(ctx, p, g, row)
	}
	return stale
}

func (s *Service) binanceService(p d.FundingPolicy, readers bool) (fundingapp.BinanceService, error) {
	if p.BinanceSecrets == "" {
		return fundingapp.BinanceService{}, errors.New("bn_read")
	}
	raw, e := s.c.SiteConnectionService.DecryptSecret(p.BinanceSecrets)
	var keys gw.Credentials
	if e != nil || json.Unmarshal([]byte(raw), &keys) != nil {
		return fundingapp.BinanceService{}, errors.New("bn_read")
	}
	api := gw.NewBinance(s.client, keys)
	service := fundingapp.BinanceService{Sample: s.sampler(p), DB: s.db, API: api, Policy: p}
	if readers {
		if reader, e := s.exchangeReader(p); e == nil {
			service.Deposits = reader
		}
		if reader, e := s.bitgetReader(p); e == nil {
			service.Reader = reader
		}
	}
	return service, nil
}

func (s *Service) payoutCommand(c *gin.Context, p d.FundingPolicy, g gw.Client, action string, admin uint) (any, error) {
	ctx := c.Request.Context()
	if admin == 0 || !g.Active && action != "payout-view" && action != "payout-lookup" && action != "payout-cancel" {
		return nil, fundingapp.ErrPayoutState
	}
	if action == "payout-credentials" {
		var input struct {
			gw.Credentials
			Revision uint
		}
		if c.ShouldBindJSON(&input) != nil || p.Revision != input.Revision {
			return nil, fundingapp.ErrPayoutState
		}
		for _, v := range []string{input.Key, input.Secret, input.Passphrase} {
			if v == "" || len(v) > 512 || strings.TrimSpace(v) != v || strings.ContainsAny(v, "\r\n") {
				return nil, payoutRead
			}
		}
		if err := gw.NewPayoutClient(s.client, input.Credentials).TestRead(ctx); err != nil {
			return nil, err
		}
		raw, err := json.Marshal(input.Credentials)
		if err != nil {
			return nil, payoutRead
		}
		p.PayoutSecrets, err = crypto.Encrypt(crypto.DeriveKey(s.c.Config.App.SecretKey), string(raw))
		if err != nil {
			return nil, payoutRead
		}
		if p.Revision == 0 {
			p.SupplierKeyHash = g.SupplierKeyHash()
		}
		if err = s.db.SaveFundingPolicy(p); err != nil {
			return nil, fundingapp.ErrPayoutState
		}
		return nil, nil
	}
	if action == "payout-view" {
		if coin := c.Query("asset"); coin != "" {
			api, err := s.payoutClient(p)
			if err != nil {
				return nil, err
			}
			balance, err := api.Balance(ctx, coin)
			if err != nil {
				return nil, err
			}
			routes, err := api.Routes(ctx, coin)
			if err != nil {
				return nil, err
			}
			return gin.H{"asset": coin, "available": balance, "routes": routes}, nil
		}
		return s.db.Payouts(p.ConnectionID)
	}
	var in fundingapp.PayoutInput
	if c.ShouldBindJSON(&in) != nil {
		return nil, fundingapp.ErrPayoutState
	}
	api, err := s.payoutClient(p)
	if err != nil {
		return nil, err
	}
	svc := fundingapp.PayoutService{Sample: s.sampler(p), DB: s.db, API: api}
	return svc.Command(ctx, p, in, admin, action)
}

func (s *Service) anysh(c *gin.Context, p d.FundingPolicy, g gw.Client, action string) (anysh.Wallet, error) {
	var keys anysh.Credentials
	if action == "anysh-wallet" {
		if p.AnyshSecrets == "" {
			return anysh.Wallet{}, anysh.ErrRead
		}
		raw, err := s.c.SiteConnectionService.DecryptSecret(p.AnyshSecrets)
		if err != nil || json.Unmarshal([]byte(raw), &keys) != nil {
			return anysh.Wallet{}, anysh.ErrRead
		}
		return keys.Wallet(c.Request.Context(), s.client)
	}
	var in struct {
		anysh.Credentials
		Revision uint `json:"revision"`
	}
	if !g.Active || c.ShouldBindJSON(&in) != nil || in.Revision != p.Revision {
		return anysh.Wallet{}, errors.New("anysh_changed")
	}
	keys = in.Credentials
	w, err := keys.Wallet(c.Request.Context(), s.client)
	if err != nil {
		return anysh.Wallet{}, err
	}
	raw, err := json.Marshal(keys)
	if err != nil {
		return anysh.Wallet{}, anysh.ErrRead
	}
	p.AnyshSecrets, err = crypto.Encrypt(crypto.DeriveKey(s.c.Config.App.SecretKey), string(raw))
	if err != nil {
		return anysh.Wallet{}, anysh.ErrRead
	}
	if p.Revision == 0 {
		p.SupplierKeyHash = g.SupplierKeyHash()
	}
	if err = s.db.SaveFundingPolicy(p); err != nil {
		return anysh.Wallet{}, errors.New("anysh_changed")
	}
	return w, nil
}

func (s *Service) sampler(p d.FundingPolicy) fundingapp.BalanceSampler {
	if p.AnyshSecrets == "" {
		return nil
	}
	return func(ctx context.Context) (string, string, string, error) {
		var keys anysh.Credentials
		raw, err := s.c.SiteConnectionService.DecryptSecret(p.AnyshSecrets)
		if err != nil || json.Unmarshal([]byte(raw), &keys) != nil {
			return "", "", "", anysh.ErrRead
		}
		w, err := keys.Wallet(ctx, s.client)
		digest := sha256.Sum256([]byte(p.AnyshSecrets))
		return w.Balance, w.Currency, hex.EncodeToString(digest[:]), err
	}
}

func (s *Service) anyshTopupCommand(c *gin.Context, p d.FundingPolicy, action string, active bool) (any, error) {
	admin, ok := ginutil.GetAdminID(c)
	if !ok || admin == 0 {
		return nil, errors.New("anysh_topup_state")
	}
	// History remains visible when a credential needs updating.
	if action == "list" {
		return (fundingapp.AnyshTopupService{DB: s.db, Policy: p}).List()
	}
	svc, e := s.anyshTopupService(p)
	if e != nil {
		return nil, e
	}
	if action == "config" {
		return svc.Config(c.Request.Context())
	}
	if !active && action != "check" && action != "cancel" {
		return nil, errors.New("anysh_topup_state")
	}
	var in fundingapp.AnyshTopupInput
	if c.ShouldBindJSON(&in) != nil {
		return nil, errors.New("anysh_topup_state")
	}
	return svc.Command(c.Request.Context(), action, in, admin)
}
