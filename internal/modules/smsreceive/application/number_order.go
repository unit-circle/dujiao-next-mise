package application

import (
	"context"
	"errors"
	appcrypto "github.com/dujiao-next/internal/crypto"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"time"
)

func (s *Service) numberStore() (contract.NumberStore, error) {
	v, ok := s.store.(contract.NumberStore)
	if !ok || s.wallet == nil {
		return nil, contract.ErrDisabled
	}
	return v, nil
}
func (s *Service) numberProvider() (contract.NumberProvider, error) {
	c, err := s.store.Settings()
	if err != nil {
		return nil, err
	}
	if c == nil || c.SMSPoolKeyEncrypted == "" || s.numberProviderFactory == nil {
		return nil, contract.ErrDisabled
	}
	key, err := appcrypto.Decrypt(s.encryptionKey, c.SMSPoolKeyEncrypted)
	if err != nil {
		return nil, contract.ErrUpstream
	}
	p := s.numberProviderFactory(key)
	if p == nil {
		return nil, contract.ErrUpstream
	}
	return p, nil
}

// Price catalog requests are shared across users; no allocation happens here.
func (s *Service) NumberCountries(ctx context.Context) ([]contract.NumberCountry, error) {
	prices, cfg, _, err := s.numberPrices(ctx)
	if err != nil {
		return nil, err
	}
	v := []contract.NumberCountry{}
	positions := make(map[int]int)
	for _, p := range prices {
		price, e := RetailPrice(p.CostUSD, cfg.SMSPoolExchangeRate, cfg.SMSPoolMarkupCNY)
		if e != nil {
			return nil, contract.ErrUpstream
		}
		if i, exists := positions[p.CountryID]; exists {
			if decimal.RequireFromString(price).LessThan(decimal.RequireFromString(v[i].PriceCNY)) {
				v[i].PriceCNY = price
			}
			continue
		}
		positions[p.CountryID] = len(v)
		v = append(v, contract.NumberCountry{ID: p.CountryID, Name: p.CountryName, Code: p.CountryCode, PriceCNY: price})
	}
	return v, nil
}
func (s *Service) numberPrices(ctx context.Context) ([]contract.NumberPrice, *domain.Settings, contract.PricingProvider, error) {
	if s.currency != nil {
		currency, e := s.currency()
		if e != nil || currency != "CNY" {
			return nil, nil, nil, contract.ErrDisabled
		}
	}
	p, cfg, err := s.pricingProvider()
	if err != nil {
		return nil, nil, nil, err
	}
	if !cfg.SMSPoolEnabled || !pricingSettings(cfg).Configured {
		return nil, nil, nil, contract.ErrDisabled
	}
	s.pricesMu.Lock()
	defer s.pricesMu.Unlock()
	if s.pricesAt.IsZero() || s.now().Sub(s.pricesAt) >= 30*time.Second {
		rows, err := p.Prices(ctx)
		if err != nil {
			return nil, nil, nil, err
		}
		s.prices, s.pricesAt = rows, s.now()
	}
	return append([]contract.NumberPrice(nil), s.prices...), cfg, p, nil
}
func (s *Service) QuoteNumber(ctx context.Context, user uint, country int) (*domain.NumberQuote, error) {
	if user == 0 || country < 0 {
		return nil, contract.ErrInvalid
	}
	store, err := s.numberStore()
	if err != nil {
		return nil, err
	}
	prices, cfg, provider, err := s.numberPrices(ctx)
	if err != nil {
		return nil, err
	}
	var rec *contract.Recommendation
	var recommendedCost decimal.Decimal
	if country == 0 {
		var e error
		source, ok := provider.(contract.RecommendationProvider)
		if !ok {
			return nil, contract.ErrUpstream
		}
		rec, e = source.Recommendation(ctx)
		if e != nil {
			return nil, e
		}
		if rec == nil || rec.Stock <= 0 || rec.CountryID <= 0 {
			return nil, contract.ErrNotFound
		}
		recommendedCost, e = pricingDecimal(rec.CostUSD, false, 1000000)
		if e != nil {
			return nil, contract.ErrUpstream
		}
		country = rec.CountryID
	}
	var best *contract.NumberPrice
	for i := range prices {
		p := &prices[i]
		if p.CountryID != country {
			continue
		}
		cost, e := pricingDecimal(p.CostUSD, false, 1000000)
		if e != nil {
			return nil, contract.ErrUpstream
		}
		// The suggestion is country-level. Never silently change its price
		// when the current catalog lacks the corresponding quote.
		if rec != nil && !cost.Equal(recommendedCost) {
			continue
		}
		if best == nil {
			best = p
		} else {
			prev, _ := decimal.NewFromString(best.CostUSD)
			if cost.LessThan(prev) || (cost.Equal(prev) && (p.CountryID < best.CountryID || (p.CountryID == best.CountryID && p.PoolID < best.PoolID))) {
				best = p
			}
		}
	}
	if best == nil {
		return nil, contract.ErrNotFound
	}
	retail, err := RetailPrice(best.CostUSD, cfg.SMSPoolExchangeRate, cfg.SMSPoolMarkupCNY)
	if err != nil {
		return nil, err
	}
	q := &domain.NumberQuote{ID: uuid.NewString(), UserID: user, CountryID: best.CountryID, CountryName: best.CountryName, CountryCode: best.CountryCode, PoolID: best.PoolID, CostUSD: best.CostUSD, ExchangeRate: cfg.SMSPoolExchangeRate, MarkupCNY: cfg.SMSPoolMarkupCNY, PriceCNY: retail, CreatedAt: s.now(), ExpiresAt: s.now().Add(time.Minute)}
	if rec != nil {
		q.Stock = &rec.Stock
		q.SuccessRate = &rec.SuccessRate
		q.RateMeasured = rec.Measured
	}
	return q, store.CreateNumberQuote(q)
}
func (s *Service) BuyNumber(ctx context.Context, user uint, quote string) (*domain.NumberOrder, error) {
	return s.BuyNumberWithMethod(ctx, user, quote, "balance")
}
func (s *Service) BuyNumberWithMethod(ctx context.Context, user uint, quote, method string) (*domain.NumberOrder, error) {
	if method == "" {
		method = "balance"
	}
	if method != "balance" && method != "alipay" && method != "wechat" {
		return nil, contract.ErrInvalid
	}
	if method != "balance" && s.numberPayments == nil {
		return nil, contract.ErrDisabled
	}
	if s.currency != nil {
		currency, e := s.currency()
		if e != nil || currency != "CNY" {
			return nil, contract.ErrDisabled
		}
	}
	if user == 0 || len(quote) != 36 {
		return nil, contract.ErrInvalid
	}
	store, err := s.numberStore()
	if err != nil {
		return nil, err
	}
	var order *domain.NumberOrder
	err = store.WithinNumberTransaction(func(tx contract.NumberStore) error {
		// Shares the settings lock with key changes; freeze credentials until settlement.
		if e := tx.LockUser(0); e != nil {
			return e
		}
		if e := tx.LockUser(user); e != nil {
			return e
		}
		var e error
		order, e = tx.NumberOrderByQuote(quote, user)
		if e != nil || order != nil {
			return e
		}
		cfg, e := tx.Settings()
		if e != nil {
			return e
		}
		if cfg == nil || !cfg.SMSPoolEnabled || cfg.SMSPoolKeyEncrypted == "" {
			return contract.ErrDisabled
		}
		q, e := tx.NumberQuote(quote, user)
		if e != nil {
			return e
		}
		if q == nil || q.ResendOf != "" {
			return contract.ErrNotFound
		}
		if !s.now().Before(q.ExpiresAt) {
			return contract.ErrQuoteExpired
		}
		busy, e := tx.HasUnsettledNumberOrders(user)
		if e != nil {
			return e
		}
		if busy {
			return contract.ErrBusy
		}
		amount, e := decimal.NewFromString(q.PriceCNY)
		if e != nil {
			return contract.ErrInvalid
		}
		order = &domain.NumberOrder{ID: uuid.NewString(), UserID: user, QuoteID: q.ID, ServiceID: q.ServiceID, ServiceName: q.ServiceName, PricingMode: q.PricingMode, CountryID: q.CountryID, CountryName: q.CountryName, CountryCode: q.CountryCode, PoolID: q.PoolID, CostUSD: q.CostUSD, PriceCNY: q.PriceCNY, Status: "creating", CreatedAt: s.now(), UpdatedAt: s.now(), NextPollAt: s.now()}
		order.PaymentMethod = method
		if method == "balance" {
			if e := s.wallet.ChangeServiceBalance(tx, wallet.ServiceBalanceInput{UserID: user, Reference: "sms:" + order.ID, Amount: money.FromDecimal(amount)}); e != nil {
				return e
			}
		} else {
			order.Status = "pending_payment"
			deadline := s.now().Add(15 * time.Minute)
			order.PaymentExpiresAt = &deadline
		}
		return tx.SaveNumberOrder(order)
	})
	if err != nil {
		return nil, err
	}
	return s.RefreshNumber(ctx, user, order.ID, false)
}
func (s *Service) GetNumber(user uint, id string) (*domain.NumberOrder, error) {
	if user == 0 {
		return nil, contract.ErrInvalid
	}
	store, err := s.numberStore()
	if err != nil {
		return nil, err
	}
	v, err := store.NumberOrder(id, user, false)
	if err == nil && v == nil {
		err = contract.ErrNotFound
	}
	return v, err
}
func (s *Service) ListNumbers(user uint, page, size int) ([]domain.NumberOrder, int64, error) {
	store, err := s.numberStore()
	if err != nil {
		return nil, 0, err
	}
	return store.NumberOrders(user, page, size)
}
func finalNumber(status string) bool {
	return status == "received" || status == "refunded" || status == "manual_review" || status == "cancelled" || status == "refund_pending"
}

// RefreshNumber claims a short durable lease before network I/O. A crashed
// purchase retries the identical request only inside the upstream's 24h window.
func (s *Service) RefreshNumber(ctx context.Context, user uint, id string, cancel bool) (*domain.NumberOrder, error) {
	store, err := s.numberStore()
	if err != nil {
		return nil, err
	}
	initial, err := s.GetNumber(user, id)
	if err != nil {
		return nil, err
	}
	if onlineNumber(initial) {
		initial, err = s.syncNumberPayment(initial, cancel)
		if err != nil || initial.Status == "pending_payment" || finalNumber(initial.Status) {
			return initial, err
		}
	}
	var order *domain.NumberOrder
	var claimed, previouslyAttempted bool
	err = store.WithinNumberTransaction(func(tx contract.NumberStore) error {
		if e := tx.LockUser(user); e != nil {
			return e
		}
		var e error
		order, e = tx.NumberOrder(id, user, true)
		if e != nil {
			return e
		}
		if order == nil {
			return contract.ErrNotFound
		}
		if finalNumber(order.Status) {
			return nil
		}
		if order.ResendOf != "" {
			if cancel {
				return contract.ErrInvalid
			}
			// Never retry a resend as a new purchase, even after a crash.
			if order.ProviderID == "" {
				if !order.NextPollAt.After(s.now()) {
					order.Status = "manual_review"
					order.ProviderError = "resend_unconfirmed"
					return tx.SaveNumberOrder(order)
				}
				return nil
			}
		}
		alreadyCancelling := order.CancelRequested
		if cancel {
			order.CancelRequested = true
		}
		if order.BusyUntil.After(s.now()) || ((!cancel || alreadyCancelling) && order.NextPollAt.After(s.now())) {
			if cancel {
				return tx.SaveNumberOrder(order)
			}
			return nil
		}
		if order.CancelRequested && order.ProviderID == "" && order.AttemptedAt == nil {
			if e := s.refundNumber(tx, order); e != nil {
				return e
			}
			order.UpdatedAt = s.now()
			return tx.SaveNumberOrder(order)
		}
		if order.ProviderID == "" && order.AttemptedAt != nil && s.now().Sub(*order.AttemptedAt) >= 23*time.Hour {
			order.Status = "manual_review"
			return tx.SaveNumberOrder(order)
		}
		previouslyAttempted = order.AttemptedAt != nil
		if order.ProviderID == "" && order.AttemptedAt == nil {
			now := s.now()
			order.AttemptedAt = &now
		}
		// PostgreSQL stores timestamps at microsecond precision. Persist and
		// compare the same precision so an otherwise valid lease is not lost.
		order.BusyUntil = s.now().UTC().Truncate(time.Microsecond).Add(2 * time.Minute)
		order.NextPollAt = s.now().Add(30 * time.Second)
		claimed = true
		return tx.SaveNumberOrder(order)
	})
	if err != nil || !claimed {
		if err == nil && onlineNumber(order) {
			return s.settleNumberPayment(order)
		}
		return order, err
	}
	p, callErr := s.numberProvider()
	var purchased *contract.NumberResult
	var status *contract.NumberStatus
	var action string
	if callErr == nil {
		callCtx, stop := context.WithTimeout(ctx, 40*time.Second)
		defer stop()
		if order.ProviderID == "" {
			purchased, callErr = p.Purchase(callCtx, contract.NumberPurchase{ServiceID: order.ServiceID, PricingMode: order.PricingMode, CountryID: order.CountryID, PoolID: order.PoolID, MaxPriceUSD: order.CostUSD, Key: order.ID})
		} else {
			status, callErr = p.Check(callCtx, order.ProviderID)
			if order.ResendOf == "" && callErr == nil && status != nil && status.Status == "waiting" && order.Status != "code_pending" && (order.CancelRequested || (order.ExpiresAt != nil && !s.now().Before(*order.ExpiresAt))) {
				action, callErr = p.Cancel(callCtx, order.ProviderID)
			}
		}
	}
	err = store.WithinNumberTransaction(func(tx contract.NumberStore) error {
		if e := tx.LockUser(order.UserID); e != nil {
			return e
		}
		current, e := tx.NumberOrder(id, order.UserID, true)
		if e != nil {
			return e
		}
		if current == nil {
			return contract.ErrNotFound
		}
		if finalNumber(current.Status) {
			order = current
			return nil
		}
		// A newer worker owns the row if this lease has expired and been reclaimed.
		if !current.BusyUntil.Equal(order.BusyUntil) {
			order = current
			return nil
		}
		current.BusyUntil = time.Time{}
		current.UpdatedAt = s.now()
		current.NextPollAt = s.now().Add(10 * time.Second)
		refund := false
		checkedAt := s.now()
		current.ProviderCheckedAt = &checkedAt
		current.ProviderError = ""
		if callErr != nil {
			current.ProviderError = "upstream_unconfirmed"
			var rejected *contract.RejectedPurchase
			if order.ProviderID == "" && errors.As(callErr, &rejected) && (!previouslyAttempted || rejected.Replay) {
				refund = true
			} else {
				if order.ProviderID == "" {
					current.Status = "reconciling"
				}
				current.NextPollAt = s.now().Add(30 * time.Second)
				var providerErr *contract.ProviderError
				if errors.As(callErr, &providerErr) && providerErr.RetryAfterSeconds > 30 && providerErr.RetryAfterSeconds <= 3600 {
					current.NextPollAt = s.now().Add(time.Duration(providerErr.RetryAfterSeconds) * time.Second)
				}
			}
		} else if purchased != nil {
			current.ActualCostUSD = purchased.CostUSD
			current.ProviderStatus = "waiting"
			current.ProviderID = purchased.ID
			current.Phone = purchased.Phone
			current.ExpiresAt = &purchased.ExpiresAt
			current.Status = "waiting"
		} else if status != nil {
			current.ProviderStatus = status.Status
			if current.ResendOf != "" {
				if e := s.applyResendStatus(tx, current, status); e != nil {
					return e
				}
				order = current
				return tx.SaveNumberOrder(current)
			}
			switch status.Status {
			case "received":
				current.Status = "received"
				current.SMSCode = status.SMSCode
				current.FullSMS = status.FullSMS
			case "refunded":
				refund = true
			case "waiting":
				if action == "refunded" {
					current.ProviderStatus = "refunded"
					refund = true
				} else if action == "archived" {
					current.ProviderStatus = "received"
					current.Status = "code_pending"
					current.CancelRequested = false
				}
			}
		}
		if refund {
			if e := s.refundNumber(tx, current); e != nil {
				return e
			}
		}
		order = current
		return tx.SaveNumberOrder(current)
	})
	if err == nil && onlineNumber(order) {
		return s.settleNumberPayment(order)
	}
	return order, err
}
func (s *Service) ReconcileNumbers(ctx context.Context, limit int) error {
	store, err := s.numberStore()
	if err != nil {
		return nil
	}
	rows, err := store.DueNumberOrders(s.now(), limit)
	if err != nil {
		return err
	}
	var firstErr error
	for _, row := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err = s.RefreshNumber(ctx, row.UserID, row.ID, false); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
