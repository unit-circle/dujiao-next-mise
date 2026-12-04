package application

import (
	"fmt"
	"github.com/dujiao-next/internal/modules/aftersales/contract"
	"github.com/dujiao-next/internal/modules/aftersales/domain"
	"strings"
)

// Cash only records an operator's separately completed transfer. No payment
// provider is called. It is restricted to one credited after-sales refund.
func (s *Service) Cash(admin, id uint, in contract.CashInput) (*domain.Request, error) {
	if admin == 0 {
		return nil, contract.ErrNotFound
	}
	in.Recipient = strings.TrimSpace(in.Recipient)
	in.PayoutReference = strings.TrimSpace(in.PayoutReference)
	in.Note = strings.TrimSpace(in.Note)
	if len([]rune(in.Recipient)) > 200 || len([]rune(in.PayoutReference)) > 180 || len([]rune(in.Note)) > 500 || strings.ContainsAny(in.PayoutReference, "\r\n\x00") {
		return nil, contract.ErrInvalid
	}
	var out *domain.Request
	e := s.store.WithinTransaction(func(tx contract.Store) error {
		r, e := tx.Get(id, true)
		if e != nil {
			return e
		}
		if r == nil {
			return contract.ErrNotFound
		}
		out = r
		if r.Status != "refunded" || r.WalletUserID == 0 {
			return contract.ErrConflict
		}
		if in.Action == "freeze" && r.CashStatus == "frozen" {
			if r.CashChannel != in.Channel || r.CashRecipient != in.Recipient {
				return contract.ErrConflict
			}
			return nil
		}
		if in.Action == "paid" && r.CashStatus == "paid" {
			if r.PayoutReference != in.PayoutReference {
				return contract.ErrConflict
			}
			return nil
		}
		if in.Action == "cancel" && r.CashStatus == "canceled" {
			return nil
		}
		ledger := tx.Cash()
		if ledger == nil {
			return contract.ErrConflict
		}
		b, e := ledger.Lock(r.WalletUserID, r.Currency)
		if e != nil {
			return e
		}
		if b == nil || b.Currency != r.Currency {
			return contract.ErrFunds
		}
		value, e := amount(r.ApprovedAmount)
		if e != nil || !value.IsPositive() {
			return contract.ErrInvalid
		}
		balance, e := amount(b.Balance)
		if e != nil {
			return e
		}
		frozen, e := amount(b.Frozen)
		if e != nil {
			return e
		}
		before := b.Balance
		direction := "out"
		switch in.Action {
		case "freeze":
			if r.CashStatus != "none" && r.CashStatus != "canceled" {
				return contract.ErrConflict
			}
			if (in.Channel != "wechat" && in.Channel != "alipay") || in.Recipient == "" {
				return contract.ErrInvalid
			}
			proven, e := amount(b.Withdrawable)
			if e != nil || balance.LessThan(value) || proven.LessThan(value) {
				return contract.ErrFunds
			}
			balance = balance.Sub(value)
			frozen = frozen.Add(value)
			r.CashAttempt++
			r.CashStatus = "frozen"
			r.CashChannel = in.Channel
			r.CashRecipient = in.Recipient
			r.CashAmount = r.ApprovedAmount
			r.CashAdmin = admin
		case "paid":
			if r.CashStatus != "frozen" || r.CashAdmin != admin || in.PayoutReference == "" {
				return contract.ErrConflict
			}
			if frozen.LessThan(value) {
				return contract.ErrFunds
			}
			frozen = frozen.Sub(value)
			r.CashStatus = "paid"
			r.PayoutReference = in.PayoutReference
			direction = "settlement"
		case "cancel":
			if r.CashStatus != "frozen" || r.CashAdmin != admin {
				return contract.ErrConflict
			}
			if frozen.LessThan(value) {
				return contract.ErrFunds
			}
			frozen = frozen.Sub(value)
			balance = balance.Add(value)
			r.CashStatus = "canceled"
			direction = "in"
		default:
			return contract.ErrInvalid
		}
		b.Balance = balance.StringFixed(2)
		b.Frozen = frozen.StringFixed(2)
		r.UpdatedAt = s.now()
		if e = ledger.Save(b, s.now()); e != nil {
			return e
		}
		suffix := in.Action
		if suffix == "cancel" {
			suffix = "release"
		}
		if e = ledger.Record(contract.Movement{UserID: r.WalletUserID, OrderID: r.OrderID, AdminID: admin, Amount: value.StringFixed(2), Before: before, After: b.Balance, Currency: r.Currency, Reference: fmt.Sprintf("aftersales:%d:cash:%d:%s", r.ID, r.CashAttempt, suffix), Kind: "withdraw_" + suffix, Direction: direction, At: s.now()}); e != nil {
			return e
		}
		if e = tx.SaveCase(r); e != nil {
			return e
		}
		return tx.Audit(&domain.Audit{RequestID: r.ID, AdminID: admin, Action: "cash_" + in.Action, Note: in.Note, CreatedAt: s.now()})
	})
	return out, e
}
