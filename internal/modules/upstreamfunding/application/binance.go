package application

import (
	"context"
	"errors"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type BinanceStore interface {
	BinanceOrders(uint, string) ([]d.BinanceOrder, error)
	EVMBinding(uint, string, string) (d.EVMBinding, error)
	LockBinance(d.FundingPolicy, d.BinanceOrder) error
	MoveBinance(d.BinanceOrder, string) error
	BinanceByID(uint, string, string) (d.BinanceOrder, error)
	SaveBinanceCheck(d.BinanceOrder, string) error
}
type BinanceAPI interface {
	Account() string
	Networks(context.Context, string) ([]d.BinanceNetwork, string, error)
	Allowed(context.Context, d.EVMBinding) error
	Submit(context.Context, d.BinanceOrder) (string, error)
	Lookup(context.Context, d.BinanceOrder) (d.BinanceOrder, error)
}
type BinanceService struct {
	Sample   BalanceSampler
	DB       BinanceStore
	API      BinanceAPI
	Policy   d.FundingPolicy
	Deposits ExchangeDeposits
	Reader   WalletReceiptReader
}
type BinanceInput struct {
	ID, Binding, Amount, Suffix string
	Acknowledged                bool
}

func ValidBookEntry(label, addr string, p d.FundingPolicy) bool {
	if !ValidEVMAddress(addr) || label == "" || utf8.RuneCountInString(label) > 48 || strings.IndexFunc(label, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return false
	}
	for _, a := range append([]string{p.Address}, p.ExtraAddresses...) {
		if strings.EqualFold(addr, a) {
			return false
		}
	}
	return true
}

// SupplierQuote only prices a validated cashier invoice. The supplier must
// receive the exact invoice amount after the network fee, without rounding.
func (s BinanceService) SupplierQuote(ctx context.Context, row d.FundingOrder) (d.FundingOrder, error) {
	net, err := d.ParseAmount(row.Net, 6)
	if err != nil || row.Chain != d.BinanceSupplierChain || strings.EqualFold(row.Address, d.BSCUSDT) || row.Automatic || row.Source != "binance" || !d.PolygonRecipient(row.Address) {
		return row, errors.New("bn_changed")
	}
	routes, balance, err := s.API.Networks(ctx, "USDT")
	if err != nil {
		return row, err
	}
	var route d.BinanceNetwork
	for _, n := range routes {
		if n.Chain != "BSC" {
			continue
		}
		if route.Chain != "" || !strings.EqualFold(n.Contract, d.BSCUSDT) {
			return row, errors.New("evm_network")
		}
		route = n
	}
	if route.Chain == "" {
		return row, errors.New("evm_network")
	}
	min, e1 := decimal.NewFromString(route.Minimum)
	max, e2 := decimal.NewFromString(route.Maximum)
	step, e3 := decimal.NewFromString(route.Step)
	fee, e4 := decimal.NewFromString(route.Fee)
	free, e5 := decimal.NewFromString(balance)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || step.IsNegative() || fee.IsNegative() {
		return row, errors.New("bn_read")
	}
	total := net.Add(fee)
	if total.LessThan(min) || total.GreaterThan(max) || total.GreaterThan(free) || step.IsPositive() && !total.Mod(step).IsZero() {
		return row, errors.New("bn_amount")
	}
	if err = s.API.Allowed(ctx, d.EVMBinding{Asset: "USDT", Chain: route.Chain, Address: row.Address}); err != nil {
		return row, err
	}
	row.BinanceChain, row.Fee, row.Total = route.Chain, fee.String(), total.String()
	return row, nil
}

func (s BinanceService) quote(ctx context.Context, id, amount string, admin uint) (d.BinanceOrder, error) {
	var row d.BinanceOrder
	conn, account := s.Policy.ConnectionID, s.API.Account()
	b, e := s.DB.EVMBinding(conn, account, id)
	if e != nil || !ValidBookEntry(b.Label, b.Address, s.Policy) || strings.EqualFold(b.Address, b.Contract) {
		return row, errors.New("bn_changed")
	}
	n, e := d.ParseAmount(amount, 18)
	if e != nil {
		return row, errors.New("bn_amount")
	}
	nets, bal, e := s.API.Networks(ctx, b.Asset)
	if e != nil {
		return row, e
	}
	for _, route := range nets {
		if route.Chain != b.Chain || route.Contract != b.Contract {
			continue
		}
		min, e1 := decimal.NewFromString(route.Minimum)
		max, e2 := decimal.NewFromString(route.Maximum)
		fee, e3 := decimal.NewFromString(route.Fee)
		step, e4 := decimal.NewFromString(route.Step)
		free, e5 := decimal.NewFromString(bal)
		// Manual withdrawals submit the gross amount. The network fee comes out of n.
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || fee.IsNegative() || n.LessThan(min) || n.GreaterThan(max) || n.LessThanOrEqual(fee) || step.IsPositive() && !n.Mod(step).IsZero() || n.GreaterThan(free) {
			return row, errors.New("bn_amount")
		}
		if e = s.API.Allowed(ctx, b); e != nil {
			return row, e
		}
		return d.BinanceOrder{Deposit: b.Deposit("binance", n.String()), ToExchange: strings.EqualFold(s.Policy.ExchangeAddress, b.Address), ConnectionID: conn, Slot: &conn, AdminID: admin, Account: account, Binding: id, Address: b.Address, Label: b.Label, Chain: b.Chain, Asset: b.Asset, Contract: b.Contract, Amount: n.String(), Fee: fee.String()}, nil
	}
	return row, errors.New("bn_changed")
}
func (s BinanceService) Command(ctx context.Context, action string, in BinanceInput, admin uint) (any, error) {
	stale := errors.New("bn_state")
	if admin == 0 {
		return nil, stale
	}
	if action == "bn-lookup" {
		return s.Check(ctx, in.ID)
	}
	rows, e := s.DB.BinanceOrders(s.Policy.ConnectionID, s.API.Account())
	if e != nil {
		return nil, e
	}
	if action == "bn-view" {
		return rows, nil
	}
	var row d.BinanceOrder
	for _, v := range rows {
		if v.Slot != nil {
			row = v
			break
		}
	}
	if action == "bn-preview" {
		if row.ID != "" {
			return nil, stale
		}
		row, e = s.quote(ctx, in.Binding, in.Amount, admin)
		if e != nil {
			return nil, e
		}
		row.ID = strings.ReplaceAll(uuid.NewString(), "-", "")
		row.State = "ready"
		row.Expires = time.Now().UTC().Add(5 * time.Minute)
		return row, s.DB.LockBinance(s.Policy, row)
	}
	if in.ID == "" || row.ID != in.ID {
		return nil, stale
	}
	from := row.State
	switch action {
	case "bn-cancel":
		if from != "ready" || admin != row.AdminID {
			return nil, stale
		}
		row.Slot = nil
		row.State = "cancelled"
	case "bn-confirm":
		if from != "ready" || admin != row.AdminID || !in.Acknowledged || len(row.Address) != 42 || len(in.Suffix) != 6 || !strings.EqualFold(in.Suffix, row.Address[36:]) {
			return nil, stale
		}
		fresh, e := s.quote(ctx, row.Binding, row.Amount, admin)
		if e != nil {
			return nil, e
		}
		if fresh.ToExchange != row.ToExchange || fresh.Address != row.Address || fresh.Chain != row.Chain || fresh.Asset != row.Asset || fresh.Contract != row.Contract || fresh.Fee != row.Fee || fresh.Amount != row.Amount {
			return nil, errors.New("bn_changed")
		}
		row.State = "submitting"
		row.Deposit = s.Sample.capture(ctx, fresh.Deposit, row.ID)
		if e = s.DB.LockBinance(s.Policy, row); e != nil {
			return nil, e
		}
		// From here only reconcile by the original order ID. A timeout never triggers a second POST.
		row.RemoteID, e = s.API.Submit(ctx, row)
		var rejection *d.BinanceRejection
		if errors.As(e, &rejection) {
			row.State = "rejected"
			row.Slot = nil
			row.RejectCode = rejection.Code
			if err := s.DB.MoveBinance(row, "submitting"); err != nil {
				return nil, errors.New("bn_unknown")
			}
			return nil, rejection
		}
		if e != nil || row.RemoteID == "" {
			return nil, errors.New("bn_unknown")
		}
		from = "submitting"
		row.State = "sent"
	default:
		return nil, stale
	}
	if err := s.DB.MoveBinance(row, from); err != nil {
		return nil, errors.New("bn_unknown")
	}
	return row, nil
}

// Check never calls the withdrawal endpoint, even after a timeout or server restart.
func (s BinanceService) Check(ctx context.Context, id string) (d.BinanceOrder, error) {
	row, e := s.DB.BinanceByID(s.Policy.ConnectionID, s.API.Account(), id)
	if e != nil || row.ID == "" || row.State != "sent" && row.State != "submitting" && row.State != "completed" {
		return row, errors.New("bn_state")
	}
	if row.ReceiptState == "received" {
		return row, nil
	}
	from := row.State
	if from != "completed" || !polygonTxID.MatchString(row.TxID) || row.Net == "" {
		current, err := s.API.Lookup(ctx, row)
		if err != nil || from == "completed" && current.State != "completed" {
			if err == nil {
				err = errors.New("bn_read")
			}
			e = err
		} else {
			row = current
		}
	}
	row.ReceiptState = "pending"
	if e != nil {
		row.ReceiptState = "check_failed"
	} else if row.State == "rejected" {
		row.ReceiptState = "not_sent"
	} else if row.State == "completed" {
		s.checkDestination(ctx, &row)
	}
	now := time.Now().UTC()
	row.ReceiptCheckedAt = &now
	row.CheckAttempt++
	row.NextCheck = nextReceiptCheck(d.BitgetWithdrawal{ReceiptState: row.ReceiptState, ReceiptAttempt: row.CheckAttempt, CreatedAt: row.CreatedAt}, now)
	if err := s.DB.SaveBinanceCheck(row, from); err != nil {
		if !errors.Is(err, d.ErrProofClaimed) {
			return row, err
		}
		row.ReceiptState = "mismatch"
		row.ReceiptProof = nil
		row.ReceivedAt = nil
		row.ReceivedAmount = ""
		if err = s.DB.SaveBinanceCheck(row, from); err != nil {
			return row, err
		}
	}
	return row, e
}
func (s BinanceService) checkDestination(ctx context.Context, row *d.BinanceOrder) {
	network := row.Chain
	switch network {
	case "ETH":
		network = "Ethereum"
	case "MATIC", "POLYGON":
		network = "Polygon"
	case "OP":
		network = "Optimism"
	case "AVAXC":
		network = "Avalanche C"
	case "XPL":
		network = "Plasma"
	case "ZKSYNCERA":
		network = "zkSync Era"
	}
	dest := d.BitgetWithdrawal{BindingID: row.Binding, Asset: row.Asset, Chain: row.Asset + "-" + network, Contract: row.Contract, Net: row.Net, Address: row.Address, CreatedAt: row.CreatedAt, ToExchange: row.ToExchange, TxID: row.TxID, ReceiptState: "pending"}
	if !dest.ToExchange && !dest.CanCheckPolygon() {
		row.ReceiptState = "exchange_only"
		return
	}
	if !polygonTxID.MatchString(row.TxID) {
		return
	}
	proofs, err := readDestination(ctx, &dest, s.Reader, s.Deposits)
	if err != nil {
		row.ReceiptState = "check_failed"
		return
	}
	row.ReceiptState = dest.ReceiptState
	if len(proofs) > 0 {
		row.ReceiptState = "received"
		row.ReceivedAmount = dest.Net
		row.ReceivedAt = dest.ReceivedAt
		row.ReceiptProof = &proofs[0]
	}
}
