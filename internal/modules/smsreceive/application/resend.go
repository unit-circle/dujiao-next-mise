package application

import (
	"context"
	"errors"
	"time"

	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/google/uuid"
)

func eligibleResend(o *domain.NumberOrder) bool {
	return o != nil && o.Status == "received" && o.SMSCode != "" && o.ProviderID != "" && o.Phone != "" && o.ResendID == ""
}

func (s *Service) resendPrice(ctx context.Context, o *domain.NumberOrder) (contract.ResendProvider, *domain.NumberQuote, error) {
	if !eligibleResend(o) {
		return nil, nil, contract.ErrConflict
	}
	if s.currency != nil {
		if cur, e := s.currency(); e != nil || cur != "CNY" {
			return nil, nil, contract.ErrDisabled
		}
	}
	cfg, err := s.PricingSettings()
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Enabled || !cfg.APIKeySet || !cfg.Configured {
		return nil, nil, contract.ErrDisabled
	}
	provider, err := s.numberProvider()
	if err != nil {
		return nil, nil, err
	}
	p, ok := provider.(contract.ResendProvider)
	if !ok {
		return nil, nil, contract.ErrDisabled
	}
	raw, err := p.CheckResend(ctx, o.ProviderID)
	if err != nil {
		return nil, nil, err
	}
	cost, err := pricingDecimal(raw, true, 1000000)
	if err != nil {
		return nil, nil, contract.ErrUpstream
	}
	price := "0.00"
	if cost.IsPositive() {
		price, err = RetailPrice(cost.String(), cfg.ExchangeRate, "0")
		if err != nil {
			return nil, nil, err
		}
	}
	now := s.now()
	return p, &domain.NumberQuote{
		ID: uuid.NewString(), UserID: o.UserID, ResendOf: o.ID,
		ServiceID: o.ServiceID, ServiceName: o.ServiceName, PricingMode: o.PricingMode,
		CountryID: o.CountryID, CountryName: o.CountryName, CountryCode: o.CountryCode, PoolID: o.PoolID,
		CostUSD: cost.String(), ExchangeRate: cfg.ExchangeRate, MarkupCNY: "0", PriceCNY: price,
		CreatedAt: now, ExpiresAt: now.Add(30 * time.Second),
	}, nil
}

func (s *Service) QuoteResend(ctx context.Context, user uint, id string) (*domain.NumberQuote, error) {
	source, err := s.GetNumber(user, id)
	if err != nil {
		return nil, err
	}
	_, q, err := s.resendPrice(ctx, source)
	if err != nil {
		return nil, err
	}
	store, err := s.numberStore()
	if err != nil {
		return nil, err
	}
	return q, store.CreateNumberQuote(q)
}

// Each confirmed resend has its own ledger reference and immutable source.
// Only the request that committed the debit may call the non-idempotent endpoint.
func (s *Service) ConfirmResend(ctx context.Context, user uint, id, quote string) (*domain.NumberOrder, error) {
	if user == 0 || len(quote) != 36 || id == "" {
		return nil, contract.ErrInvalid
	}
	store, err := s.numberStore()
	if err != nil {
		return nil, err
	}
	q, err := store.NumberQuote(quote, user)
	if err != nil {
		return nil, err
	}
	if q == nil || q.ResendOf != id {
		return nil, contract.ErrNotFound
	}
	if existing, e := store.NumberOrderByQuote(quote, user); e != nil || existing != nil {
		return existing, e
	}
	if !s.now().Before(q.ExpiresAt) {
		return nil, contract.ErrQuoteExpired
	}
	source, err := s.GetNumber(user, id)
	if err != nil {
		return nil, err
	}
	p, current, err := s.resendPrice(ctx, source)
	if err != nil {
		return nil, err
	}
	if q.PriceCNY != current.PriceCNY || q.ExchangeRate != current.ExchangeRate || q.CostUSD != current.CostUSD {
		return nil, contract.ErrQuoteExpired
	}
	value, err := pricingDecimal(q.PriceCNY, true, 1000000000)
	if err != nil {
		return nil, err
	}
	var child *domain.NumberOrder
	var claimed bool
	err = store.WithinNumberTransaction(func(tx contract.NumberStore) error {
		if e := tx.LockUser(0); e != nil {
			return e
		}
		if e := tx.LockUser(user); e != nil {
			return e
		}
		var e error
		child, e = tx.NumberOrderByQuote(quote, user)
		if e != nil || child != nil {
			return e
		}
		cfg, e := tx.Settings()
		if e != nil {
			return e
		}
		if cfg == nil || !cfg.SMSPoolEnabled || cfg.SMSPoolKeyEncrypted == "" {
			return contract.ErrDisabled
		}
		if pricingSettings(cfg).ExchangeRate != q.ExchangeRate || !s.now().Before(q.ExpiresAt) {
			return contract.ErrQuoteExpired
		}
		locked, e := tx.NumberOrder(id, user, true)
		if e != nil {
			return e
		}
		if !eligibleResend(locked) || locked.ProviderID != source.ProviderID {
			return contract.ErrConflict
		}
		busy, e := tx.HasUnsettledNumberOrders(user)
		if e != nil {
			return e
		}
		if busy {
			return contract.ErrBusy
		}
		now := s.now()
		child = &domain.NumberOrder{
			ID: uuid.NewString(), UserID: user, QuoteID: q.ID, ResendOf: id, Phone: locked.Phone,
			ServiceID: q.ServiceID, ServiceName: q.ServiceName, PricingMode: q.PricingMode,
			CountryID: q.CountryID, CountryName: q.CountryName, CountryCode: q.CountryCode, PoolID: q.PoolID,
			PriceCNY: q.PriceCNY, CostUSD: q.CostUSD, PaymentMethod: "balance", Status: "creating",
			CreatedAt: now, UpdatedAt: now, AttemptedAt: &now, NextPollAt: now.Add(2 * time.Minute),
		}
		if value.IsPositive() {
			if e = s.wallet.ChangeServiceBalance(tx, wallet.ServiceBalanceInput{UserID: user, Reference: "sms:" + child.ID, Amount: money.FromDecimal(value)}); e != nil {
				return e
			}
		}
		claimed = true
		return tx.SaveNumberOrder(child)
	})
	if err != nil || !claimed {
		return child, err
	}

	callCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer stop()
	result, callErr := p.Resend(callCtx, source.ProviderID)
	err = store.WithinNumberTransaction(func(tx contract.NumberStore) error {
		if e := tx.LockUser(user); e != nil {
			return e
		}
		row, e := tx.NumberOrder(child.ID, user, true)
		if e != nil {
			return e
		}
		if row == nil {
			return contract.ErrNotFound
		}
		child = row
		if row.Status != "creating" {
			return nil
		}
		now := s.now()
		row.UpdatedAt = now
		row.ProviderCheckedAt = &now
		switch {
		case errors.Is(callErr, contract.ErrConflict):
			if e = s.releaseResend(tx, row); e != nil {
				return e
			}
		case callErr != nil || result == nil || result.ID == "":
			row.Status = "manual_review"
			row.ProviderError = "resend_unconfirmed"
		default:
			parent, e := tx.NumberOrder(id, user, true)
			if e != nil {
				return e
			}
			if !eligibleResend(parent) {
				return contract.ErrConflict
			}
			parent.ResendID = row.ID
			if e = tx.SaveNumberOrder(parent); e != nil {
				return e
			}
			row.ProviderID = result.ID
			row.ActualCostUSD = result.ChargeUSD
			row.Status = "waiting"
			row.NextPollAt = now.Add(10 * time.Second)
			if result.ChargeUSD != "" && result.ChargeUSD != q.CostUSD {
				// If the provider lowered its charge during submission, reverse
				// the exact debit and settle the lower amount in the same transaction.
				// A higher charge never increases the confirmed customer price.
				actual, e := pricingDecimal(result.ChargeUSD, true, 1000000)
				if e != nil {
					return e
				}
				expected, e := pricingDecimal(q.CostUSD, true, 1000000)
				if e != nil {
					return e
				}
				if actual.LessThan(expected) {
					revised := "0.00"
					if actual.IsPositive() {
						revised, e = RetailPrice(actual.String(), q.ExchangeRate, "0")
						if e != nil {
							return e
						}
					}
					if revised == row.PriceCNY {
						break
					}
					if e = s.refundNumber(tx, row); e != nil {
						return e
					}
					row.Status = "waiting"
					row.PriceCNY = revised
					if revised != "0.00" {
						adjusted, e := pricingDecimal(revised, false, 1000000000)
						if e != nil {
							return e
						}
						if e = s.wallet.ChangeServiceBalance(tx, wallet.ServiceBalanceInput{UserID: user, Reference: "sms:" + row.ID + ":adjusted", Amount: money.FromDecimal(adjusted)}); e != nil {
							return e
						}
					}
				}
			}
		}
		return tx.SaveNumberOrder(row)
	})
	return child, err
}

func (s *Service) releaseResend(tx contract.NumberStore, row *domain.NumberOrder) error {
	if row.PriceCNY == "0.00" {
		row.Status = "cancelled"
	} else {
		q, e := tx.NumberQuote(row.QuoteID, row.UserID)
		if e != nil {
			return e
		}
		if q == nil {
			return contract.ErrNotFound
		}
		if q.PriceCNY == row.PriceCNY {
			if e := s.refundNumber(tx, row); e != nil {
				return e
			}
		} else {
			adjusted, e := pricingDecimal(row.PriceCNY, false, 1000000000)
			if e != nil {
				return e
			}
			if e = s.wallet.ChangeServiceBalance(tx, wallet.ServiceBalanceInput{UserID: row.UserID, Reference: "sms:" + row.ID + ":adjusted", Amount: money.FromDecimal(adjusted), Refund: true}); e != nil {
				return e
			}
			row.Status = "refunded"
		}
	}
	parent, e := tx.NumberOrder(row.ResendOf, row.UserID, true)
	if e != nil {
		return e
	}
	if parent != nil && parent.ResendID == row.ID {
		parent.ResendID = ""
		return tx.SaveNumberOrder(parent)
	}
	return nil
}

func (s *Service) applyResendStatus(tx contract.NumberStore, row *domain.NumberOrder, status *contract.NumberStatus) error {
	switch status.Status {
	case "refunded":
		return s.releaseResend(tx, row)
	case "waiting":
		if !status.ExpiresAt.IsZero() {
			row.ExpiresAt = &status.ExpiresAt
		}
	case "received":
		source, e := tx.NumberOrder(row.ResendOf, row.UserID, false)
		if e != nil {
			return e
		}
		if source == nil {
			return contract.ErrNotFound
		}
		// A reused upstream ID may still return the previous delivery.
		if status.SMSCode != "" && (row.ProviderID != source.ProviderID || status.SMSCode != source.SMSCode) {
			row.Status = "received"
			row.SMSCode = status.SMSCode
			row.FullSMS = status.FullSMS
			return nil
		}
	}
	if s.now().Sub(row.CreatedAt) > 24*time.Hour || (row.ExpiresAt != nil && s.now().After(row.ExpiresAt.Add(5*time.Minute))) {
		row.Status = "manual_review"
		row.ProviderError = "resend_unconfirmed"
	}
	return nil
}
