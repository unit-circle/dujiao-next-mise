package application

import (
	"context"
	"errors"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"strings"
	"time"
)

type PayoutStore interface {
	EVMBinding(uint, string, string) (d.EVMBinding, error)
	ReservePayout(d.BitgetPayout) error
	Payout(uint, string) (d.BitgetPayout, error)
	UpdatePayout(d.BitgetPayout, string) error
}
type PayoutAPI interface {
	Balance(context.Context, string) (string, error)
	PayoutRoutes(context.Context, string) ([]d.ExchangeRoute, error)
	Submit(context.Context, *d.BitgetPayout) error
	Lookup(context.Context, *d.BitgetPayout) error
}
type PayoutService struct {
	Sample BalanceSampler
	DB     PayoutStore
	API    PayoutAPI
}

var ErrPayoutState = errors.New("payout_state")
var payoutChanged = errors.New("payout_changed")

var payoutUnknown = errors.New("payout_unknown")

type PayoutInput struct {
	Revision                                           uint
	ID, Binding, Asset, Chain, Address, Amount, Suffix string
	Acknowledged                                       bool
}

func (s PayoutService) Command(ctx context.Context, p d.FundingPolicy, in PayoutInput, admin uint, action string) (any, error) {
	if admin == 0 {
		return nil, ErrPayoutState
	}
	if action == "payout-preview" {
		if in.Revision != p.Revision {
			return nil, payoutChanged
		}
		o, err := s.quotePayout(ctx, p, in, admin)
		if err != nil {
			return nil, err
		}
		o.ID = strings.ReplaceAll(uuid.NewString(), "-", "")
		o.State = "ready"
		o.Expires = time.Now().UTC().Add(5 * time.Minute)
		if err = s.DB.ReservePayout(o); err != nil {
			return nil, ErrPayoutState
		}
		return o, nil
	}
	if len(in.ID) != 32 {
		return nil, ErrPayoutState
	}
	o, err := s.DB.Payout(p.ConnectionID, in.ID)
	if err != nil || o.Slot == nil {
		return nil, ErrPayoutState
	}
	if action == "payout-lookup" {
		return s.Check(ctx, o)
	}
	if o.State != "ready" || o.AdminID != admin {
		return nil, ErrPayoutState
	}
	if action == "payout-cancel" {
		o.State = "cancelled"
		o.Slot = nil
		return o, s.DB.UpdatePayout(o, "ready")
	}
	if action != "payout-confirm" || !in.Acknowledged || len(o.Address) != 42 || len(in.Suffix) != 6 || !strings.EqualFold(o.Address[36:], in.Suffix) || o.Revision != p.Revision || !o.Expires.After(time.Now()) {
		return nil, ErrPayoutState
	}
	fresh, err := s.quotePayout(ctx, p, PayoutInput{Asset: o.Asset, Address: o.Address, Binding: o.Binding, Chain: o.Chain, Amount: o.Amount}, admin)
	if err != nil {
		return nil, err
	}
	if fresh.Address != o.Address || fresh.Contract != o.Contract || fresh.Fee != o.Fee || fresh.Amount != o.Amount || fresh.Label != o.Label || fresh.Asset != o.Asset || fresh.Chain != o.Chain {
		return nil, payoutChanged
	}
	api := s.API
	o.Deposit = s.Sample.capture(ctx, fresh.Deposit, o.ID)
	o.State = "submitting"
	if err = s.DB.ReservePayout(o); err != nil {
		return nil, ErrPayoutState
	}
	// Once reserved, a lost reply is reconciled by clientOid, never by resubmission.
	err = api.Submit(ctx, &o)
	next := time.Now().UTC().Add(30 * time.Second)
	if o.Slot != nil {
		o.NextCheck = &next
	}
	if saveErr := s.DB.UpdatePayout(o, "submitting"); saveErr != nil || err != nil {
		return nil, payoutUnknown
	}
	if o.State == "rejected" {
		return nil, errors.New("payout_rejected")
	}
	return o, nil
}

func (s PayoutService) quotePayout(ctx context.Context, p d.FundingPolicy, in PayoutInput, admin uint) (d.BitgetPayout, error) {
	var o d.BitgetPayout
	dest := d.EVMBinding{Address: p.BitgetAddress, Label: "Bitget Wallet", Asset: "USDT", Chain: "Polygon", Contract: strings.ToLower(d.PolygonUSDT)}
	if in.Binding != "" {
		var err error
		dest, err = s.DB.EVMBinding(p.ConnectionID, d.BitgetBook, in.Binding)
		if err != nil {
			return o, payoutChanged
		}
	}
	if !ValidBookEntry(dest.Label, dest.Address, p) || !strings.EqualFold(dest.Address, in.Address) || strings.EqualFold(p.ExchangeAddress, dest.Address) || strings.EqualFold(dest.Address, dest.Contract) || dest.Asset != in.Asset || dest.Chain != in.Chain {
		return o, payoutChanged
	}
	api := s.API
	routes, err := api.PayoutRoutes(ctx, dest.Asset)
	if err != nil {
		return o, err
	}
	for _, r := range routes {
		if !r.Withdraw || r.Chain != dest.Chain || r.Contract != dest.Contract {
			continue
		}
		balance, err := api.Balance(ctx, dest.Asset)
		if err != nil {
			return o, err
		}
		n, e1 := d.ParseAmount(in.Amount, int32(r.Scale))
		fee, e2 := decimal.NewFromString(r.Fee)
		step, e3 := decimal.NewFromString(r.Step)
		min, e4 := decimal.NewFromString(r.Minimum)
		free, e5 := decimal.NewFromString(balance)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || n.LessThan(min) || n.LessThanOrEqual(fee) || step.IsPositive() && !n.Mod(step).IsZero() || n.Add(fee).GreaterThan(free) {
			return o, errors.New("payout_amount")
		}
		return d.BitgetPayout{Deposit: dest.Deposit("bitget", n.String()), ConnectionID: p.ConnectionID, Slot: &p.ConnectionID, Revision: p.Revision, AdminID: admin, Binding: in.Binding, Label: dest.Label, Asset: dest.Asset, Address: dest.Address, Chain: dest.Chain, Contract: dest.Contract, Amount: n.String(), Fee: fee.String()}, nil
	}
	return o, payoutChanged
}

func (s PayoutService) Check(ctx context.Context, o d.BitgetPayout) (d.BitgetPayout, error) {
	from := o.State
	if from != "submitting" && from != "sent" {
		return o, ErrPayoutState
	}
	err := s.API.Lookup(ctx, &o)
	now := time.Now().UTC()
	o.CheckedAt = &now
	o.NextCheck = nil
	if o.Slot != nil {
		next := now.Add(30 * time.Second << min(o.Attempt, 5))
		o.NextCheck = &next
	}
	if save := s.DB.UpdatePayout(o, from); save != nil {
		return o, ErrPayoutState
	}
	return o, err
}
