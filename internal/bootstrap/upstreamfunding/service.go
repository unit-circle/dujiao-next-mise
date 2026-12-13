package upstreamfunding

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/crypto"
	fundingapp "github.com/dujiao-next/internal/modules/upstreamfunding/application"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	gw "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gateway"
	store "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gormstore"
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
	BitgetAddress              string `json:"bitget_address"`
	AutoLimit                  string `json:"auto_limit"`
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
	wallet, err := savedPolygonAddress(p.BitgetAddress, in.BitgetAddress)
	if err != nil {
		return err
	}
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
	if !d.PolygonRecipient(address) {
		return "", errors.New("address")
	}
	return address, nil
}
func (s *Service) start(ctx context.Context, p d.FundingPolicy, g gw.Client, usd decimal.Decimal, auto bool, requestID string) (d.FundingOrder, error) {
	row := d.FundingOrder{ID: requestID, ConnectionID: p.ConnectionID, Slot: &p.ConnectionID, USD: usd.StringFixed(2), Automatic: auto, State: "preparing", Revision: p.Revision}
	if !g.Active || p.SupplierKeyHash != g.SupplierKeyHash() || p.Secrets == "" || !gw.AddressPattern.MatchString(p.Address) {
		return row, errors.New("setup")
	}
	if e := s.db.ReserveFunding(&row); e != nil {
		return row, errors.New("active")
	}
	return s.prepare(ctx, p, g, row)
}
func checkoutMatches(i gw.Invoice, p d.FundingPolicy, usd decimal.Decimal) error {
	if i.Status != 1 || i.Currency != "USD" || !i.USD.Equal(usd) || !i.Actual.IsPositive() || !i.Actual.Equal(i.Actual.Round(6)) || i.Token != "USDT" || !strings.EqualFold(i.Network, "polygon") || !gw.AddressPattern.MatchString(i.Address) || !strings.EqualFold(i.Address, p.Address) {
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
	inv, e := g.Invoice(ctx, row.TradeID, false)
	if e != nil {
		return row, e
	}
	if e = checkoutMatches(inv, p, usd); e != nil {
		return row, s.block(&row, e.Error())
	}
	network, fee, e := g.WithdrawalTerms(ctx, inv.Actual)
	if e != nil {
		return row, s.block(&row, gw.TermsIssue(e))
	}
	row.Address = inv.Address
	row.Net = inv.Actual.String()
	row.Chain = network.Chain
	row.Fee = fee.String()
	row.Expires = time.UnixMilli(inv.Expiry)
	row.State = "ready"
	return row, s.db.MoveFunding(row, "preparing")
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
	inv, e := g.Invoice(ctx, row.TradeID, false)
	if e != nil {
		return e
	}
	if e = checkoutMatches(inv, p, usd); e != nil {
		return s.block(&row, e.Error())
	}
	n, fee, e := g.WithdrawalTerms(ctx, inv.Actual)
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
	if row.Net != inv.Actual.String() || row.Fee != fee.String() || row.Chain != n.Chain {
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
		if !balance.LessThan(lo) || !hi.Sub(balance).Equal(usd) || inv.Actual.Add(fee).GreaterThan(limit) {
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
	if shortage := inv.Actual.Add(fee).Sub(bal); shortage.IsPositive() {
		return s.block(&row, "short:"+shortage.String())
	}
	row.State = "submitting"
	if e = s.db.MoveFunding(row, "ready"); e != nil {
		return e
	}
	// Persist the claim BEFORE sending. Once claimed, recovery only looks up the withdrawal.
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
func (s *Service) reconcile(ctx context.Context, p d.FundingPolicy, g gw.Client, row d.FundingOrder) error {
	switch row.State {
	case "preparing":
		_, e := s.prepare(ctx, p, g, row)
		return e
	case "ready":
		if time.Now().After(row.Expires) {
			return s.block(&row, "expired")
		}
		if row.Automatic {
			return s.pay(ctx, p, g, row)
		}
	case "submitting", "sent":
		topup, supplierErr := g.TopupStatus(ctx, row.SupplierID)
		prev := row.State
		if topup == "CREDITED" {
			row.Slot = nil
			row.State = "credited"
			return s.db.MoveFunding(row, prev)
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
