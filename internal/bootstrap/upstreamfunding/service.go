package upstreamfunding

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/crypto"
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
	AutoLimit                  string `json:"auto_limit"`
	Enabled                    bool
	Revision                   uint
}

func number(v string, precision int32) (decimal.Decimal, error) {
	if len(v) == 0 || len(v) > 20 || strings.Trim(v, "0123456789.") != "" {
		return decimal.Zero, errors.New("amount")
	}
	n, e := decimal.NewFromString(v)
	if e != nil || !n.IsPositive() || !n.Equal(n.Round(precision)) || n.GreaterThan(decimal.NewFromInt(999999999)) {
		return decimal.Zero, errors.New("amount")
	}
	return n, nil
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
		active, err := s.db.ActiveFunding(id)
		if err != nil {
			return err
		}
		if active.State == "submitting" || active.State == "sent" {
			return errors.New("active")
		}
		if in.Key == "" || in.Secret == "" || in.Passphrase == "" {
			return errors.New("keys")
		}
		g.Keys = in.Credentials
		if _, e = g.AvailableUSDT(ctx); e != nil {
			return errors.New("keys")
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
	if in.Address != "" && !gw.AddressPattern.MatchString(in.Address) {
		return errors.New("address")
	}
	if in.Enabled {
		lo, e1 := number(in.Threshold, 2)
		hi, e2 := number(in.Target, 2)
		_, e3 := number(in.AutoLimit, 6)
		if e1 != nil || e2 != nil || e3 != nil || !hi.GreaterThan(lo) || in.Address == "" || p.Secrets == "" {
			return errors.New("settings")
		}
	}
	p.SupplierKeyHash = g.SupplierKeyHash()
	p.Enabled = in.Enabled
	p.Address = in.Address
	p.Threshold = in.Threshold
	p.Target = in.Target
	p.AutoLimit = in.AutoLimit
	return s.db.SaveFundingPolicy(p)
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
		return row, s.block(&row, "network_limits")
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
		return e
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
	var out []struct{ WdID, ClientID string }
	e = g.OKX(ctx, "/api/v5/asset/withdrawal", map[string]string{"ccy": "USDT", "dest": "4", "amt": row.Net, "chain": row.Chain, "toAddr": row.Address, "clientId": row.ID}, &out)
	if e != nil {
		if e.Error() == "withdrawal_denied" {
			return s.block(&row, "okx_rejected")
		}
		return e
	}
	if len(out) != 1 || out[0].WdID == "" || out[0].ClientID != row.ID {
		return errors.New("uncertain")
	}
	row.WithdrawalID = out[0].WdID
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
		credited, e := g.Credited(ctx, row.SupplierID)
		if e != nil {
			return e
		}
		prev := row.State
		if credited {
			row.Slot = nil
			row.State = "credited"
			return s.db.MoveFunding(row, prev)
		}
		var history []struct{ WdID, ClientID, State string }
		if e = g.OKX(ctx, "/api/v5/asset/withdrawal-history?clientId="+row.ID, nil, &history); e != nil {
			return e
		}
		for _, w := range history {
			if w.ClientID == row.ID && w.WdID != "" {
				row.WithdrawalID = w.WdID
				switch w.State {
				case "-1", "-2":
					row.State = "failed"
					row.Slot = nil
				default:
					row.State = "sent"
				}
				if row.State != prev {
					return s.db.MoveFunding(row, prev)
				}
				break
			}
		}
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
