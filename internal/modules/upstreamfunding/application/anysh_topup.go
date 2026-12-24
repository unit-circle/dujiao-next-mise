package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/dujiao-next/internal/platform/cardapi"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type AnyshTopupAPI interface {
	DepositConfig(context.Context) (*cardapi.DepositConfig, error)
	CreateDeposit(context.Context, string, cardapi.DepositRequest) (*cardapi.DepositOrder, error)
	GetDeposit(context.Context, string) (*cardapi.DepositOrder, error)
	CancelDeposit(context.Context, string, string) (*cardapi.DepositOrder, error)
}
type AnyshTopupStore interface {
	AnyshTopups(uint) ([]d.AnyshTopup, error)
	AnyshTopup(uint, string) (d.AnyshTopup, error)
	ActiveAnyshTopup(uint) (d.AnyshTopup, error)
	SaveAnyshTopup(d.FundingPolicy, *d.AnyshTopup, uint, bool) error
}
type AnyshTopupService struct {
	DB      AnyshTopupStore
	API     AnyshTopupAPI
	Binance BinanceAPI
	Policy  d.FundingPolicy
	Wallet  string
}
type AnyshTopupInput struct {
	ID           string `json:"id"`
	Amount       string `json:"amount"`
	Network      string `json:"network"`
	Suffix       string `json:"suffix"`
	Acknowledged bool   `json:"acknowledged"`
}
type AnyshTopupView struct {
	d.AnyshTopup
	Invoice cardapi.DepositOrder `json:"invoice"`
}

func topupView(row d.AnyshTopup) AnyshTopupView {
	v := AnyshTopupView{AnyshTopup: row}
	_ = json.Unmarshal([]byte(row.InvoiceJSON), &v.Invoice)
	return v
}
func topupError(code string) error { return errors.New("anysh_topup_" + code) }
func topupAPIError(err error) error {
	var e *cardapi.APIError
	if errors.As(err, &e) && (e.HTTPStatus == 401 || e.HTTPStatus == 403) {
		return topupError("permission")
	}
	return topupError("read")
}
func (s AnyshTopupService) List() ([]AnyshTopupView, error) {
	rows, e := s.DB.AnyshTopups(s.Policy.ConnectionID)
	out := make([]AnyshTopupView, 0, len(rows))
	for _, r := range rows {
		out = append(out, topupView(r))
	}
	return out, e
}
func (s AnyshTopupService) Config(ctx context.Context) (*cardapi.DepositConfig, error) {
	c, e := s.API.DepositConfig(ctx)
	if e != nil {
		return nil, topupAPIError(e)
	}
	return c, nil
}
func (s AnyshTopupService) save(row *d.AnyshTopup, guard bool) error {
	return s.DB.SaveAnyshTopup(s.Policy, row, row.Version, guard)
}
func (s AnyshTopupService) failure(row *d.AnyshTopup, err error) error {
	row.Issue = err.Error()
	row.NextCheck = time.Now().UTC().Add(time.Minute)
	if e := s.save(row, false); e != nil {
		return e
	}
	return err
}
func (s AnyshTopupService) owned(row d.AnyshTopup) bool {
	return row.Account == s.Binance.Account() && row.Wallet == s.Wallet
}
func putInvoice(row *d.AnyshTopup, invoice *cardapi.DepositOrder) {
	b, _ := json.Marshal(invoice)
	row.InvoiceJSON = string(b)
}
func validInvoice(i *cardapi.DepositOrder) bool {
	if i == nil || i.ID == "" || i.OrderNo == "" || i.ServerTime.IsZero() || i.Expires.IsZero() {
		return false
	}
	_, e := uuid.Parse(i.ID)
	if e != nil {
		return false
	}
	switch i.Status {
	case "AWAITING_PAYMENT", "PAYMENT_CONFIRMED", "CREDITED", "EXPIRED", "CANCELLED", "REVIEW", "FAILED":
		return true
	}
	return false
}
func (s AnyshTopupService) Create(ctx context.Context, in AnyshTopupInput, admin uint) (AnyshTopupView, error) {
	row, e := s.DB.ActiveAnyshTopup(s.Policy.ConnectionID)
	if e != nil {
		return topupView(row), e
	}
	if row.ID != "" {
		if !s.owned(row) || row.AdminID != admin {
			return topupView(row), topupError("state")
		}
		if row.State != "creating" {
			return topupView(row), nil
		}
		// Explicit retry only; the request and idempotency key are loaded from storage.
		return s.createRemote(ctx, row)
	}
	amount, e := d.ParseAmount(in.Amount, 2)
	if admin == 0 || e != nil || !amount.GreaterThan(decimal.RequireFromString("0.01")) || in.Network != "BEP20" {
		return topupView(row), topupError("amount")
	}
	cfg, e := s.Config(ctx)
	if e != nil {
		return topupView(row), e
	}
	min, e := d.ParseAmount(cfg.Minimum, 18)
	if e != nil || amount.LessThan(min) {
		return topupView(row), topupError("amount")
	}
	found := false
	for _, n := range cfg.Networks {
		if n.Network == in.Network && n.Asset == "USDT" {
			found = true
		}
	}
	if !found {
		return topupView(row), topupError("network")
	}
	conn := s.Policy.ConnectionID
	wallet := s.Wallet
	row = d.AnyshTopup{ID: strings.ReplaceAll(uuid.NewString(), "-", ""), ConnectionID: conn, Slot: &conn, WalletSlot: &wallet, AdminID: admin, Account: s.Binance.Account(), Wallet: wallet, Requested: amount.StringFixed(2), Network: in.Network, State: "creating", NextCheck: time.Now().UTC().Add(time.Minute)}
	// Creating another order closes the website's unpaid order. Adopt it instead.
	if cfg.Current != nil {
		if !validInvoice(cfg.Current) || cfg.Current.Network != "BEP20" || cfg.Current.Status != "AWAITING_PAYMENT" {
			return topupView(row), topupError("current")
		}
		row.Requested = cfg.Current.Requested
		row.State = "awaiting_payment"
		putInvoice(&row, cfg.Current)
	}
	if e = s.save(&row, true); e != nil {
		return topupView(row), e
	}
	if row.InvoiceJSON != "" {
		return topupView(row), nil
	}
	return s.createRemote(ctx, row)
}
func (s AnyshTopupService) createRemote(ctx context.Context, row d.AnyshTopup) (AnyshTopupView, error) {
	i, e := s.API.CreateDeposit(ctx, "anysh-deposit-"+row.ID, cardapi.DepositRequest{Amount: row.Requested, Network: row.Network})
	if e != nil {
		var rejected *cardapi.APIError
		if errors.As(e, &rejected) && (rejected.HTTPStatus == 401 || rejected.HTTPStatus == 403) {
			// Explicit auth rejection cannot create an order; allow credential repair.
			row.State, row.Slot, row.WalletSlot = "closed", nil, nil
		}
		return topupView(row), s.failure(&row, topupAPIError(e))
	}
	if !validInvoice(i) || i.Network != row.Network || !equalMoney(i.Requested, row.Requested) {
		return topupView(row), s.failure(&row, topupError("changed"))
	}
	putInvoice(&row, i)
	row.State = "awaiting_payment"
	row.Issue = ""
	return topupView(row), s.save(&row, false)
}
func equalMoney(a, b string) bool {
	x, e := decimal.NewFromString(a)
	y, f := decimal.NewFromString(b)
	return e == nil && f == nil && x.Equal(y)
}
func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
func (s AnyshTopupService) invoice(ctx context.Context, row d.AnyshTopup) (*cardapi.DepositOrder, error) {
	old := topupView(row).Invoice
	if old.ID == "" {
		return nil, topupError("state")
	}
	i, e := s.API.GetDeposit(ctx, old.ID)
	if e != nil {
		return nil, topupAPIError(e)
	}
	if !validInvoice(i) || i.ID != old.ID || i.Network != row.Network || !equalMoney(i.Requested, row.Requested) || i.OrderNo != old.OrderNo {
		return nil, topupError("changed")
	}
	// Never follow an invoice to a different recipient or exact amount.
	if i.Status == "AWAITING_PAYMENT" && (str(i.Address) != str(old.Address) || str(i.Expected) != str(old.Expected)) {
		return nil, topupError("changed")
	}
	return i, nil
}
func (s AnyshTopupService) quote(ctx context.Context, row d.AnyshTopup, i *cardapi.DepositOrder) (d.BinanceOrder, time.Time, error) {
	var empty d.BinanceOrder
	if i.Status != "AWAITING_PAYMENT" || i.Network != "BEP20" || i.Expires.Sub(i.ServerTime) < 2*time.Minute {
		return empty, time.Time{}, topupError("expired")
	}
	if !d.PolygonRecipient(str(i.Address)) || strings.EqualFold(str(i.Address), d.BSCUSDT) {
		return empty, time.Time{}, topupError("changed")
	}
	net, e := d.ParseAmount(str(i.Expected), 18)
	if e != nil {
		return empty, time.Time{}, topupError("amount")
	}
	nets, bal, e := s.Binance.Networks(ctx, "USDT")
	if e != nil {
		return empty, time.Time{}, e
	}
	var route d.BinanceNetwork
	for _, n := range nets {
		if n.Chain == "BSC" {
			if route.Chain != "" || !strings.EqualFold(n.Contract, d.BSCUSDT) {
				return empty, time.Time{}, topupError("network")
			}
			route = n
		}
	}
	if route.Chain == "" {
		return empty, time.Time{}, topupError("network")
	}
	fee, e1 := decimal.NewFromString(route.Fee)
	min, e2 := decimal.NewFromString(route.Minimum)
	max, e3 := decimal.NewFromString(route.Maximum)
	step, e4 := decimal.NewFromString(route.Step)
	free, e5 := decimal.NewFromString(bal)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || fee.IsNegative() || step.IsNegative() {
		return empty, time.Time{}, topupError("read")
	}
	total := net.Add(fee)
	if total.LessThan(min) || total.GreaterThan(max) || total.GreaterThan(free) || step.IsPositive() && !total.Mod(step).IsZero() {
		return empty, time.Time{}, topupError("amount")
	}
	if e = s.Binance.Allowed(ctx, d.EVMBinding{Asset: "USDT", Chain: "BSC", Address: str(i.Address)}); e != nil {
		return empty, time.Time{}, e
	}
	expires := time.Now().UTC().Add(i.Expires.Sub(i.ServerTime) - time.Minute)
	if short := time.Now().UTC().Add(5 * time.Minute); short.Before(expires) {
		expires = short
	}
	return d.BinanceOrder{ID: row.ID, Account: row.Account, Asset: "USDT", Chain: "BSC", Address: str(i.Address), Contract: d.BSCUSDT, Amount: total.String(), Fee: fee.String(), State: "submitting", CreatedAt: row.CreatedAt, RemoteID: row.RemoteID}, expires, nil
}
func (s AnyshTopupService) Command(ctx context.Context, action string, in AnyshTopupInput, admin uint) (AnyshTopupView, error) {
	if admin == 0 {
		return AnyshTopupView{}, topupError("state")
	}
	if action == "create" {
		return s.Create(ctx, in, admin)
	}
	row, e := s.DB.AnyshTopup(s.Policy.ConnectionID, in.ID)
	if e != nil {
		return topupView(row), e
	}
	if !s.owned(row) {
		return topupView(row), topupError("changed")
	}
	if action == "check" {
		return s.Check(ctx, row)
	}
	if row.AdminID != admin || row.Slot == nil {
		return topupView(row), topupError("state")
	}
	if action == "cancel" {
		return s.cancel(ctx, row)
	}
	if row.WithdrawalState != "" || (row.State != "awaiting_payment" && row.State != "ready") {
		return topupView(row), topupError("state")
	}
	i, e := s.invoice(ctx, row)
	if e != nil {
		return topupView(row), s.failure(&row, e)
	}
	quote, expires, e := s.quote(ctx, row, i)
	if e != nil {
		return topupView(row), s.failure(&row, e)
	}
	switch action {
	case "preview":
		row.Fee = quote.Fee
		row.Total = quote.Amount
		row.QuoteExpires = expires
		row.State = "ready"
		row.Issue = ""
		return topupView(row), s.save(&row, true)
	case "confirm":
		if row.State != "ready" || !row.QuoteExpires.After(time.Now()) || !in.Acknowledged || len(in.Suffix) != 6 || !strings.EqualFold(in.Suffix, quote.Address[len(quote.Address)-6:]) {
			return topupView(row), topupError("state")
		}
		if quote.Amount != row.Total || quote.Fee != row.Fee {
			return topupView(row), s.failure(&row, topupError("changed"))
		}
		row.State = "submitting"
		row.WithdrawalState = "submitting"
		row.Issue = ""
		row.NextCheck = time.Now().UTC().Add(30 * time.Second)
		if e = s.save(&row, true); e != nil {
			return topupView(row), e
		}
		// After this boundary no code path resends the withdrawal, even on timeout.
		row.RemoteID, e = s.Binance.Submit(ctx, quote)
		var rejection *d.BinanceRejection
		if errors.As(e, &rejection) {
			row.State = "rejected"
			row.WithdrawalState = "rejected"
			return topupView(row), s.failure(&row, topupError("rejected"))
		}
		if e != nil || row.RemoteID == "" {
			return topupView(row), s.failure(&row, topupError("unknown"))
		}
		row.State = "sent"
		row.WithdrawalState = "sent"
		return topupView(row), s.save(&row, false)
	}
	return topupView(row), topupError("state")
}
func (s AnyshTopupService) cancel(ctx context.Context, row d.AnyshTopup) (AnyshTopupView, error) {
	if row.WithdrawalState != "" && row.WithdrawalState != "rejected" || row.InvoiceJSON == "" {
		return topupView(row), topupError("state")
	}
	row.State = "cancelling"
	if e := s.save(&row, true); e != nil {
		return topupView(row), e
	}
	i, e := s.API.CancelDeposit(ctx, topupView(row).Invoice.ID, "anysh-cancel-"+row.ID)
	if e != nil {
		return topupView(row), s.failure(&row, topupAPIError(e))
	}
	if !validInvoice(i) || i.ID != topupView(row).Invoice.ID {
		return topupView(row), s.failure(&row, topupError("changed"))
	}
	return s.Check(ctx, row)
}

// Check performs GETs only. It never creates, cancels or pays an order.
func (s AnyshTopupService) Check(ctx context.Context, row d.AnyshTopup) (AnyshTopupView, error) {
	if !s.owned(row) {
		return topupView(row), topupError("changed")
	}
	i, e := s.invoice(ctx, row)
	if e != nil {
		return topupView(row), s.failure(&row, e)
	}
	old := topupView(row).Invoice
	row.Issue = ""
	row.NextCheck = time.Now().UTC().Add(30 * time.Second)
	if row.WithdrawalState == "submitting" || row.WithdrawalState == "sent" {
		bn, err := s.Binance.Lookup(ctx, d.BinanceOrder{ID: row.ID, Account: row.Account, Asset: "USDT", Chain: "BSC", Address: str(old.Address), Amount: row.Total, Fee: row.Fee, RemoteID: row.RemoteID, State: row.WithdrawalState, CreatedAt: row.CreatedAt})
		if err != nil {
			row.Issue = "anysh_topup_unknown"
		} else {
			row.WithdrawalState = bn.State
			row.RemoteID = bn.RemoteID
			row.TxID = bn.TxID
			row.Net = bn.Net
			row.ActualFee = bn.ActualFee
		}
	}
	unresolved := row.WithdrawalState != "" && row.WithdrawalState != "completed" && row.WithdrawalState != "rejected"
	switch i.Status {
	case "CREDITED":
		_, err := d.ParseAmount(str(i.Credited), 18)
		if err != nil || unresolved {
			row.State = "reconciling"
		} else if row.WithdrawalState == "completed" && (row.TxID == "" || !strings.EqualFold(row.TxID, str(i.TxID))) {
			row.State = "review"
			row.Issue = "anysh_topup_changed"
		} else {
			row.State = "credited"
			row.Slot = nil
			row.WalletSlot = nil
		}
	case "CANCELLED", "EXPIRED", "FAILED":
		row.State = "closed"
		if unresolved || row.WithdrawalState == "completed" {
			row.State = "review"
		} else {
			row.Slot = nil
			row.WalletSlot = nil
		}
	case "REVIEW":
		row.State = "review"
	case "PAYMENT_CONFIRMED":
		row.State = "confirming"
	case "AWAITING_PAYMENT":
		if row.WithdrawalState == "completed" {
			row.State = "sent"
		}
	}
	// Keep the original payment coordinates even when the provider hides expired ones.
	if i.Address == nil {
		i.Address = old.Address
	}
	if i.Expected == nil {
		i.Expected = old.Expected
	}
	putInvoice(&row, i)
	return topupView(row), s.save(&row, false)
}
