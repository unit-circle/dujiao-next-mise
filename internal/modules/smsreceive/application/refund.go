package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
)

func refundHold(v *domain.RefundReservation) *contract.RefundHold {
	return &contract.RefundHold{RequestKey: v.RequestKey, OrderID: v.OrderID, UserID: v.UserID, Uses: v.Uses, TotalUses: v.TotalUses, PreviouslyRefundedUses: v.PreviouslyRefundedUses, State: v.State}
}

func (s *Service) RefundHold(requestKey string) (*contract.RefundHold, error) {
	v, err := s.store.RefundReservation(requestKey, false)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, contract.ErrNotFound
	}
	return refundHold(v), nil
}

func (s *Service) refundOwner(ctx context.Context, orderID, userID uint) error {
	if s.orders == nil || orderID == 0 || userID == 0 {
		return contract.ErrInvalid
	}
	o, err := s.orders.ReadPaidOrder(ctx, orderID)
	if err != nil {
		return err
	}
	if o == nil || o.UserID != userID {
		return contract.ErrNotFound
	}
	if !o.Paid {
		return contract.ErrRefundBlocked
	}
	return nil
}

func refundEligibility(tx contract.Store, orderID, userID uint) (*contract.RefundEligibility, error) {
	d, err := tx.Delivery(orderID, true)
	if err != nil {
		return nil, err
	}
	v := &contract.RefundEligibility{}
	if d == nil || d.UserID != userID {
		v.BlockedReason = "delivery_pending"
		return v, nil
	}
	v.TotalUses = d.Uses
	busy, err := tx.HasUnsettledOrder(orderID)
	if err != nil {
		return nil, err
	}
	if busy {
		v.BlockedReason = "sms_pending"
	}
	grants, err := tx.GrantsByOrder(orderID, true)
	if err != nil {
		return nil, err
	}
	for _, g := range grants {
		if g.UserID != userID {
			v.BlockedReason = "card_transferred"
			return v, nil
		}
		v.RefundedUses += g.RefundedUses
		v.FrozenUses += g.FrozenUses
		if g.ReservedUses > 0 {
			v.BlockedReason = "sms_pending"
		}
		if !g.Revoked {
			v.AvailableUses += max(0, g.Uses-g.ChargedUses-g.ReservedUses-g.FrozenUses-g.RefundedUses)
		}
	}
	cards, err := tx.CardsByOrder(orderID, true)
	if err != nil {
		return nil, err
	}
	for _, c := range cards {
		if c.Status == "redeemed" {
			if c.RedeemedUserID != userID {
				v.BlockedReason = "card_transferred"
				return v, nil
			}
			continue
		}
		v.RefundedUses += c.RefundedUses
		v.FrozenUses += c.FrozenUses
		if c.Status == "active" {
			v.AvailableUses += max(0, c.Uses-c.FrozenUses-c.RefundedUses)
		}
	}
	if d.Revoked {
		v.AvailableUses = 0
		v.BlockedReason = "revoked"
	}
	if v.FrozenUses > 0 && v.BlockedReason == "" {
		v.BlockedReason = "refund_pending"
	}
	if v.AvailableUses == 0 && v.BlockedReason == "" {
		v.BlockedReason = "no_unused_uses"
	}
	return v, nil
}

func (s *Service) RefundEligibility(ctx context.Context, orderID, userID uint) (*contract.RefundEligibility, error) {
	if err := s.refundOwner(ctx, orderID, userID); err != nil {
		return nil, err
	}
	var v *contract.RefundEligibility
	err := s.store.WithinTransaction(func(tx contract.Store) error {
		if e := tx.LockUser(0); e != nil {
			return e
		}
		if e := tx.LockUser(userID); e != nil {
			return e
		}
		var e error
		v, e = refundEligibility(tx, orderID, userID)
		return e
	})
	return v, err
}

func (s *Service) FreezeRefund(ctx context.Context, in contract.RefundFreezeInput) (*contract.RefundHold, error) {
	in.RequestKey = strings.TrimSpace(in.RequestKey)
	if len(in.RequestKey) < 1 || len(in.RequestKey) > 160 || in.Uses < 1 {
		return nil, contract.ErrInvalid
	}
	if err := s.refundOwner(ctx, in.OrderID, in.UserID); err != nil {
		return nil, err
	}
	var result *domain.RefundReservation
	err := s.store.WithinTransaction(func(tx contract.Store) error {
		if e := tx.LockUser(0); e != nil {
			return e
		}
		if e := tx.LockUser(in.UserID); e != nil {
			return e
		}
		old, e := tx.RefundReservation(in.RequestKey, true)
		if e != nil {
			return e
		}
		if old != nil {
			if old.OrderID != in.OrderID || old.UserID != in.UserID || old.Uses != in.Uses {
				return contract.ErrConflict
			}
			result = old
			return nil
		}
		v, e := refundEligibility(tx, in.OrderID, in.UserID)
		if e != nil {
			return e
		}
		if v.BlockedReason != "" || v.AvailableUses < in.Uses {
			return contract.ErrRefundBlocked
		}
		result = &domain.RefundReservation{RequestKey: in.RequestKey, OrderID: in.OrderID, UserID: in.UserID, Uses: in.Uses, TotalUses: v.TotalUses, PreviouslyRefundedUses: v.RefundedUses, State: "frozen", CreatedAt: s.now(), UpdatedAt: s.now()}
		if e = tx.SaveRefundReservation(result); e != nil {
			return e
		}
		left := in.Uses
		grants, e := tx.GrantsByOrder(in.OrderID, true)
		if e != nil {
			return e
		}
		for i := range grants {
			g := &grants[i]
			if g.Revoked {
				continue
			}
			n := min(left, max(0, g.Uses-g.ChargedUses-g.ReservedUses-g.FrozenUses-g.RefundedUses))
			if n == 0 {
				continue
			}
			g.FrozenUses += n
			g.UpdatedAt = s.now()
			if e = tx.SaveGrant(g); e != nil {
				return e
			}
			if e = tx.CreateRefundPart(&domain.RefundPart{ReservationID: result.ID, GrantID: g.ID, Uses: n}); e != nil {
				return e
			}
			left -= n
		}
		cards, e := tx.CardsByOrder(in.OrderID, true)
		if e != nil {
			return e
		}
		for i := range cards {
			c := &cards[i]
			if c.Status != "active" {
				continue
			}
			n := min(left, max(0, c.Uses-c.FrozenUses-c.RefundedUses))
			if n == 0 {
				continue
			}
			c.FrozenUses += n
			c.UpdatedAt = s.now()
			if e = tx.SaveCard(c); e != nil {
				return e
			}
			if e = tx.CreateRefundPart(&domain.RefundPart{ReservationID: result.ID, CardID: c.ID, Uses: n}); e != nil {
				return e
			}
			left -= n
		}
		if left != 0 {
			return contract.ErrConflict
		}
		return s.log(tx, "refund:"+in.RequestKey+":freeze", "refund_frozen", in.UserID, in.OrderID, "", in.Uses)
	})
	if err != nil {
		return nil, err
	}
	return refundHold(result), nil
}

func (s *Service) ReleaseRefund(ctx context.Context, key string) (*contract.RefundHold, error) {
	return s.finishRefund(ctx, key, false)
}
func (s *Service) ApproveRefund(ctx context.Context, key string) (*contract.RefundHold, error) {
	return s.finishRefund(ctx, key, true)
}
func (s *Service) finishRefund(_ context.Context, key string, approve bool) (*contract.RefundHold, error) {
	var result *domain.RefundReservation
	err := s.store.WithinTransaction(func(tx contract.Store) error {
		if e := tx.LockUser(0); e != nil {
			return e
		}
		r, e := tx.RefundReservation(key, true)
		if e != nil {
			return e
		}
		if r == nil {
			return contract.ErrNotFound
		}
		result = r
		target := "released"
		if approve {
			target = "approved"
		}
		if r.State == target {
			return nil
		}
		if r.State != "frozen" {
			return contract.ErrConflict
		}
		if e = tx.LockUser(r.UserID); e != nil {
			return e
		}
		if approve {
			busy, e := tx.HasUnsettledOrder(r.OrderID)
			if e != nil {
				return e
			}
			if busy {
				return contract.ErrRefundBlocked
			}
			grants, e := tx.GrantsByOrder(r.OrderID, true)
			if e != nil {
				return e
			}
			for _, g := range grants {
				if g.ReservedUses > 0 || g.UserID != r.UserID {
					return contract.ErrRefundBlocked
				}
			}
			cards, e := tx.CardsByOrder(r.OrderID, true)
			if e != nil {
				return e
			}
			for _, c := range cards {
				if c.Status == "redeemed" && c.RedeemedUserID != r.UserID {
					return contract.ErrRefundBlocked
				}
			}
		}
		parts, e := tx.RefundParts(r.ID)
		if e != nil {
			return e
		}
		total := 0
		for _, p := range parts {
			total += p.Uses
			if p.GrantID != 0 {
				g, e := tx.Grant(p.GrantID, true)
				if e != nil {
					return e
				}
				if g == nil || g.UserID != r.UserID || g.FrozenUses < p.Uses {
					return contract.ErrConflict
				}
				g.FrozenUses -= p.Uses
				if approve {
					g.RefundedUses += p.Uses
				}
				g.UpdatedAt = s.now()
				if e = tx.SaveGrant(g); e != nil {
					return e
				}
			} else {
				c, e := tx.Card(p.CardID, true)
				if e != nil {
					return e
				}
				if c == nil || c.Status != "active" || c.FrozenUses < p.Uses {
					return contract.ErrConflict
				}
				c.FrozenUses -= p.Uses
				if approve {
					c.RefundedUses += p.Uses
					if c.RefundedUses == c.Uses {
						c.Status = "disabled"
					}
				}
				c.UpdatedAt = s.now()
				if e = tx.SaveCard(c); e != nil {
					return e
				}
			}
		}
		if total != r.Uses {
			return contract.ErrConflict
		}
		if approve {
			a, e := tx.Allocation(fmt.Sprintf("order:%d", r.OrderID), true)
			if e != nil {
				return e
			}
			if a == nil || a.State != "committed" || a.Uses-a.ReturnedUses < r.Uses {
				return contract.ErrConflict
			}
			a.ReturnedUses += r.Uses
			a.UpdatedAt = s.now()
			if e = tx.SaveAllocation(a); e != nil {
				return e
			}
			if a.ReturnedUses == a.Uses {
				d, e := tx.Delivery(r.OrderID, true)
				if e != nil {
					return e
				}
				if d == nil {
					return contract.ErrConflict
				}
				d.Revoked = true
				d.UpdatedAt = s.now()
				if e = tx.SaveDelivery(d); e != nil {
					return e
				}
			}
		}
		r.State, r.UpdatedAt = target, s.now()
		if e = tx.SaveRefundReservation(r); e != nil {
			return e
		}
		return s.log(tx, "refund:"+key+":"+target, "refund_"+target, r.UserID, r.OrderID, "", r.Uses)
	})
	if err != nil {
		return nil, err
	}
	return refundHold(result), nil
}
