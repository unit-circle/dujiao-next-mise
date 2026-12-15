package application

import (
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"time"
)

func onlineNumber(o *domain.NumberOrder) bool {
	return o != nil && (o.PaymentMethod == "alipay" || o.PaymentMethod == "wechat")
}

func (s *Service) refundNumber(tx contract.NumberStore, o *domain.NumberOrder) error {
	if onlineNumber(o) {
		o.Status = "refund_pending"
		return nil
	}
	amount, err := decimal.NewFromString(o.PriceCNY)
	if err != nil {
		return err
	}
	if err = s.wallet.ChangeServiceBalance(tx, wallet.ServiceBalanceInput{UserID: o.UserID, Reference: "sms:" + o.ID, Amount: money.FromDecimal(amount), Refund: true}); err != nil {
		return err
	}
	o.Status = "refunded"
	return nil
}

// WakeNumberPayment only schedules work. Payment callbacks never buy a number.
func (s *Service) WakeNumberPayment(user uint, id string) error {
	store, err := s.numberStore()
	if err != nil {
		return err
	}
	return store.WithinNumberTransaction(func(tx contract.NumberStore) error {
		if err := tx.LockUser(user); err != nil {
			return err
		}
		o, err := tx.NumberOrder(id, user, true)
		if err != nil {
			return err
		}
		if o == nil || !onlineNumber(o) {
			return contract.ErrNotFound
		}
		if o.Status == "cancelled" {
			o.Status = "pending_payment"
		}
		if o.Status != "pending_payment" {
			return nil
		}
		o.NextPollAt = s.now()
		return tx.SaveNumberOrder(o)
	})
}

func (s *Service) syncNumberPayment(o *domain.NumberOrder, cancel bool) (*domain.NumberOrder, error) {
	if s.numberPayments == nil {
		return o, contract.ErrDisabled
	}
	if o.Status != "pending_payment" && o.Status != "cancelled" {
		return s.settleNumberPayment(o)
	}
	// A stable commerce reference makes creation recoverable after a process crash.
	p, err := s.numberPayments.Ensure(o)
	if err != nil {
		return o, err
	}
	expired := o.PaymentExpiresAt == nil || !s.now().Before(*o.PaymentExpiresAt)
	if !p.Paid && !p.Closed && (cancel || o.CancelRequested || expired) {
		cancelErr := s.numberPayments.Cancel(o)
		p, err = s.numberPayments.Read(o)
		if err != nil {
			return o, err
		}
		if cancelErr != nil && !p.Paid && !p.Closed {
			return o, cancelErr
		}
	}
	store, err := s.numberStore()
	if err != nil {
		return o, err
	}
	err = store.WithinNumberTransaction(func(tx contract.NumberStore) error {
		if e := tx.LockUser(o.UserID); e != nil {
			return e
		}
		current, e := tx.NumberOrder(o.ID, o.UserID, true)
		if e != nil {
			return e
		}
		if current == nil {
			return contract.ErrNotFound
		}
		if current.Status == "pending_payment" || current.Status == "cancelled" {
			current.CommerceOrderNo = p.OrderNo
			late := expired
			if p.Paid && p.PaidAt != nil && current.PaymentExpiresAt != nil {
				late = p.PaidAt.After(*current.PaymentExpiresAt)
			}
			current.CancelRequested = current.CancelRequested || cancel || late || p.Closed
			if p.Refunded {
				current.Status = "refunded"
			} else if p.Paid {
				current.Status = "creating"
				if current.CancelRequested {
					current.Status = "refund_pending"
				}
			} else if p.Closed {
				current.Status = "cancelled"
				current.CancelRequested = true
			}
			current.NextPollAt = s.now().Add(10 * time.Second)
			if current.Status == "creating" {
				current.NextPollAt = s.now()
			}
			current.UpdatedAt = s.now()
			if e = tx.SaveNumberOrder(current); e != nil {
				return e
			}
		}
		o = current
		return nil
	})
	if err != nil {
		return o, err
	}
	return s.settleNumberPayment(o)
}

// Persisted refund_pending is proof of no purchase or an upstream refund. The
// regular order ledger performs the credit with one permanent idempotency key.
func (s *Service) settleNumberPayment(o *domain.NumberOrder) (*domain.NumberOrder, error) {
	if o.Status != "refund_pending" && (o.Status != "received" || o.PaymentSynced) {
		return o, nil
	}
	if s.numberPayments == nil {
		return o, contract.ErrDisabled
	}
	var settleErr error
	if o.Status == "refund_pending" {
		settleErr = s.numberPayments.Refund(o)
	} else {
		settleErr = s.numberPayments.Deliver(o)
	}
	store, err := s.numberStore()
	if err != nil {
		return o, err
	}
	err = store.WithinNumberTransaction(func(tx contract.NumberStore) error {
		if e := tx.LockUser(o.UserID); e != nil {
			return e
		}
		current, e := tx.NumberOrder(o.ID, o.UserID, true)
		if e != nil {
			return e
		}
		if current == nil {
			return contract.ErrNotFound
		}
		if current.Status == o.Status {
			current.NextPollAt = s.now().Add(30 * time.Second)
			if settleErr == nil {
				if current.Status == "refund_pending" {
					current.Status = "refunded"
				}
				current.PaymentSynced = true
			}
			current.UpdatedAt = s.now()
			if e = tx.SaveNumberOrder(current); e != nil {
				return e
			}
		}
		o = current
		return nil
	})
	if err != nil {
		return o, err
	}
	return o, settleErr
}
