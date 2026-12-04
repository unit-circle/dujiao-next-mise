package application

import (
	"fmt"

	appcrypto "github.com/dujiao-next/internal/crypto"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/google/uuid"
)

// Eligibility is only a list hint. VoidCard rechecks it under the same global,
// user, card and grant locks used by redemption, reservations and settlement.
func setVoidEligibility(v *contract.CardView, pending bool) {
	v.CanVoid, v.VoidReason = false, ""
	switch {
	case v.OrderID != 0:
		v.VoidReason = "order_requires_aftersales"
	case v.Status == "disabled":
		v.VoidReason = "disabled"
	case v.Status != "active" && v.Status != "redeemed":
		v.VoidReason = "inconsistent"
	case pending || v.ReservedUses > 0:
		v.VoidReason = "sms_pending"
	case v.FrozenUses > 0:
		v.VoidReason = "refund_pending"
	case v.AvailableUses <= 0:
		v.VoidReason = "no_unused_uses"
	default:
		v.CanVoid = true
	}
}

func adminCardView(tx contract.Store, c *domain.Card, lock bool) (contract.CardView, *domain.Grant, error) {
	v := cardView(c)
	g, err := tx.GrantBySource(fmt.Sprintf("card:%d", c.ID), lock)
	if err != nil {
		return v, nil, err
	}
	pending, inconsistent := false, c.Uses < 1 || c.FrozenUses < 0 || c.RefundedUses < 0 || c.VoidedUses < 0 || c.RefundedUses+c.VoidedUses > c.Uses
	if g != nil {
		inconsistent = inconsistent || g.UserID != c.RedeemedUserID || g.OrderID != c.OrderID || g.Uses != c.Uses || c.Status == "active" || g.ChargedUses < 0 || g.ReservedUses < 0 || g.FrozenUses < 0 || g.RefundedUses < 0 || g.ChargedUses+g.ReservedUses+g.FrozenUses+g.RefundedUses+c.VoidedUses > g.Uses
		v.ChargedUses, v.ReservedUses, v.RefundedUses = g.ChargedUses, g.ReservedUses, g.RefundedUses
		v.FrozenUses = max(c.FrozenUses, g.FrozenUses)
		v.Uses = c.Uses - g.RefundedUses - c.VoidedUses
		v.AvailableUses = max(0, v.Uses-v.ChargedUses-v.ReservedUses-v.FrozenUses)
		if g.Revoked || c.Status == "disabled" {
			v.AvailableUses = 0
		}
		pending, err = tx.HasUnsettledGrant(g.ID)
		if err != nil {
			return v, nil, err
		}
	} else if c.Status == "redeemed" || c.RedeemedUserID != 0 {
		inconsistent = true
	}
	setVoidEligibility(&v, pending)
	if inconsistent {
		v.CanVoid, v.VoidReason = false, "inconsistent"
	}
	return v, g, nil
}

// RevealCard returns the original encrypted-at-rest code only after a dedicated
// permission check in the HTTP layer. Audit failure prevents disclosure.
func (s *Service) RevealCard(adminID, cardID uint) (string, error) {
	if adminID == 0 || cardID == 0 {
		return "", contract.ErrInvalid
	}
	var result string
	err := s.store.WithinTransaction(func(tx contract.Store) error {
		c, e := tx.Card(cardID, false)
		if e != nil {
			return e
		}
		if c == nil {
			return contract.ErrNotFound
		}
		code, e := appcrypto.Decrypt(s.encryptionKey, c.CodeEncrypted)
		if e != nil || hash(code) != c.CodeHash {
			return contract.ErrConflict
		}
		if e = tx.CreateLog(&domain.Log{Reference: "card:reveal:" + uuid.NewString(), AdminID: adminID, CardID: cardID, UserID: c.RedeemedUserID, OrderID: c.OrderID, Kind: "card_revealed", CreatedAt: s.now()}); e != nil {
			return e
		}
		result = code
		return nil
	})
	if err != nil {
		return "", err
	}
	return result, nil
}

// VoidCard disables only the remaining unspent entitlement of a manually issued
// card. No money moves, no provider request is made, and charged history remains.
func (s *Service) VoidCard(adminID, cardID uint) (*contract.CardView, error) {
	if adminID == 0 || cardID == 0 {
		return nil, contract.ErrInvalid
	}
	var result contract.CardView
	err := s.store.WithinTransaction(func(tx contract.Store) error {
		if e := tx.LockUser(0); e != nil {
			return e
		}
		c, e := tx.Card(cardID, false)
		if e != nil {
			return e
		}
		if c == nil {
			return contract.ErrNotFound
		}
		if c.OrderID != 0 {
			return contract.ErrCardOrder
		}
		if c.RedeemedUserID != 0 {
			if e = tx.LockUser(c.RedeemedUserID); e != nil {
				return e
			}
		}
		c, e = tx.Card(cardID, true)
		if e != nil {
			return e
		}
		view, grant, e := adminCardView(tx, c, true)
		if e != nil {
			return e
		}
		switch view.VoidReason {
		case "disabled":
			result = view
			return nil
		case "sms_pending":
			return contract.ErrBusy
		case "refund_pending":
			return contract.ErrCardFrozen
		case "no_unused_uses":
			return contract.ErrCardNoUnused
		case "":
		default:
			return contract.ErrConflict
		}
		a, e := tx.Allocation(fmt.Sprintf("card:%d", cardID), true)
		if e != nil {
			return e
		}
		if a == nil || a.State != "committed" || a.Uses != c.Uses || a.ReturnedUses != view.RefundedUses+c.VoidedUses || a.ReturnedUses+view.AvailableUses+view.ChargedUses != a.Uses {
			return contract.ErrConflict
		}
		now, unused := s.now(), view.AvailableUses
		if grant != nil {
			grant.Revoked, grant.UpdatedAt = true, now
			if e = tx.SaveGrant(grant); e != nil {
				return e
			}
		}
		c.Status, c.UpdatedAt = "disabled", now
		c.VoidedUses += unused
		a.ReturnedUses, a.UpdatedAt = a.ReturnedUses+unused, now
		if e = tx.SaveCard(c); e != nil {
			return e
		}
		if e = tx.SaveAllocation(a); e != nil {
			return e
		}
		if e = tx.CreateLog(&domain.Log{Reference: fmt.Sprintf("card:%d:void", cardID), Kind: "card_voided", AdminID: adminID, CardID: cardID, UserID: c.RedeemedUserID, Uses: unused, CreatedAt: now}); e != nil {
			return e
		}
		result, _, e = adminCardView(tx, c, false)
		return e
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}
