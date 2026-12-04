package application

import (
	"context"
	"fmt"
	"strings"

	appcrypto "github.com/dujiao-next/internal/crypto"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
)

func (s *Service) makeCard(name string, uses int, orderID uint) (*domain.Card, string, error) {
	code, err := newCode()
	if err != nil {
		return nil, "", err
	}
	enc, err := appcrypto.Encrypt(s.encryptionKey, code)
	if err != nil {
		return nil, "", err
	}
	now := s.now()
	return &domain.Card{CodeHash: hash(code), CodeEncrypted: enc, CodeMasked: code[:8] + "…" + code[len(code)-4:], Name: name, Uses: uses, Status: "active", OrderID: orderID, CreatedAt: now, UpdatedAt: now}, code, nil
}
func (s *Service) GenerateCards(in contract.GenerateCardsInput) ([]contract.CardView, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 120 || in.Uses < 1 || in.Uses > 1000000 || in.Quantity < 1 || in.Quantity > 1000 || (in.ExpiresAt != nil && !in.ExpiresAt.After(s.now())) {
		return nil, contract.ErrInvalid
	}
	rows := make([]*domain.Card, 0, in.Quantity)
	if err := s.EnsureCapacity(context.Background()); err != nil {
		return nil, err
	}
	codes := make([]string, 0, in.Quantity)
	for i := 0; i < in.Quantity; i++ {
		card, code, err := s.makeCard(in.Name, in.Uses, 0)
		if err != nil {
			return nil, err
		}
		card.ExpiresAt = in.ExpiresAt
		rows = append(rows, card)
		codes = append(codes, code)
	}
	if err := s.store.WithinTransaction(func(tx contract.Store) error {
		if err := tx.LockUser(0); err != nil {
			return err
		}
		for _, card := range rows {
			if err := tx.CreateCard(card); err != nil {
				return err
			}
			if err := tx.HoldAllocation(&domain.Allocation{Reference: fmt.Sprintf("card:%d", card.ID), Uses: card.Uses, State: "committed", CreatedAt: s.now(), UpdatedAt: s.now()}, s.now()); err != nil {
				return err
			}
			if err := s.log(tx, fmt.Sprintf("card:%d:created", card.ID), "card_created", 0, 0, "", card.Uses); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	views := make([]contract.CardView, 0, len(rows))
	for i, c := range rows {
		v := cardView(c)
		v.Code = codes[i]
		views = append(views, v)
	}
	return views, nil
}
func cardView(c *domain.Card) contract.CardView {
	v := contract.CardView{ID: c.ID, Name: c.Name, CodeMasked: c.CodeMasked, Uses: c.Uses - c.RefundedUses - c.VoidedUses, TotalUses: c.Uses, FrozenUses: c.FrozenUses, RefundedUses: c.RefundedUses, VoidedUses: c.VoidedUses, Status: c.Status, OrderID: c.OrderID, RedeemedUserID: c.RedeemedUserID, ExpiresAt: c.ExpiresAt, RedeemedAt: c.RedeemedAt, CreatedAt: c.CreatedAt}
	v.AvailableUses = max(0, v.Uses-v.FrozenUses)
	if c.Status == "disabled" {
		v.AvailableUses = 0
	}
	setVoidEligibility(&v, false)
	return v
}
func (s *Service) ListCards(f contract.ListFilter) ([]contract.CardView, int64, error) {
	var v []contract.CardView
	var n int64
	err := s.store.WithinTransaction(func(tx contract.Store) error {
		rows, total, e := tx.ListCards(f)
		if e != nil {
			return e
		}
		n, v = total, make([]contract.CardView, 0, len(rows))
		for i := range rows {
			view, _, e := adminCardView(tx, &rows[i], false)
			if e != nil {
				return e
			}
			v = append(v, view)
		}
		return nil
	})
	return v, n, err
}

func (s *Service) Redeem(ctx context.Context, userID uint, code string) (*contract.AccountView, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if userID == 0 || len(code) < 16 || len(code) > 80 {
		return nil, contract.ErrInvalid
	}
	card, err := s.store.CardByHash(hash(code), false)
	if err != nil {
		return nil, err
	}
	if card == nil {
		return nil, contract.ErrNotFound
	}
	if err = s.checkSource(ctx, card.OrderID); err != nil {
		return nil, err
	}
	err = s.store.WithinTransaction(func(tx contract.Store) error {
		if err := tx.LockUser(0); err != nil {
			return err
		}
		if err := tx.LockUser(userID); err != nil {
			return err
		}
		if card.OrderID != 0 {
			d, err := tx.Delivery(card.OrderID, true)
			if err != nil {
				return err
			}
			if d == nil || d.Revoked {
				return contract.ErrRefundBlocked
			}
		}
		c, err := tx.CardByHash(hash(code), true)
		if err != nil {
			return err
		}
		if c == nil {
			return contract.ErrNotFound
		}
		if c.Status == "redeemed" {
			return contract.ErrUsed
		}
		if c.Status != "active" {
			return contract.ErrInvalid
		}
		if c.FrozenUses > 0 || c.RefundedUses >= c.Uses {
			return contract.ErrRefundBlocked
		}
		now := s.now()
		if c.ExpiresAt != nil && !c.ExpiresAt.After(now) {
			return contract.ErrExpired
		}
		g := &domain.Grant{Source: fmt.Sprintf("card:%d", c.ID), UserID: userID, OrderID: c.OrderID, Uses: c.Uses, RefundedUses: c.RefundedUses, CreatedAt: now, UpdatedAt: now}
		if err = tx.CreateGrant(g); err != nil {
			return err
		}
		c.Status = "redeemed"
		c.RedeemedUserID = userID
		c.RedeemedAt = &now
		c.UpdatedAt = now
		if err = tx.SaveCard(c); err != nil {
			return err
		}
		return s.log(tx, fmt.Sprintf("card:%d:redeem", c.ID), "card_redeemed", userID, c.OrderID, "", c.Uses)
	})
	if err != nil {
		return nil, err
	}
	return s.Me(userID)
}

// DeliverPaidOrder grants a local entitlement only. It deliberately never buys
// a short-lived upstream number until the customer explicitly starts a lease.
func (s *Service) DeliverPaidOrder(ctx context.Context, orderID uint) (*contract.Delivery, error) {
	if s.orders == nil || orderID == 0 {
		return nil, contract.ErrInvalid
	}
	o, err := s.orders.ReadPaidOrder(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if o == nil {
		return nil, contract.ErrNotFound
	}
	if !o.Paid || o.Refunded || o.UserID == 0 {
		return nil, contract.ErrInvalid
	}
	matched := 0
	uses := 0
	mode := ""
	items := make([]contract.PaidItem, 0, len(o.Items))
	for _, item := range o.Items {
		offer, err := s.store.Offer(item.ProductID, item.SKUID)
		if err != nil {
			return nil, err
		}
		if offer == nil && item.Uses == 0 && item.Mode == "" {
			continue
		}
		// A valid immutable order snapshot is mandatory; current offer settings
		// must never change the number of uses owed on an already paid order.
		if item.Uses < 1 || item.Uses > 1000000 || item.Quantity < 1 || item.Quantity > 1000 || !validMode(item.Mode) {
			return nil, contract.ErrInvalid
		}
		matched++
		items = append(items, item)
		uses += item.Uses * item.Quantity
		if uses > 100000000 {
			return nil, contract.ErrInvalid
		}
		if mode == "" {
			mode = item.Mode
		} else if mode != item.Mode {
			mode = "mixed"
		}
	}
	if matched == 0 {
		return &contract.Delivery{Handled: false}, nil
	}
	if matched != len(o.Items) {
		return nil, contract.ErrInvalid
	}
	err = s.store.WithinTransaction(func(tx contract.Store) error {
		if err := tx.LockUser(0); err != nil {
			return err
		}
		if err := tx.LockUser(o.UserID); err != nil {
			return err
		}
		d, err := tx.Delivery(orderID, true)
		if err != nil {
			return err
		}
		if d != nil {
			if d.Revoked {
				return contract.ErrRefundBlocked
			}
			return nil
		}
		now := s.now()
		a, err := tx.Allocation(fmt.Sprintf("order:%d", orderID), true)
		if err != nil {
			return err
		}
		if a == nil {
			a = &domain.Allocation{Reference: fmt.Sprintf("order:%d", orderID), OrderID: orderID, UserID: o.UserID, Uses: uses, State: "committed", CreatedAt: now, UpdatedAt: now}
			if err = tx.HoldAllocation(a, now); err != nil {
				return err
			}
		} else {
			if a.State == "released" || a.Uses != uses || a.UserID != o.UserID || a.ReturnedUses != 0 {
				return contract.ErrConflict
			}
			a.State = "committed"
			a.UpdatedAt = now
			if err = tx.SaveAllocation(a); err != nil {
				return err
			}
		}
		d = &domain.Delivery{OrderID: orderID, UserID: o.UserID, Mode: mode, Uses: uses, CreatedAt: now, UpdatedAt: now}
		if err = tx.CreateDelivery(d); err != nil {
			return err
		}
		for idx, item := range items {
			if item.Mode == "direct" {
				g := &domain.Grant{Source: fmt.Sprintf("order:%d:item:%d", orderID, idx), UserID: o.UserID, OrderID: orderID, Uses: item.Uses * item.Quantity, CreatedAt: now, UpdatedAt: now}
				if err = tx.CreateGrant(g); err != nil {
					return err
				}
			} else {
				for n := 0; n < item.Quantity; n++ {
					card, _, err := s.makeCard("SMS", item.Uses, orderID)
					if err != nil {
						return err
					}
					if err = tx.CreateCard(card); err != nil {
						return err
					}
				}
			}
		}
		return s.log(tx, fmt.Sprintf("order:%d:deliver", orderID), "order_delivered", o.UserID, orderID, "", uses)
	})
	if err != nil {
		return nil, err
	}
	d, err := s.store.Delivery(orderID, false)
	if err != nil {
		return nil, err
	}
	if d == nil || d.UserID != o.UserID || d.Revoked {
		return nil, contract.ErrRefundBlocked
	}
	cards, err := s.store.CardsByOrder(orderID, false)
	if err != nil {
		return nil, err
	}
	out := &contract.Delivery{Handled: true, Mode: d.Mode, Uses: d.Uses, Codes: []string{}, URL: "/sms"}
	for _, card := range cards {
		code, err := appcrypto.Decrypt(s.encryptionKey, card.CodeEncrypted)
		if err != nil {
			return nil, err
		}
		out.Codes = append(out.Codes, code)
	}
	return out, nil
}

func (s *Service) CheckRefundAllowed(orderID uint) error {
	d, err := s.store.Delivery(orderID, false)
	if err != nil {
		return err
	}
	if d == nil || !d.Revoked {
		return contract.ErrRefundBlocked
	}
	return nil
}

// RevokeDeliveryForRefund must precede a monetary refund. Root refund handling
// must reject ordinary refunds for SMS products until this operation succeeds.
func (s *Service) RevokeDeliveryForRefund(ctx context.Context, orderID uint) error {
	d, err := s.store.Delivery(orderID, false)
	if err != nil {
		return err
	}
	if d == nil {
		if s.orders == nil || orderID == 0 {
			return contract.ErrInvalid
		}
		o, e := s.orders.ReadPaidOrder(ctx, orderID)
		if e != nil {
			return e
		}
		if o == nil || o.UserID == 0 {
			return contract.ErrNotFound
		}
		d = &domain.Delivery{OrderID: orderID, UserID: o.UserID, Revoked: true}
	}
	return s.store.WithinTransaction(func(tx contract.Store) error {
		if err := tx.LockUser(0); err != nil {
			return err
		}
		if err := tx.LockUser(d.UserID); err != nil {
			return err
		}
		locked, err := tx.Delivery(orderID, true)
		if err != nil {
			return err
		}
		if locked == nil {
			now := s.now()
			d.Revoked = true
			d.CreatedAt = now
			d.UpdatedAt = now
			if err = tx.CreateDelivery(d); err != nil {
				return err
			}
			return s.returnRevokedAllocation(tx, orderID)
		}
		if locked.Revoked {
			return s.returnRevokedAllocation(tx, orderID)
		}
		cards, err := tx.CardsByOrder(orderID, true)
		if err != nil {
			return err
		}
		for _, card := range cards {
			if card.Status == "redeemed" || card.FrozenUses > 0 {
				return contract.ErrRefundBlocked
			}
		}
		grants, err := tx.Grants(d.UserID, true)
		if err != nil {
			return err
		}
		for _, g := range grants {
			if g.OrderID == orderID && (g.ReservedUses > 0 || g.ChargedUses > 0 || g.FrozenUses > 0) {
				return contract.ErrRefundBlocked
			}
		}
		for i := range cards {
			cards[i].Status = "disabled"
			cards[i].RefundedUses = cards[i].Uses
			cards[i].UpdatedAt = s.now()
			if err = tx.SaveCard(&cards[i]); err != nil {
				return err
			}
		}
		for i := range grants {
			if grants[i].OrderID == orderID {
				grants[i].Revoked = true
				grants[i].RefundedUses = grants[i].Uses
				grants[i].UpdatedAt = s.now()
				if err = tx.SaveGrant(&grants[i]); err != nil {
					return err
				}
			}
		}
		locked.Revoked = true
		if err = s.returnRevokedAllocation(tx, orderID); err != nil {
			return err
		}
		locked.UpdatedAt = s.now()
		if err = tx.SaveDelivery(locked); err != nil {
			return err
		}
		return s.log(tx, fmt.Sprintf("order:%d:revoke", orderID), "delivery_revoked", locked.UserID, orderID, "", locked.Uses)
	})
}

func (s *Service) returnRevokedAllocation(tx contract.Store, orderID uint) error {
	a, err := tx.Allocation(fmt.Sprintf("order:%d", orderID), true)
	if err != nil || a == nil || a.ReturnedUses == a.Uses {
		return err
	}
	a.ReturnedUses = a.Uses
	a.UpdatedAt = s.now()
	return tx.SaveAllocation(a)
}
