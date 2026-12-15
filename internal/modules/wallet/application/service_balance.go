package application

import (
	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/shared/money"
	"strings"
	"time"
)

// ChangeServiceBalance must run in the same transaction as the service order.
// A refund requires the exact original debit, and each direction is idempotent.
func (s *Service) ChangeServiceBalance(tx contract.Transaction, in contract.ServiceBalanceInput) error {
	if tx == nil || tx.Wallets() == nil {
		return contract.ErrTransactionRequired
	}
	if in.UserID == 0 || !strings.HasPrefix(in.Reference, "sms:") || len(in.Reference) > 80 || !in.Amount.Decimal.IsPositive() || !in.Amount.Decimal.Equal(in.Amount.Decimal.Round(2)) {
		return contract.ErrInvalidAmount
	}
	r := tx.Wallets()
	a, err := ensureAccountForUpdate(r, in.UserID, time.Now())
	if err != nil {
		return err
	}
	ref, typ, direction := in.Reference+":pay", "sms_pay", constants.WalletTxnDirectionOut
	if in.Refund {
		original, e := r.GetTransactionByReference(ref)
		if e != nil {
			return e
		}
		if original == nil || original.UserID != in.UserID || original.Type != typ || !original.Amount.Decimal.Equal(in.Amount.Decimal) {
			return contract.ErrRefundExceeded
		}
		ref, typ, direction = in.Reference+":refund", "sms_refund", constants.WalletTxnDirectionIn
	}
	existing, err := r.GetTransactionByReference(ref)
	if err != nil {
		return err
	}
	if existing != nil {
		if existing.UserID != in.UserID || existing.Type != typ || !existing.Amount.Decimal.Equal(in.Amount.Decimal) {
			return contract.ErrInvalidAmount
		}
		return nil
	}
	before := a.Balance.Decimal
	after := before.Sub(in.Amount.Decimal)
	if in.Refund {
		after = before.Add(in.Amount.Decimal)
	}
	if after.IsNegative() {
		return contract.ErrInsufficientBalance
	}
	a.Balance, a.UpdatedAt = money.FromDecimal(after), time.Now()
	if err := r.UpdateAccount(a); err != nil {
		return err
	}
	return r.CreateTransaction(&domain.Transaction{UserID: in.UserID, Type: typ, Direction: direction, Amount: in.Amount, BalanceBefore: money.FromDecimal(before), BalanceAfter: a.Balance, Currency: "CNY", Reference: ref, Remark: in.Reference, CreatedAt: a.UpdatedAt, UpdatedAt: a.UpdatedAt})
}
