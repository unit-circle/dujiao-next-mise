package upstreamfunding

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/crypto"
	fundingapp "github.com/dujiao-next/internal/modules/upstreamfunding/application"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/anysh"
	gw "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gateway"
	store "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gormstore"
	"github.com/dujiao-next/internal/platform/cardapi"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"net/http"
	"strings"
	"time"
)

type Service struct {
	c      *container.Container
	db     *store.Store
	client *http.Client
}

func New(c *container.Container) *Service {
	return &Service{c: c, db: store.New(gormdb.DB), client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (s *Service) gateway(id uint, p d.FundingPolicy) (gw.Client, error) {
	conn, e := s.c.SiteConnectionService.GetByID(id)
	if e != nil || conn == nil || conn.Protocol != "misebako" || strings.TrimSuffix(conn.BaseURL, "/") != gw.SupplierOrigin {
		return gw.Client{}, errors.New("connection")
	}
	token, e := s.c.SiteConnectionService.DecryptSecret(conn.ApiSecret)
	if e != nil {
		return gw.Client{}, e
	}
	g := gw.New(s.client, token)
	g.Active = conn.Status == "active"
	if p.Secrets != "" {
		raw, e := s.c.SiteConnectionService.DecryptSecret(p.Secrets)
		if e != nil {
			return gw.Client{}, e
		}
		if e = json.Unmarshal([]byte(raw), &g.Keys); e != nil {
			return gw.Client{}, e
		}
	}
	return g, nil
}

type settings struct {
	gw.Credentials
	Address, Threshold, Target string
	ExchangeAddress            string    `json:"exchange_address"`
	ExtraAddresses             *[]string `json:"extra_addresses"`
	BitgetAddress              string    `json:"bitget_address"`
	AutoLimit                  string    `json:"auto_limit"`
	Enabled                    bool
	Revision                   uint
}

func (s *Service) storedWalletReader(p d.FundingPolicy) (*gw.BitgetReader, error) {
	if p.BitgetSecrets == "" {
		return nil, nil
	}
	raw, err := s.c.SiteConnectionService.DecryptSecret(p.BitgetSecrets)
	if err != nil {
		return nil, err
	}
	var keys gw.BitgetCredentials
	if err = json.Unmarshal([]byte(raw), &keys); err != nil || keys.Key == "" || keys.Secret == "" {
		return nil, errors.New("bitget_credentials")
	}
	return gw.NewBitgetReader(s.client, keys), nil
}

func (s *Service) bitgetReader(p d.FundingPolicy) (fundingapp.WalletReceiptReader, error) {
	reader, err := s.storedWalletReader(p)
	if err != nil || reader == nil {
		return nil, err
	}
	return reader, nil
}

func (s *Service) configureWalletReader(ctx context.Context, p d.FundingPolicy, g gw.Client, keys gw.BitgetCredentials, revision uint) error {
	if p.Revision != revision {
		return store.ErrFundingConflict
	}
	keys.Key, keys.Secret = strings.TrimSpace(keys.Key), strings.TrimSpace(keys.Secret)
	if keys.Key == "" && keys.Secret == "" {
		reader, err := s.storedWalletReader(p)
		if err != nil {
			return err
		}
		if reader == nil {
			return errors.New("bitget_credentials")
		}
		return reader.TestConnection(ctx)
	}
	if keys.Key == "" || keys.Secret == "" || len(keys.Key) > 512 || len(keys.Secret) > 1024 {
		return errors.New("bitget_credentials")
	}
	if err := gw.NewBitgetReader(s.client, keys).TestConnection(ctx); err != nil {
		return err
	}
	raw, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	encrypted, err := crypto.Encrypt(crypto.DeriveKey(s.c.Config.App.SecretKey), string(raw))
	if err != nil {
		return err
	}
	p.SupplierKeyHash = g.SupplierKeyHash()
	return s.db.SaveBitgetCredentials(p, encrypted)
}

func number(v string, precision int32) (decimal.Decimal, error) {
	return d.ParseAmount(v, precision)
}
func (s *Service) configure(ctx context.Context, id uint, in settings) error {
	p, e := s.db.FundingPolicy(id)
	if e != nil {
		return e
	}
	if p.Revision != in.Revision {
		return store.ErrFundingConflict
	}
	g, e := s.gateway(id, p)
	if e != nil {
		return e
	}
	if in.Key != "" || in.Secret != "" || in.Passphrase != "" {
		if in.Key == "" || in.Secret == "" || in.Passphrase == "" {
			return errors.New("keys")
		}
		g.Keys = in.Credentials
		if _, e = g.AvailableUSDT(ctx); e != nil {
			return e
		}
		raw, e := json.Marshal(in.Credentials)
		if e != nil {
			return e
		}
		p.Secrets, e = crypto.Encrypt(crypto.DeriveKey(s.c.Config.App.SecretKey), string(raw))
		if e != nil {
			return e
		}
	}
	upstream, err := savedPolygonAddress(p.Address, in.Address)
	if err != nil {
		return err
	}
	if in.ExtraAddresses != nil {
		if len(*in.ExtraAddresses) > 9 || (upstream == "" && len(*in.ExtraAddresses) > 0) {
			return errors.New("supplier_addresses")
		}
		seen := map[string]bool{strings.ToLower(upstream): true}
		p.ExtraAddresses = []string{}
		for _, raw := range *in.ExtraAddresses {
			address := strings.TrimSpace(raw)
			lower := strings.ToLower(address)
			if !fundingapp.ValidEVMAddress(address) || seen[lower] {
				return errors.New("supplier_addresses")
			}
			seen[lower] = true
			p.ExtraAddresses = append(p.ExtraAddresses, address)
		}
	} else if !strings.EqualFold(p.Address, upstream) && len(p.ExtraAddresses) > 0 {
		// Older admin pages cannot display or explicitly retain the other recipients.
		return errors.New("supplier_addresses")
	}
	wallet, err := savedPolygonAddress(p.BitgetAddress, in.BitgetAddress)
	if err != nil {
		return err
	}
	exchangeAddress, err := savedPolygonAddress(p.ExchangeAddress, in.ExchangeAddress)
	if err != nil {
		return err
	}
	if exchangeAddress != "" {
		if !fundingapp.ValidEVMAddress(exchangeAddress) || strings.EqualFold(exchangeAddress, wallet) {
			return errors.New("address")
		}
		for _, addr := range append([]string{upstream}, p.ExtraAddresses...) {
			if strings.EqualFold(addr, exchangeAddress) || strings.EqualFold(addr, wallet) && wallet != "" {
				return errors.New("address")
			}
		}
	}
	p.ExchangeAddress = exchangeAddress
	if in.Enabled {
		lo, e1 := number(in.Threshold, 2)
		hi, e2 := number(in.Target, 2)
		_, e3 := number(in.AutoLimit, 6)
		if e1 != nil || e2 != nil || e3 != nil || !hi.GreaterThan(lo) || upstream == "" || p.Secrets == "" {
			return errors.New("settings")
		}
	}
	p.SupplierKeyHash = g.SupplierKeyHash()
	p.Enabled = in.Enabled
	p.Address = upstream
	p.BitgetAddress = wallet
	p.Threshold = in.Threshold
	p.Target = in.Target
	p.AutoLimit = in.AutoLimit
	return s.db.SaveFundingPolicy(p)
}

// Blank address fields keep the saved recipient, including for older admin clients.
func savedPolygonAddress(saved, input string) (string, error) {
	address := strings.TrimSpace(input)
	if address == "" {
		return saved, nil
	}
	if !fundingapp.ValidEVMAddress(address) {
		return "", errors.New("address")
	}
	return address, nil
}
func (s *Service) start(ctx context.Context, p d.FundingPolicy, g gw.Client, usd decimal.Decimal, auto bool, requestID string) (d.FundingOrder, error) {
	return s.startOnChain(ctx, p, g, usd, auto, requestID, "USDT-Polygon")
}
func (s *Service) startOnChain(ctx context.Context, p d.FundingPolicy, g gw.Client, usd decimal.Decimal, auto bool, requestID, chain string) (d.FundingOrder, error) {
	if chain == "" {
		chain = "USDT-Polygon"
	}
	if chain != "USDT-Polygon" {
		if auto || gw.CashierNetwork(chain) == "" {
			return d.FundingOrder{}, errors.New("network_limits")
		}
		if _, _, e := g.SupplierTerms(ctx, chain, usd); e != nil {
			return d.FundingOrder{}, e
		}
	}
	row := d.FundingOrder{Chain: chain, ID: requestID, ConnectionID: p.ConnectionID, Slot: &p.ConnectionID, USD: usd.StringFixed(2), Automatic: auto, State: "preparing", Revision: p.Revision}
	if !g.Active || p.SupplierKeyHash != g.SupplierKeyHash() || p.Secrets == "" || !d.PolygonRecipient(p.Address) {
		return row, errors.New("setup")
	}
	if e := s.db.ReserveFunding(&row); e != nil {
		return row, errors.New("active")
	}
	return s.prepare(ctx, p, g, row)
}
func (s *Service) startBinanceFunding(ctx context.Context, p d.FundingPolicy, g gw.Client, usd decimal.Decimal, admin uint) (d.FundingOrder, error) {
	row := d.FundingOrder{ID: "BS" + strings.ReplaceAll(uuid.NewString(), "-", "")[:30], Source: "binance", BinanceAdmin: admin, Chain: d.BinanceSupplierChain, ConnectionID: p.ConnectionID, Slot: &p.ConnectionID, USD: usd.StringFixed(2), State: "preparing", Revision: p.Revision}
	if admin == 0 || !g.Active || p.SupplierKeyHash != g.SupplierKeyHash() || p.BinanceSecrets == "" || !d.PolygonRecipient(p.Address) {
		return row, errors.New("setup")
	}
	// Share the unique supplier slot with manual and automatic OKX top-ups.
	if err := s.db.ReserveFunding(&row); err != nil {
		return row, errors.New("active")
	}
	return s.prepare(ctx, p, g, row)
}

func isSupplierRecipient(p d.FundingPolicy, address string) bool {
	if !d.PolygonRecipient(address) {
		return false
	}
	if strings.EqualFold(p.Address, address) {
		return true
	}
	for _, entry := range p.ExtraAddresses {
		if strings.EqualFold(entry, address) {
			return true
		}
	}
	return false
}

func checkoutMatches(i gw.Invoice, usd decimal.Decimal, chain string) error {
	if i.Status != 1 || i.Currency != "USD" || !i.USD.Equal(usd) || !i.Actual.IsPositive() || !i.Actual.Equal(i.Actual.Round(6)) || i.Token != "USDT" || gw.CashierNetwork(chain) == "" || !strings.EqualFold(i.Network, gw.CashierNetwork(chain)) || !d.PolygonRecipient(i.Address) {
		return errors.New("invoice_mismatch")
	}
	if time.Until(time.UnixMilli(i.Expiry)) < time.Minute {
		return errors.New("expired")
	}
	return nil
}
func (s *Service) prepare(ctx context.Context, p d.FundingPolicy, g gw.Client, row d.FundingOrder) (d.FundingOrder, error) {
	usd, _ := number(row.USD, 2)
	if row.Revision != p.Revision {
		return row, s.block(&row, "settings_changed")
	}
	if row.SupplierID == "" {
		// Reuse the durable request ID after a timeout. Save the returned order before querying the cashier.
		sid, tid, err := g.CreateCheckout(ctx, row.ID, usd)
		if err != nil {
			if err.Error() == "supplier_denied" {
				return row, s.block(&row, "supplier_denied")
			}
			return row, err
		}
		row.SupplierID = sid
		row.TradeID = tid
		if err = s.db.MoveFunding(row, "preparing"); err != nil {
			return row, err
		}
	}
	inv, e := g.InvoiceForChain(ctx, row.TradeID, row.Chain)
	if e != nil {
		return row, e
	}
	return s.priceInvoice(ctx, p, g, row, inv, usd)
}

// Recheck the original trade only. Adding an address must never itself send money.
func (s *Service) recheckRecipient(ctx context.Context, p d.FundingPolicy, g gw.Client, row d.FundingOrder) error {
	if row.State != "blocked" || row.Issue != "supplier_unlisted" || row.WithdrawalID != "" || row.TradeID == "" || row.SupplierID == "" || row.Slot == nil ||
		!g.Active || !g.MatchesActiveSupplier(p.SupplierKeyHash) || p.Secrets == "" || !isSupplierRecipient(p, row.Address) {
		return errors.New("state")
	}
	usd, err := number(row.USD, 2)
	if err != nil {
		return err
	}
	status, err := g.TopupStatus(ctx, row.SupplierID)
	if err != nil {
		return err
	}
	if status != "PENDING" {
		return s.block(&row, "invoice_mismatch")
	}
	inv, err := g.CurrentInvoice(ctx, row.TradeID)
	if err != nil {
		return err
	}
	row.Revision = p.Revision
	row.ReviewRequired = true
	_, err = s.priceInvoice(ctx, p, g, row, inv, usd)
	return err
}

func (s *Service) priceInvoice(ctx context.Context, p d.FundingPolicy, g gw.Client, row d.FundingOrder, inv gw.Invoice, usd decimal.Decimal) (d.FundingOrder, error) {
	previous := row.State
	if e := checkoutMatches(inv, usd, row.Chain); e != nil {
		return row, s.block(&row, e.Error())
	}
	if row.Address != "" && !strings.EqualFold(row.Address, inv.Address) {
		return row, s.block(&row, "supplier_changed")
	}
	if row.Net != "" && row.Net != inv.Actual.String() {
		return row, s.block(&row, "quote_changed")
	}
	row.Address = inv.Address
	row.Net = inv.Actual.String()
	row.Expires = time.UnixMilli(inv.Expiry)
	if row.Chain == "" {
		row.Chain = "USDT-Polygon"
	}
	if !isSupplierRecipient(p, inv.Address) {
		return row, s.block(&row, "supplier_unlisted")
	}
	if row.Source == "binance" {
		bs, err := s.binanceService(p, false)
		if err != nil {
			return row, s.block(&row, "bn_read")
		}
		quoted, err := bs.SupplierQuote(ctx, row)
		if err != nil {
			return row, s.block(&row, err.Error())
		}
		quoted.State = "ready"
		return quoted, s.db.MoveFunding(quoted, previous)
	}
	network, fee, e := g.SupplierTerms(ctx, row.Chain, inv.Actual)
	if e != nil {
		return row, s.block(&row, gw.TermsIssue(e))
	}
	row.Chain = network.Chain
	row.Fee = fee.String()
	row.Issue = ""
	row.State = "ready"
	return row, s.db.MoveFunding(row, previous)
}
func (s *Service) block(row *d.FundingOrder, reason string) error {
	previous := row.State
	row.State = "blocked"
	row.Issue = reason
	return s.db.MoveFunding(*row, previous)
}
func (s *Service) pay(ctx context.Context, p d.FundingPolicy, g gw.Client, row d.FundingOrder) error {
	if row.State != "ready" {
		return errors.New("state")
	}
	if !g.Active || p.SupplierKeyHash != g.SupplierKeyHash() || row.Revision != p.Revision || row.Automatic && !p.Enabled {
		return s.block(&row, "settings_changed")
	}
	usd, err := number(row.USD, 2)
	if err != nil {
		return err
	}
	var live struct {
		Code int `json:"status_code"`
		Data struct{ Status int }
	}
	if err = g.Request(ctx, gw.CashierOrigin, "/pay/check-status/"+row.TradeID, nil, "", &live); err != nil {
		return err
	}
	if live.Code != 200 || live.Data.Status != 1 {
		return s.block(&row, "invoice_mismatch")
	}
	net, e := number(row.Net, 6)
	if e != nil || !isSupplierRecipient(p, row.Address) {
		return s.block(&row, "invoice_mismatch")
	}
	var bs fundingapp.BinanceService
	if row.Source == "binance" {
		if row.Automatic || row.BinanceAdmin == 0 {
			return errors.New("bn_state")
		}
		status, err := g.TopupStatus(ctx, row.SupplierID)
		if err != nil {
			return err
		}
		if status != "PENDING" {
			return s.block(&row, "invoice_mismatch")
		}
		bs, e = s.binanceService(p, false)
		if e != nil {
			return e
		}
		quoted, err := bs.SupplierQuote(ctx, row)
		if err != nil {
			return err
		}
		if quoted.Total != row.Total || quoted.Fee != row.Fee || quoted.BinanceChain != row.BinanceChain {
			return s.block(&row, "quote_changed")
		}
	} else {
		n, fee, e := g.SupplierTerms(ctx, row.Chain, net)
		if e != nil {
			// A recheck can fail transiently. Keep the original preview and retry semantics.
			if issue := gw.TermsIssue(e); row.Issue != issue {
				if err := s.db.ReadyIssue(row.ID, issue); err != nil {
					return err
				}
			}
			return e
		}
		if strings.HasPrefix(row.Issue, "terms:") {
			if err := s.db.ReadyIssue(row.ID, ""); err != nil {
				return err
			}
			row.Issue = ""
		}
		if row.Fee != fee.String() || row.Chain != n.Chain {
			return s.block(&row, "quote_changed")
		}
		if row.Automatic {
			balance, e := g.SupplierBalance(ctx)
			if e != nil {
				return e
			}
			lo, _ := number(p.Threshold, 2)
			hi, _ := number(p.Target, 2)
			limit, _ := number(p.AutoLimit, 6)
			if !balance.LessThan(lo) || !hi.Sub(balance).Equal(usd) || net.Add(fee).GreaterThan(limit) {
				return s.block(&row, "rule_changed")
			}
		}
		available, e := g.AvailableUSDT(ctx)
		if e != nil {
			return e
		}
		bal, e := decimal.NewFromString(available)
		if e != nil {
			return e
		}
		if shortage := net.Add(fee).Sub(bal); shortage.IsPositive() {
			return s.block(&row, "short:"+shortage.String())
		}
	}
	// Last external read before the durable claim: never switch networks or
	// substitute another address, even if both are on the operator's list.
	inv, e := g.CurrentInvoice(ctx, row.TradeID)
	if e != nil {
		return e
	}
	if e = checkoutMatches(inv, usd, row.Chain); e != nil {
		return s.block(&row, e.Error())
	}
	if !strings.EqualFold(row.Address, inv.Address) {
		return s.block(&row, "supplier_changed")
	}
	if !inv.Actual.Equal(net) {
		return s.block(&row, "quote_changed")
	}
	if time.Until(row.Expires) < time.Minute {
		return s.block(&row, "expired")
	}
	row.State = "submitting"
	if e = s.db.MoveFunding(row, "ready"); e != nil {
		return e
	}
	// Persist the claim BEFORE sending. Once claimed, recovery only looks up the withdrawal.
	if row.Source == "binance" {
		id, err := bs.API.Submit(ctx, binanceSupplierOrder(bs, row))
		var rejection *d.BinanceRejection
		if errors.As(err, &rejection) {
			if e = s.block(&row, "bn_rejected"); e != nil {
				return e
			}
			return err
		}
		if err != nil || id == "" {
			if e = s.db.PendingIssue(row.ID, "bn_unknown"); e != nil {
				return e
			}
			return errors.New("bn_unknown")
		}
		row.WithdrawalID, row.State = id, "sent"
		return s.db.MoveFunding(row, "submitting")
	}
	wdID, e := g.SubmitWithdrawal(ctx, row.ID, row.Address, row.Chain, row.Net)
	if errors.Is(e, gw.ErrWithdrawalReceipt) {
		return s.db.PendingIssue(row.ID, "wd:response")
	}
	if e != nil {
		issue := gw.WithdrawalIssue(e)
		var diag *gw.BalanceError
		if errors.As(e, &diag) && gw.ConfirmedRejection(diag) {
			return s.block(&row, issue)
		}
		if err := s.db.PendingIssue(row.ID, issue); err != nil {
			return err
		}
		return errors.New("withdrawal_pending")
	}
	row.WithdrawalID = wdID
	row.State = "sent"
	return s.db.MoveFunding(row, "submitting")
}
func binanceSupplierOrder(bs fundingapp.BinanceService, row d.FundingOrder) d.BinanceOrder {
	return d.BinanceOrder{ID: row.ID, Account: bs.API.Account(), State: row.State, Asset: "USDT", Amount: row.Total, Chain: row.BinanceChain, Address: row.Address, RemoteID: row.WithdrawalID, CreatedAt: row.CreatedAt}
}

func (s *Service) reconcileBinanceFunding(ctx context.Context, p d.FundingPolicy, row d.FundingOrder) error {
	if row.TxID != "" {
		return nil
	}
	bs, err := s.binanceService(p, false)
	if err != nil {
		return err
	}
	result, err := bs.API.Lookup(ctx, binanceSupplierOrder(bs, row))
	if err != nil {
		return err
	}
	previous := row.State
	if result.State == "sent" && previous == "sent" && row.WithdrawalID == result.RemoteID {
		return nil
	}
	row.WithdrawalID, row.State, row.Issue = result.RemoteID, "sent", ""
	switch result.State {
	case "rejected":
		row.State, row.Slot, row.Issue = "failed", nil, "bn_rejected"
	case "completed":
		row.TxID = result.TxID
		if result.Net != row.Net || result.ActualFee != row.Fee {
			row.Issue = "bn_difference"
		}
	}
	return s.db.MoveFunding(row, previous)
}

func (s *Service) reconcile(ctx context.Context, p d.FundingPolicy, g gw.Client, row d.FundingOrder) error {
	switch row.State {
	case "preparing":
		_, e := s.prepare(ctx, p, g, row)
		return e
	case "ready":
		if time.Now().After(row.Expires) {
			return s.block(&row, "expired")
		}
		if row.Source == "" && row.Automatic && !row.ReviewRequired {
			return s.pay(ctx, p, g, row)
		}
	case "submitting", "sent":
		topup, supplierErr := g.TopupStatus(ctx, row.SupplierID)
		prev := row.State
		if topup == "CREDITED" {
			if row.Source == "binance" {
				row.Issue = ""
			}
			row.Slot = nil
			row.State = "credited"
			return s.db.MoveFunding(row, prev)
		}
		if row.Source == "binance" {
			return s.reconcileBinanceFunding(ctx, p, row)
		}
		receipt, err := g.WithdrawalReceipt(ctx, row.ID)
		if err != nil {
			return err
		}
		if receipt == nil {
			if !row.Automatic && row.State == "submitting" && !row.Expires.IsZero() && time.Now().After(row.Expires) && supplierErr == nil {
				review := fundingapp.ManualReview{Store: s.db, Gateway: g}
				return review.Record(ctx, p, row, topup)
			}
			if row.State == "submitting" && row.Issue == "" {
				if err := s.db.FirstLookupEmpty(row.ID); err != nil {
					return err
				}
			}
			return supplierErr
		}
		row.WithdrawalID = receipt.WdID
		row.Issue = ""
		switch receipt.State {
		case "-1", "-2":
			row.State = "failed"
			row.Slot = nil
		default:
			row.State = "sent"
		}
		if row.State != prev {
			return s.db.MoveFunding(row, prev)
		}
		return supplierErr
	}
	return nil
}
func (s *Service) tick(ctx context.Context, p d.FundingPolicy) error {
	row, e := s.db.ActiveFunding(p.ConnectionID)
	if e != nil {
		return e
	}
	if row.ID == "" && !p.Enabled {
		return nil
	}
	if row.Source == "binance" {
		p.Secrets = ""
	}
	g, e := s.gateway(p.ConnectionID, p)
	if e != nil {
		return e
	}
	if row.ID != "" {
		return s.reconcile(ctx, p, g, row)
	}
	available, e := g.SupplierBalance(ctx)
	if e != nil {
		return e
	}
	low, e := number(p.Threshold, 2)
	if e != nil || !available.LessThan(low) {
		return e
	}
	target, e := number(p.Target, 2)
	if e != nil || !target.GreaterThan(low) {
		return errors.New("settings")
	}
	_, e = s.start(ctx, p, g, target.Sub(available), true, strings.ReplaceAll(uuid.NewString(), "-", ""))
	return e
}

var payoutRead = errors.New("payout_read")

func (s *Service) payoutClient(p d.FundingPolicy) (*gw.PayoutClient, error) {
	if p.PayoutSecrets == "" {
		return nil, payoutRead
	}
	raw, err := s.c.SiteConnectionService.DecryptSecret(p.PayoutSecrets)
	var k gw.Credentials
	if err != nil || json.Unmarshal([]byte(raw), &k) != nil || k.Key == "" || k.Secret == "" || k.Passphrase == "" {
		return nil, payoutRead
	}
	return gw.NewPayoutClient(s.client, k), nil
}

func (s *Service) anyshTopupService(p d.FundingPolicy) (fundingapp.AnyshTopupService, error) {
	var svc fundingapp.AnyshTopupService
	if p.AnyshSecrets == "" {
		return svc, errors.New("anysh_topup_permission")
	}
	raw, e := s.c.SiteConnectionService.DecryptSecret(p.AnyshSecrets)
	var keys anysh.Credentials
	if e != nil || json.Unmarshal([]byte(raw), &keys) != nil {
		return svc, errors.New("anysh_topup_permission")
	}
	api, e := cardapi.NewClient(cardapi.Config{APIKey: keys.Key, Secret: keys.Secret, HTTPClient: s.client})
	if e != nil {
		return svc, errors.New("anysh_topup_permission")
	}
	bn, e := s.binanceService(p, true)
	if e != nil {
		return svc, e
	}
	h := sha256.Sum256([]byte(keys.Key))
	return fundingapp.AnyshTopupService{DB: s.db, API: api, Binance: bn.API, Policy: p, Wallet: hex.EncodeToString(h[:])}, nil
}
