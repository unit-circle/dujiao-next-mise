package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/dujiao-next/internal/modules/aftersales/contract"
	"github.com/dujiao-next/internal/modules/aftersales/domain"
	sms "github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type Service struct {
	store  contract.Store
	orders contract.Orders
	sms    contract.SMS
	now    func() time.Time
}

func New(store contract.Store, orders contract.Orders, provider contract.SMS) *Service {
	return &Service{store: store, orders: orders, sms: provider, now: time.Now}
}

func amount(raw string) (decimal.Decimal, error) {
	v, e := decimal.NewFromString(raw)
	if e != nil || v.IsNegative() || !v.Equal(v.Round(2)) {
		return decimal.Zero, contract.ErrInvalid
	}
	return v, nil
}
func prorate(total string, uses, all int) (string, error) {
	v, e := amount(total)
	if e != nil || uses < 1 || all < uses {
		return "", contract.ErrInvalid
	}
	return v.Mul(decimal.NewFromInt(int64(uses))).Div(decimal.NewFromInt(int64(all))).Round(2).StringFixed(2), nil
}
func (s *Service) Options(ctx context.Context, no string, uid uint) (*contract.Option, error) {
	o, e := s.orders.Read(ctx, strings.TrimSpace(no), uid)
	if e != nil {
		return nil, e
	}
	if o == nil || o.UserID != uid || uid == 0 {
		return nil, contract.ErrNotFound
	}
	v := &contract.Option{OrderID: o.ID, OrderNo: o.OrderNo, Kind: o.Kind, Currency: o.Currency, Deadline: o.Deadline, RefundableAmount: "0.00"}
	v.ParentOrderNo = o.ParentOrderNo
	v.Request, e = s.store.Latest(o.ID)
	if e != nil {
		return nil, e
	}
	if !o.Paid || !o.Leaf {
		v.Reason = "not_paid_leaf"
		return v, nil
	}
	if v.Request != nil && v.Request.ActiveOrderID != nil {
		v.Reason = "request_pending"
		return v, nil
	}
	if o.Deadline != nil && !s.now().Before(*o.Deadline) {
		v.Reason = "expired"
		return v, nil
	}
	total, e := amount(o.Total)
	if e != nil {
		return nil, e
	}
	refunded, e := amount(o.Refunded)
	if e != nil {
		return nil, e
	}
	left := total.Sub(refunded)
	if !left.IsPositive() {
		v.Reason = "already_refunded"
		return v, nil
	}
	switch o.Kind {
	case "sms":
		eligible, err := s.sms.RefundEligibility(ctx, o.ID, uid)
		if err != nil {
			return nil, err
		}
		v.TotalUses = eligible.TotalUses
		v.UnusedUses = eligible.AvailableUses
		v.RefundedUses = eligible.RefundedUses
		if eligible.BlockedReason != "" || v.UnusedUses < 1 {
			v.Reason = "sms_unavailable"
			return v, nil
		}
		v.RefundableAmount, e = prorate(o.Total, v.UnusedUses+v.RefundedUses, v.TotalUses)
		if e != nil {
			return nil, e
		}
		cumulative, err := amount(v.RefundableAmount)
		if err != nil {
			return nil, err
		}
		v.RefundableAmount = decimal.Max(decimal.Zero, cumulative.Sub(refunded)).StringFixed(2)
	case "supplier":
		remote, err := s.orders.Supplier(ctx, o.ID)
		if err != nil {
			return nil, err
		}
		if remote == nil || !remote.Supported {
			v.Reason = "unsupported"
			return v, nil
		}
		v.ProcurementID, v.ProviderOrderID = remote.ProcurementID, remote.ProviderOrderID
		if remote.Deadline != nil && (v.Deadline == nil || remote.Deadline.Before(*v.Deadline)) {
			v.Deadline = remote.Deadline
		}
		if !remote.Eligible || remote.Deadline == nil || !s.now().Before(*remote.Deadline) {
			v.Reason = "supplier_ineligible"
			return v, nil
		}
		// A partial local refund cannot be matched to a full supplier refund safely.
		if refunded.IsPositive() {
			v.Reason = "manual_review"
			return v, nil
		}
		v.RefundableAmount = left.StringFixed(2)
	default:
		v.Reason = "unsupported"
		return v, nil
	}
	proposed, e := amount(v.RefundableAmount)
	if e != nil {
		return nil, e
	}
	if proposed.GreaterThan(left) {
		v.RefundableAmount = left.StringFixed(2)
		proposed = left
	}
	v.Eligible = proposed.IsPositive()
	if !v.Eligible {
		v.Reason = "no_refundable_amount"
	}
	return v, nil
}

func (s *Service) Create(ctx context.Context, no string, uid uint, in contract.CreateInput) (*domain.Request, error) {
	parsed, e := uuid.Parse(in.RequestID)
	if e != nil || parsed == uuid.Nil {
		return nil, contract.ErrInvalid
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if len([]rune(in.Reason)) < 1 || len([]rune(in.Reason)) > 500 {
		return nil, contract.ErrInvalid
	}
	key := "aftersales:" + parsed.String()
	old, e := s.store.ByKey(key)
	if e != nil {
		return nil, e
	}
	if old != nil {
		if old.UserID != uid || old.OrderNo != no || old.Reason != in.Reason {
			return nil, contract.ErrConflict
		}
		return old, nil
	}
	opt, e := s.Options(ctx, no, uid)
	if e != nil {
		return nil, e
	}
	if !opt.Eligible {
		return nil, contract.ErrIneligible
	}
	now := s.now()
	id := opt.OrderID
	r := &domain.Request{RequestKey: key, ActiveOrderID: &id, OrderID: id, OrderNo: opt.OrderNo, UserID: uid, Kind: opt.Kind, Status: "pending", RequestedAmount: opt.RefundableAmount, ApprovedAmount: "0.00", Currency: opt.Currency, Uses: opt.UnusedUses, TotalUses: opt.TotalUses, RefundedUsesBefore: opt.RefundedUses, Reason: in.Reason, Deadline: opt.Deadline, CashStatus: "none", CashAmount: "0.00", CreatedAt: now, UpdatedAt: now, NextAttemptAt: now}
	r.ParentOrderNo, r.ProcurementID, r.ProviderOrderID = opt.ParentOrderNo, opt.ProcurementID, opt.ProviderOrderID
	if r.Kind == "sms" {
		r.Status = "preparing"
	}
	if e = s.store.Create(r); e != nil {
		old, _ = s.store.ByKey(key)
		if old != nil && old.UserID == uid && old.OrderNo == no && old.Reason == in.Reason {
			return old, nil
		}
		return nil, contract.ErrConflict
	}
	if r.Status == "preparing" {
		_ = s.Process(ctx, r.ID)
	}
	return s.store.Get(r.ID, false)
}

func (s *Service) Review(ctx context.Context, admin, id uint, in contract.ReviewInput) (*domain.Request, error) {
	if admin == 0 {
		return nil, contract.ErrNotFound
	}
	in.Note = strings.TrimSpace(in.Note)
	if len([]rune(in.Note)) > 500 {
		return nil, contract.ErrInvalid
	}
	if in.Action == "refresh_upstream" {
		if _, e := s.Get(id); e != nil {
			return nil, e
		}
		_ = s.Process(ctx, id)
		return s.Get(id)
	}
	if in.Action != "approve" && in.Action != "reject" {
		return nil, contract.ErrInvalid
	}
	e := s.store.WithinTransaction(func(tx contract.Store) error {
		r, e := tx.Get(id, true)
		if e != nil {
			return e
		}
		if r == nil {
			return contract.ErrNotFound
		}
		if in.Action == "approve" && (r.Status == "approved" || r.Status == "upstream_pending" || r.Status == "settling" || r.Status == "refunded") {
			return nil
		}
		if in.Action == "reject" && (r.Status == "releasing" || r.Status == "rejected") {
			return nil
		}
		if r.LockedUntil != nil && r.LockedUntil.After(s.now()) {
			return contract.ErrConflict
		}
		if r.Status != "pending" && r.Status != "manual_review" {
			return contract.ErrConflict
		}
		if in.Action == "approve" {
			if r.Status != "pending" {
				return contract.ErrConflict
			}
			r.Status = "approved"
			r.ApprovedBy = admin
			r.ApprovedAmount = r.RequestedAmount
		} else {
			if in.Note == "" {
				return contract.ErrInvalid
			}
			r.Status = "releasing"
		}
		r.AdminNote = in.Note
		r.UpdatedAt = s.now()
		r.NextAttemptAt = s.now()
		if e = tx.SaveCase(r); e != nil {
			return e
		}
		return tx.Audit(&domain.Audit{RequestID: id, AdminID: admin, Action: in.Action, Note: in.Note, CreatedAt: s.now()})
	})
	if e != nil {
		return nil, e
	}
	_ = s.Process(ctx, id)
	return s.Get(id)
}
func (s *Service) Get(id uint) (*domain.Request, error) {
	r, e := s.store.Get(id, false)
	if e == nil && r == nil {
		e = contract.ErrNotFound
	}
	return r, e
}
func (s *Service) AdminDetail(ctx context.Context, id uint) (*domain.Request, error) {
	r, e := s.Get(id)
	if e != nil {
		return nil, e
	}
	if r.Kind == "supplier" {
		v, err := s.orders.Supplier(ctx, r.OrderID)
		if err == nil && v != nil {
			r.ProcurementID = v.ProcurementID
			r.ProviderOrderID = v.ProviderOrderID
			r.UpstreamStatus = v.State
		}
	}
	return r, nil
}
func (s *Service) List(f contract.Filter) ([]domain.Request, int64, error) { return s.store.List(f) }

// Every side effect has a stable key. The durable phase is advanced only after
// its receipt, so a process crash can replay it without creating a second credit.
func (s *Service) Process(ctx context.Context, id uint) error {
	token := uuid.NewString()
	ok, e := s.store.Claim(id, token, s.now(), s.now().Add(3*time.Minute))
	if e != nil || !ok {
		return e
	}
	defer s.store.Release(id, token, s.now().Add(20*time.Second))
	for step := 0; step < 4; step++ {
		r, e := s.store.Get(id, false)
		if e != nil {
			return e
		}
		if r == nil || r.LockToken != token {
			return contract.ErrConflict
		}
		next := r.Status
		switch r.Status {
		case "preparing":
			hold, err := s.sms.FreezeRefund(ctx, sms.RefundFreezeInput{RequestKey: r.RequestKey, OrderID: r.OrderID, UserID: r.UserID, Uses: r.Uses})
			if err != nil {
				if errors.Is(err, sms.ErrRefundBlocked) || errors.Is(err, sms.ErrInvalid) || errors.Is(err, sms.ErrNotFound) {
					next = "manual_review"
					break
				}
				return err
			}
			if hold == nil || hold.State != "frozen" || hold.Uses != r.Uses || hold.TotalUses != r.TotalUses || hold.PreviouslyRefundedUses != r.RefundedUsesBefore {
				next = "manual_review"
				break
			}
			next = "pending"
		case "releasing":
			if r.Kind == "sms" {
				if _, e = s.sms.ReleaseRefund(ctx, r.RequestKey); e != nil && !errors.Is(e, sms.ErrNotFound) {
					return e
				}
			}
			next = "rejected"
		case "approved":
			if r.ApprovedBy == 0 {
				return contract.ErrConflict
			}
			if r.Kind == "sms" {
				hold, err := s.sms.ApproveRefund(ctx, r.RequestKey)
				if err != nil {
					return err
				}
				if hold == nil || hold.State != "approved" || hold.Uses != r.Uses {
					return contract.ErrConflict
				}
				next = "settling"
			} else {
				remote, err := s.orders.RequestSupplier(ctx, r.OrderID, r.RequestKey)
				if err != nil {
					if errors.Is(err, contract.ErrIneligible) {
						next = "manual_review"
						break
					}
					return err
				}
				if remote == nil {
					return contract.ErrConflict
				}
				r.UpstreamStatus = remote.State
				r.ProcurementID = remote.ProcurementID
				r.ProviderOrderID = remote.ProviderOrderID
				next = "upstream_pending"
				if remote.Confirmed {
					next = "settling"
				} else if remote.Declined {
					next = "manual_review"
				}
			}
		case "upstream_pending":
			remote, err := s.orders.Supplier(ctx, r.OrderID)
			if err != nil {
				return err
			}
			if remote == nil {
				return contract.ErrConflict
			}
			r.UpstreamStatus = remote.State
			r.ProcurementID = remote.ProcurementID
			r.ProviderOrderID = remote.ProviderOrderID
			if remote.Confirmed {
				next = "settling"
			} else if remote.Declined {
				next = "manual_review"
			}
		case "settling":
			if r.ApprovedBy == 0 {
				return contract.ErrConflict
			}
			payer, err := s.orders.Credit(ctx, r)
			if err != nil {
				return err
			}
			r.WalletUserID = payer
			next = "refunded"
		default:
			return nil
		}
		before := r.Status
		r.Status = next
		r.UpdatedAt = s.now()
		if next == "refunded" || next == "rejected" {
			r.ActiveOrderID = nil
		}
		e = s.store.WithinTransaction(func(tx contract.Store) error {
			locked, e := tx.Get(id, true)
			if e != nil {
				return e
			}
			if locked == nil || locked.LockToken != token || locked.Status != before {
				return contract.ErrConflict
			}
			return tx.SaveCase(r)
		})
		if e != nil {
			return e
		}
		if next == before {
			return nil
		}
	}
	return nil
}
func (s *Service) Reconcile(ctx context.Context) error {
	rows, e := s.store.Pending(s.now(), 20)
	if e != nil {
		return e
	}
	for _, r := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_ = s.Process(ctx, r.ID)
	}
	return nil
}
