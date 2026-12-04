package application

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/dujiao-next/internal/constants"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	contract "github.com/dujiao-next/internal/modules/wallet/guestcash/contract"
	domain "github.com/dujiao-next/internal/modules/wallet/guestcash/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"net/mail"
	"strings"
	"time"
)

type Service struct{ creditor contract.WalletCreditor }

func New(creditor contract.WalletCreditor) *Service { return &Service{creditor: creditor} }
func normalizedEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 254 {
		return "", contract.ErrInvalid
	}
	return email, nil
}
func zero() money.Amount { return money.FromDecimal(decimal.Zero) }

func (s *Service) Record(repo contract.Repository, input contract.Evidence, now time.Time) (bool, error) {
	if repo == nil || input.PaymentID == 0 || input.OrderID == 0 || input.OrderUserID != 0 || input.TeamID != 0 || input.Status != constants.PaymentStatusSuccess || input.ExceptionCode != constants.PaymentExceptionUnderpaidSucceeded || input.PaidAt.IsZero() || strings.TrimSpace(input.ProviderRef) == "" {
		return false, contract.ErrInvalid
	}
	email, err := normalizedEmail(input.GuestEmail)
	if err != nil {
		return false, err
	}
	input.GuestEmail = email
	input.OrderCurrency = strings.ToUpper(strings.TrimSpace(input.OrderCurrency))
	input.PaymentCurrency = strings.ToUpper(strings.TrimSpace(input.PaymentCurrency))
	if input.OrderCurrency != "CNY" || input.PaymentCurrency != "CNY" || input.HasExchangeSnapshot {
		return false, contract.ErrUnsupported
	}
	amount, fee := input.PaymentAmount.Decimal, input.FeeAmount.Decimal
	if !amount.IsPositive() || !amount.Equal(amount.Round(2)) || fee.IsNegative() || !fee.Equal(fee.Round(2)) {
		return false, contract.ErrInvalid
	}
	net := amount
	switch input.FeePolicy {
	case constants.PaymentFeePolicyNone:
		if !fee.IsZero() {
			return false, contract.ErrInvalid
		}
	case constants.PaymentFeePolicyMerchantAbsorbed:
	case constants.PaymentFeePolicyCustomerSurcharge, constants.PaymentFeePolicyLegacyCustomerSurcharge:
		net = net.Sub(fee)
	default:
		return false, contract.ErrUnsupported
	}
	if !net.IsPositive() || !net.Equal(input.CoveredAmount.Decimal) || !net.LessThan(input.RequiredAmount.Decimal) {
		return false, contract.ErrInvalid
	}
	input.PaidAt = input.PaidAt.UTC()
	encoded, err := json.Marshal(input)
	if err != nil {
		return false, err
	}
	hash := sha256.Sum256(encoded)
	row := &domain.Credit{PaymentID: input.PaymentID, OrderID: input.OrderID, TenantID: input.TenantID, GuestEmail: email, Amount: money.FromDecimal(net), Currency: "CNY", Status: domain.Pending, PaymentAmount: input.PaymentAmount, PaymentCurrency: input.PaymentCurrency, FeeAmount: input.FeeAmount, FeePolicy: input.FeePolicy, ProviderRef: input.ProviderRef, PaymentPaidAt: input.PaidAt, EvidenceVersion: 1, EvidenceHash: hex.EncodeToString(hash[:]), CreatedAt: now.UTC(), UpdatedAt: now.UTC()}
	inserted, err := repo.Insert(row)
	if err != nil || inserted {
		return inserted, err
	}
	existing, err := repo.ByPayment(input.PaymentID)
	if err != nil {
		return false, err
	}
	if existing == nil || existing.EvidenceVersion != 1 || existing.EvidenceHash != row.EvidenceHash {
		return false, contract.ErrConflict
	}
	return false, nil
}

func (s *Service) PendingSummary(repo contract.Repository, scope contract.Scope) (contract.Summary, error) {
	result := contract.Summary{Amount: zero(), Currency: "CNY"}
	email, err := normalizedEmail(scope.Email)
	if repo == nil || scope.UserID == 0 || err != nil {
		return result, contract.ErrInvalid
	}
	scope.Email = email
	rows, err := repo.Pending(scope, nil, false)
	if err != nil {
		return result, err
	}
	for _, row := range rows {
		result.Amount = money.FromDecimal(result.Amount.Decimal.Add(row.Amount.Decimal))
		result.Entries++
	}
	return result, nil
}

// Claim must run after the caller verified OTP and locked the listed root
// orders in ascending ID order. They must belong to this email/tenant and be
// unowned or already reassigned to Scope.UserID in this same transaction.
func (s *Service) Claim(repo contract.Repository, walletTx walletcontract.Transaction, scope contract.Scope, lockedRootIDs []uint, now time.Time) (contract.ClaimResult, error) {
	result := contract.ClaimResult{Amount: zero(), Currency: "CNY"}
	email, err := normalizedEmail(scope.Email)
	if repo == nil || walletTx == nil || s.creditor == nil || scope.UserID == 0 || err != nil {
		return result, contract.ErrInvalid
	}
	scope.Email = email
	rows, err := repo.Pending(scope, lockedRootIDs, true)
	if err != nil {
		return result, err
	}
	for _, row := range rows {
		if row.EvidenceVersion != 1 || row.Currency != "CNY" || !row.Amount.Decimal.IsPositive() || !row.Amount.Decimal.Equal(row.Amount.Decimal.Round(2)) {
			return result, contract.ErrConflict
		}
		reference := fmt.Sprintf("payment:%d:underpaid_credit", row.PaymentID)
		existing, err := walletTx.Wallets().GetTransactionByReference(reference)
		if err != nil {
			return result, err
		}
		if existing != nil {
			if existing.UserID != scope.UserID || existing.OrderID == nil || *existing.OrderID != row.OrderID || existing.Type != constants.WalletTxnTypeOrderUnderpaidCredit || existing.Direction != constants.WalletTxnDirectionIn || existing.Currency != "CNY" || !existing.Amount.Decimal.Equal(row.Amount.Decimal) {
				return result, contract.ErrConflict
			}
		} else {
			_, existing, err = s.creditor.CreditInTransaction(walletTx, walletcontract.CreditInput{UserID: scope.UserID, Amount: row.Amount, Currency: "CNY", Type: constants.WalletTxnTypeOrderUnderpaidCredit, Reference: reference, Remark: "游客已付款项认领转入", OrderID: &row.OrderID})
			if err != nil {
				return result, err
			}
			result.Amount = money.FromDecimal(result.Amount.Decimal.Add(row.Amount.Decimal))
		}
		if existing == nil || existing.ID == 0 {
			return result, contract.ErrConflict
		}
		if err := repo.MarkClaimed(row.ID, scope.UserID, existing.ID, now.UTC()); err != nil {
			return result, err
		}
		result.Entries++
	}
	return result, nil
}

var _ contract.Recorder = (*Service)(nil)
