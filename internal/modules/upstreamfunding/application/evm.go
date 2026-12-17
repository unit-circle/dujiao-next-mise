package application

import (
	"context"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"golang.org/x/crypto/sha3"
)

type EVMStore interface {
	WalletStore
	EVMHistory(uint) ([]d.BitgetWithdrawal, error)
	EVMBindings(uint, string) ([]d.EVMBinding, error)
	EVMBinding(uint, string, string) (d.EVMBinding, error)
	SaveEVMBindings([]d.EVMBinding) error
	RemoveEVMBinding(uint, string, string) error
	ClaimEVM(d.BitgetWithdrawal, string) error
}
type EVMExchange interface {
	WithdrawalsEnabled() bool
	AccountFingerprint() string
	EVMNetworks(context.Context, string) ([]d.EVMNetwork, error)
	EVMAvailable(context.Context, string) (string, error)
	SubmitEVM(context.Context, d.BitgetWithdrawal) (string, error)
	ExchangeReceiptReader
}
type ExchangeDeposits interface {
	VerifyDeposit(context.Context, d.EVMBinding, decimal.Decimal) error
	Deposit(context.Context, d.BitgetWithdrawal) (string, time.Time, error)
}

func (s *EVMService) SetWalletReader(r WalletReceiptReader) { s.reader = r }
func (s *EVMService) SetDeposits(r ExchangeDeposits)        { s.wallet.Deposits = r }
func (s *EVMService) isSupplier(addr string) bool {
	for _, a := range append([]string{s.policy.Address}, s.policy.ExtraAddresses...) {
		if strings.EqualFold(addr, a) {
			return true
		}
	}
	return false
}

type EVMService struct {
	Sample   BalanceSampler
	store    EVMStore
	exchange EVMExchange
	policy   d.FundingPolicy
	wallet   *BitgetService
	reader   WalletReceiptReader
}

func NewEVMService(db EVMStore, g EVMExchange, p d.FundingPolicy) *EVMService {
	return &EVMService{store: db, exchange: g, policy: p, wallet: NewBitgetService(db)}
}

type EVMView struct {
	Bindings    []d.EVMBinding       `json:"bindings"`
	Orders      []d.BitgetWithdrawal `json:"orders"`
	Active      *d.BitgetWithdrawal  `json:"active"`
	OtherActive bool                 `json:"other_active"`
}

func (s *EVMService) View() (EVMView, error) {
	var v EVMView
	conn := s.policy.ConnectionID
	active, err := s.wallet.activeBitget(conn)
	if err != nil {
		return v, err
	}
	if active.BindingID != "" {
		v.Active = &active
	} else {
		v.OtherActive = active.ID != ""
	}
	v.Bindings, err = s.store.EVMBindings(conn, s.exchange.AccountFingerprint())
	if err != nil {
		return v, err
	}
	v.Orders, err = s.store.EVMHistory(conn)
	return v, err
}

// Reject mistyped checksummed addresses before normalizing for deduplication.
func ValidEVMAddress(address string) bool {
	if !d.PolygonRecipient(address) {
		return false
	}
	original := address[2:]
	lower := strings.ToLower(original)
	if original == lower || original == strings.ToUpper(original) {
		return true
	}
	h := sha3.NewLegacyKeccak256()
	_, _ = h.Write([]byte(lower))
	digest := hex.EncodeToString(h.Sum(nil))
	for i, c := range lower {
		if c >= 'a' && c <= 'f' && (digest[i] >= '8') != (original[i] >= 'A' && original[i] <= 'F') {
			return false
		}
	}
	return true
}

func (s *EVMService) Bind(ctx context.Context, label, address, asset string, selections []d.EVMNetwork, ack, anysh bool) error {
	label = strings.TrimSpace(label)
	address = strings.TrimSpace(address)
	if !ack || (anysh && (strings.EqualFold(address, s.policy.ExchangeAddress) || strings.EqualFold(address, s.policy.BitgetAddress))) || s.isSupplier(address) || !s.exchange.WithdrawalsEnabled() || !ValidEVMAddress(address) || len(selections) == 0 || len(selections) > 64 ||
		label == "" || utf8.RuneCountInString(label) > 48 || strings.IndexFunc(label, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return errors.New("evm_binding")
	}
	address = strings.ToLower(address)
	networks, err := s.exchange.EVMNetworks(ctx, asset)
	if err != nil {
		return err
	}
	allowed := map[string]string{}
	for _, n := range networks {
		allowed[n.Chain] = n.Contract
	}
	rows := make([]d.EVMBinding, 0, len(selections))
	for _, sel := range selections {
		contract, ok := allowed[sel.Chain]
		if !ok || sel.Contract != contract || strings.EqualFold(address, contract) {
			return errors.New("evm_binding")
		}
		delete(allowed, sel.Chain)
		rows = append(rows, d.EVMBinding{ID: strings.ReplaceAll(uuid.NewString(), "-", ""), Label: label, Anysh: anysh, Address: address, Asset: asset, Chain: sel.Chain, Contract: contract, Account: s.exchange.AccountFingerprint(), ConnectionID: s.policy.ConnectionID})
	}
	return s.store.SaveEVMBindings(rows)
}
func (s *EVMService) Remove(id string) error {
	return s.store.RemoveEVMBinding(s.policy.ConnectionID, s.exchange.AccountFingerprint(), id)
}
func (s *EVMService) quote(ctx context.Context, id, amount string) (d.BitgetWithdrawal, error) {
	var row d.BitgetWithdrawal
	if s.policy.Secrets == "" || !s.exchange.WithdrawalsEnabled() {
		return row, errors.New("keys")
	}
	dest, err := s.store.EVMBinding(s.policy.ConnectionID, s.exchange.AccountFingerprint(), id)
	if err != nil || s.isSupplier(dest.Address) || !ValidEVMAddress(dest.Address) || strings.EqualFold(dest.Address, dest.Contract) {
		return row, errors.New("evm_binding")
	}
	nets, err := s.exchange.EVMNetworks(ctx, dest.Asset)
	if err != nil {
		return row, err
	}
	for _, n := range nets {
		if n.Chain != dest.Chain || n.Contract != dest.Contract {
			continue
		}
		net, e := d.ParseAmount(amount, n.Precision)
		min, e1 := decimal.NewFromString(n.Minimum)
		max, e2 := decimal.NewFromString(n.Maximum)
		fee, e3 := decimal.NewFromString(n.Fee)
		if e != nil || e1 != nil || e2 != nil || e3 != nil || fee.IsNegative() || net.LessThan(min) || net.GreaterThan(max) {
			return row, errors.New("evm_amount")
		}
		total := net.Add(fee)
		available, err := s.exchange.EVMAvailable(ctx, dest.Asset)
		if err != nil {
			return row, err
		}
		balance, err := decimal.NewFromString(available)
		if err != nil || total.GreaterThan(balance) {
			return row, errors.New("evm_balance")
		}
		toExchange := strings.EqualFold(s.policy.ExchangeAddress, dest.Address)
		if toExchange {
			if s.wallet.Deposits == nil {
				return row, errors.New("exchange_read")
			}
			if err := s.wallet.Deposits.VerifyDeposit(ctx, dest, net); err != nil {
				return row, err
			}
		}
		return d.BitgetWithdrawal{Deposit: dest.Deposit("okx", net.String()), ToExchange: toExchange, BindingID: id, ConnectionID: dest.ConnectionID, Slot: &dest.ConnectionID, Revision: s.policy.Revision,
			Asset: dest.Asset, Chain: dest.Chain, Contract: dest.Contract, Address: dest.Address, Net: net.String(), Fee: fee.String(), Total: total.String()}, nil
	}
	return row, errors.New("evm_network")
}
func (s *EVMService) Command(ctx context.Context, action, key, id, amount string) (d.BitgetWithdrawal, error) {
	var empty d.BitgetWithdrawal
	raw, err := hex.DecodeString(key)
	if err != nil || len(raw) != 16 {
		return empty, errors.New("state")
	}
	conn := s.policy.ConnectionID
	if action == "evm-preview" {
		active, err := s.wallet.activeBitget(conn)
		if err != nil {
			return empty, err
		}
		if active.ID != "" {
			return empty, errors.New("evm_active")
		}
		row, err := s.quote(ctx, id, amount)
		if err != nil {
			return empty, err
		}
		row.ID, row.ClientID, row.State, row.Expires = key, "E"+base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw), "ready", time.Now().UTC().Add(5*time.Minute)
		if err = s.store.ReserveBitget(&row); err != nil {
			return empty, err
		}
		return row, nil
	}
	row, err := s.wallet.bitgetOrder(conn, key)
	if err != nil || row.BindingID == "" {
		return empty, errors.New("state")
	}
	switch action {
	case "evm-cancel":
		return s.wallet.Cancel(conn, key)
	case "evm-lookup":
		return s.wallet.CheckReceipt(ctx, conn, s.exchange, s.reader, key)
	case "evm-confirm":
		if row.State != "ready" {
			return row, nil
		}
		if !time.Now().Before(row.Expires) {
			return s.wallet.moveBitget(row, "expired", "")
		}
		if row.Revision != s.policy.Revision {
			return s.wallet.moveBitget(row, "blocked", "settings_changed")
		}
		latest, err := s.quote(ctx, row.BindingID, row.Net)
		if err != nil {
			return empty, err
		}
		if latest.ToExchange != row.ToExchange || latest.Address != row.Address || latest.Chain != row.Chain || latest.Asset != row.Asset || latest.Contract != row.Contract || latest.Net != row.Net || latest.Fee != row.Fee || latest.Total != row.Total {
			return s.wallet.moveBitget(row, "blocked", "quote_changed")
		}
		row.Deposit = s.Sample.capture(ctx, latest.Deposit, row.ID)
		if err = s.store.ClaimEVM(row, s.exchange.AccountFingerprint()); err != nil {
			return empty, err
		}
		row.State = "submitting"
		wdID, err := s.exchange.SubmitEVM(ctx, row)
		return s.wallet.recordSubmission(row, wdID, err)
	}
	return empty, errors.New("state")
}
