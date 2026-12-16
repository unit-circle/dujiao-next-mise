package application

import (
	"context"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/shopspring/decimal"
)

type WalletStore interface {
	ActiveBitget(uint) (d.BitgetWithdrawal, error)
	BitgetHistory(uint) ([]d.BitgetWithdrawal, error)
	BitgetByID(uint, string) (d.BitgetWithdrawal, error)
	ReserveBitget(*d.BitgetWithdrawal) error
	ClaimBitget(d.BitgetWithdrawal) error
	MoveBitget(d.BitgetWithdrawal, string) error
	ClaimBitgetCheck(d.BitgetWithdrawal, time.Time) (bool, error)
	FinishBitgetCheck(d.BitgetWithdrawal, string) error
}

type WalletExchange interface {
	WithdrawalsEnabled() bool
	PolygonQuote(context.Context, decimal.Decimal) (string, decimal.Decimal, error)
	AvailableUSDT(context.Context) (string, error)
	SubmitWithdrawal(context.Context, string, string, string, string) (string, error)
	WithdrawalReceipt(context.Context, string) (*d.WithdrawalReceipt, error)
}

type BitgetService struct {
	db       WalletStore
	Deposits ExchangeDeposits
}

func NewBitgetService(db WalletStore) *BitgetService {
	return &BitgetService{db: db}
}

type BitgetView struct {
	EVMActive bool                 `json:"evm_active,omitempty"`
	Active    *d.BitgetWithdrawal  `json:"active"`
	Orders    []d.BitgetWithdrawal `json:"orders"`
}

func (s *BitgetService) View(conn uint) (BitgetView, error) {
	var result BitgetView
	active, err := s.activeBitget(conn)
	if err != nil {
		return result, err
	}
	result.EVMActive = active.BindingID != ""
	if active.ID != "" && active.BindingID == "" {
		result.Active = &active
	}
	result.Orders, err = s.db.BitgetHistory(conn)
	return result, err
}

func (s *BitgetService) activeBitget(conn uint) (d.BitgetWithdrawal, error) {
	row, err := s.db.ActiveBitget(conn)
	if err != nil || row.State != "ready" || time.Now().Before(row.Expires) {
		return row, err
	}
	if _, err = s.moveBitget(row, "expired", ""); err != nil {
		return row, err
	}
	return s.db.ActiveBitget(conn)
}

func (s *BitgetService) moveBitget(row d.BitgetWithdrawal, state, issue string) (d.BitgetWithdrawal, error) {
	previous := row.State
	row.State, row.Issue = state, issue
	switch state {
	case "completed", "failed", "cancelled", "expired":
		row.Slot = nil
	}
	err := s.db.MoveBitget(row, previous)
	if errors.Is(err, d.ErrFundingConflict) {
		// Another confirm or receipt lookup advanced this same row first.
		return s.db.BitgetByID(row.ConnectionID, row.ID)
	}
	return row, err
}

func (s *BitgetService) Preview(ctx context.Context, p d.FundingPolicy, g WalletExchange, key, amount string) (d.BitgetWithdrawal, error) {
	var row d.BitgetWithdrawal
	rawID, err := hex.DecodeString(key)
	if err != nil || len(rawID) != 16 {
		return row, errors.New("state")
	}
	net, err := d.ParseAmount(amount, 6)
	if err != nil {
		return row, err
	}
	if !d.PolygonRecipient(p.BitgetAddress) {
		return row, errors.New("wallet_address")
	}
	if p.Secrets == "" {
		return row, errors.New("keys")
	}
	if !g.WithdrawalsEnabled() {
		return row, errors.New("setup")
	}
	active, err := s.activeBitget(p.ConnectionID)
	if err != nil {
		return row, err
	}
	existing, err := s.db.BitgetByID(p.ConnectionID, key)
	if err != nil || existing.ID != "" {
		return matchBitgetPreview(existing, net, p.BitgetAddress, err)
	}
	if active.ID != "" {
		return row, errors.New("active")
	}
	chain, fee, err := g.PolygonQuote(ctx, net)
	if err != nil {
		return row, err
	}
	total := net.Add(fee)
	shortage, err := bitgetShortage(ctx, g, total)
	if err != nil {
		return row, err
	}
	if shortage.IsPositive() {
		return row, errors.New("bitget_insufficient")
	}
	// Supplier withdrawals use hex UUIDs; W + base32 is disjoint and preserves all 128 bits.
	clientID := "W" + base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(rawID)
	row = d.BitgetWithdrawal{
		ID: key, ConnectionID: p.ConnectionID, Slot: &p.ConnectionID, Revision: p.Revision,
		State: "ready", Net: net.String(), Fee: fee.String(), Total: total.String(),
		Chain: chain, Address: p.BitgetAddress, ClientID: clientID,
		Expires: time.Now().UTC().Add(10 * time.Minute),
	}
	err = s.db.ReserveBitget(&row)
	if errors.Is(err, d.ErrFundingConflict) {
		existing, err = s.db.BitgetByID(p.ConnectionID, key)
		if err != nil || existing.ID != "" {
			return matchBitgetPreview(existing, net, p.BitgetAddress, err)
		}
		return d.BitgetWithdrawal{}, errors.New("active")
	}
	return row, err
}

func matchBitgetPreview(row d.BitgetWithdrawal, net decimal.Decimal, address string, err error) (d.BitgetWithdrawal, error) {
	if err == nil && (row.BindingID != "" || row.Net != net.String() || !strings.EqualFold(row.Address, address)) {
		return d.BitgetWithdrawal{}, errors.New("state")
	}
	return row, err
}

func bitgetShortage(ctx context.Context, g WalletExchange, total decimal.Decimal) (decimal.Decimal, error) {
	available, err := g.AvailableUSDT(ctx)
	if err != nil {
		return decimal.Zero, err
	}
	balance, err := decimal.NewFromString(available)
	return total.Sub(balance), err
}

func (s *BitgetService) bitgetOrder(conn uint, id string) (d.BitgetWithdrawal, error) {
	row, err := s.db.BitgetByID(conn, id)
	if err == nil && row.ID == "" {
		err = errors.New("state")
	}
	return row, err
}

func (s *BitgetService) Confirm(ctx context.Context, p d.FundingPolicy, g WalletExchange, key string) (d.BitgetWithdrawal, error) {
	row, err := s.bitgetOrder(p.ConnectionID, key)
	if row.BindingID != "" {
		return d.BitgetWithdrawal{}, errors.New("state")
	}
	if err != nil || row.State != "ready" {
		return row, err
	}
	if !time.Now().Before(row.Expires) {
		return s.moveBitget(row, "expired", "")
	}
	if !g.WithdrawalsEnabled() || p.Revision != row.Revision || !strings.EqualFold(p.BitgetAddress, row.Address) {
		return s.moveBitget(row, "blocked", "settings_changed")
	}
	net, err := d.ParseAmount(row.Net, 6)
	if err != nil {
		return row, err
	}
	chain, fee, err := g.PolygonQuote(ctx, net)
	if err != nil {
		if err.Error() == "network_limits" {
			return s.moveBitget(row, "blocked", "network_limits")
		}
		return row, err
	}
	total := net.Add(fee)
	if row.Chain != chain || row.Fee != fee.String() || row.Total != total.String() {
		return s.moveBitget(row, "blocked", "quote_changed")
	}
	shortage, err := bitgetShortage(ctx, g, total)
	if err != nil {
		return row, err
	}
	if shortage.IsPositive() {
		return s.moveBitget(row, "blocked", "short:"+shortage.String())
	}
	if err = s.db.ClaimBitget(row); err != nil {
		if errors.Is(err, d.ErrFundingConflict) {
			latest, readErr := s.bitgetOrder(p.ConnectionID, key)
			if readErr != nil || latest.State != "ready" {
				return latest, readErr
			}
			if !time.Now().Before(latest.Expires) {
				return s.moveBitget(latest, "expired", "")
			}
			return s.moveBitget(latest, "blocked", "settings_changed")
		}
		return row, err
	}
	row.State = "submitting"
	wdID, err := g.SubmitWithdrawal(ctx, row.ClientID, row.Address, row.Chain, row.Net)
	return s.recordSubmission(row, wdID, err)
}

func (s *BitgetService) recordSubmission(row d.BitgetWithdrawal, wdID string, err error) (d.BitgetWithdrawal, error) {
	if err != nil {
		issue, definitive := "wd:response", false
		var failure interface{ WithdrawalFailure() (string, bool) }
		if errors.As(err, &failure) {
			issue, definitive = failure.WithdrawalFailure()
		}
		if definitive {
			return s.moveBitget(row, "blocked", issue)
		}
		return s.moveBitget(row, "submitting", issue)
	}
	row.WithdrawalID = wdID
	return s.moveBitget(row, "sent", "")
}

func (s *BitgetService) Cancel(conn uint, key string) (d.BitgetWithdrawal, error) {
	row, err := s.bitgetOrder(conn, key)
	if err != nil || row.State == "cancelled" {
		return row, err
	}
	if row.State != "ready" && row.State != "blocked" {
		return row, errors.New("state")
	}
	return s.moveBitget(row, "cancelled", "")
}

func (s *BitgetService) Lookup(ctx context.Context, p d.FundingPolicy, g WalletExchange, key string) (d.BitgetWithdrawal, error) {
	return s.CheckReceipt(ctx, p.ConnectionID, g, nil, key)
}
