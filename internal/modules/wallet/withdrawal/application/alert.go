package application

import (
	"context"
	contract "github.com/dujiao-next/internal/modules/wallet/withdrawal/contract"
	domain "github.com/dujiao-next/internal/modules/wallet/withdrawal/domain"
	"github.com/dujiao-next/internal/shared/money"
	"time"
)

func (s *Service) AlertPreference(ctx context.Context, uid uint) (*domain.UserState, error) {
	if uid == 0 {
		return nil, contract.ErrNotFound
	}
	return s.store.State(uid)
}
func (s *Service) SetAlertPreference(ctx context.Context, uid uint, enabled bool, threshold string) (*domain.UserState, error) {
	if uid == 0 {
		return nil, contract.ErrNotFound
	}
	amount, err := parseMoney(threshold)
	if err != nil || enabled && !amount.IsPositive() {
		return nil, contract.ErrInvalid
	}
	if enabled {
		if _, err = s.contact(ctx, uid); err != nil {
			return nil, err
		}
	}
	var result *domain.UserState
	err = s.store.WithinWithdrawal(func(tx contract.Transaction) error {
		state, e := tx.Withdrawals().StateForUpdate(uid)
		if e != nil {
			return e
		}
		// Toggling or changing the threshold cannot reset the delivery cooldown.
		state.AlertEnabled = enabled
		state.AlertThreshold = money.FromDecimal(amount)
		state.UpdatedAt = s.now()
		if e = tx.Withdrawals().SaveState(state); e != nil {
			return e
		}
		result = state
		return nil
	})
	return result, err
}

// CheckLowBalance is called by a bounded scheduler after startup. Tests inject a
// fake messenger; no message is sent merely by enabling a production migration.
func (s *Service) CheckLowBalance(ctx context.Context, uid uint) error {
	if s.messenger == nil {
		return nil
	}
	c, err := s.contact(ctx, uid)
	if err == contract.ErrEmail {
		return nil
	}
	if err != nil {
		return err
	}
	now := s.now()
	send := false
	balance, threshold := "", ""
	err = s.store.WithinWithdrawal(func(tx contract.Transaction) error {
		state, e := tx.Withdrawals().StateForUpdate(uid)
		if e != nil {
			return e
		}
		if !state.AlertEnabled {
			return nil
		}
		a, e := tx.Wallets().GetAccountByUserIDForUpdate(uid)
		if e != nil {
			return e
		}
		if a == nil {
			return nil
		}
		// A recharge can cross the threshold and be spent again between two
		// scheduler runs. Observe committed credits so that crossing is not lost.
		rows, e := tx.Withdrawals().FundingTransactions(uid)
		if e != nil {
			return e
		}
		changed := false
		for _, row := range rows {
			if row.ID <= state.AlertLastTransactionID {
				continue
			}
			state.AlertLastTransactionID = row.ID
			changed = true
			if row.Direction == "in" && row.BalanceAfter.Decimal.GreaterThanOrEqual(state.AlertThreshold.Decimal) {
				state.AlertArmed = true
			}
		}
		if a.Balance.Decimal.GreaterThanOrEqual(state.AlertThreshold.Decimal) {
			if !state.AlertArmed {
				state.AlertArmed = true
				changed = true
			}
			if changed {
				state.UpdatedAt = now
				return tx.Withdrawals().SaveState(state)
			}
			return nil
		}
		if !state.AlertArmed || state.AlertLastAttemptAt != nil && now.Sub(*state.AlertLastAttemptAt) < 24*time.Hour {
			if changed {
				state.UpdatedAt = now
				return tx.Withdrawals().SaveState(state)
			}
			return nil
		}
		state.AlertArmed = false
		state.AlertLastAttemptAt = &now
		state.UpdatedAt = now
		if e = tx.Withdrawals().SaveState(state); e != nil {
			return e
		}
		balance = a.Balance.String()
		threshold = state.AlertThreshold.String()
		send = true
		return nil
	})
	if err != nil || !send {
		return err
	}
	// Reservation commits before SMTP; parallel workers cannot send a duplicate.
	if err = s.messenger.SendWalletLowBalance(ctx, uid, c.Email, balance, threshold, "CNY", c.Locale); err != nil {
		return contract.ErrMail
	}
	return s.store.WithinWithdrawal(func(tx contract.Transaction) error {
		state, e := tx.Withdrawals().StateForUpdate(uid)
		if e != nil {
			return e
		}
		if state.AlertLastAttemptAt != nil && state.AlertLastAttemptAt.Equal(now) {
			state.AlertLastSentAt = &now
			return tx.Withdrawals().SaveState(state)
		}
		return nil
	})
}
func (s *Service) CheckLowBalances(ctx context.Context) error {
	var after uint
	var first error
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		ids, err := s.store.AlertUsers(after, 100)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return first
		}
		for _, uid := range ids {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := s.CheckLowBalance(ctx, uid); err != nil && first == nil {
				first = err
			}
			after = uid
		}
	}
}
