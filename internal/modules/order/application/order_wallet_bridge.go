package application

import (
	teamcontract "github.com/dujiao-next/internal/modules/accountteam/contract"
	"time"

	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"

	walletapp "github.com/dujiao-next/internal/modules/wallet/application"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

// ApplyWalletBalance coordinates the order allocation update with the
// wallet debit in the caller's transaction. Wallet owns account movements;
// Order owns wallet_paid_amount and online_paid_amount.
func ApplyWalletBalance(
	wallets *walletapp.Service,
	tx ordercontract.Transaction,
	order *orderdomain.Order,
	useBalance bool,
) (decimal.Decimal, error) {
	if tx == nil {
		return decimal.Zero, ErrOrderUpdateFailed
	}
	if order == nil {
		return decimal.Zero, ErrOrderNotFound
	}
	if wallets == nil {
		return decimal.Zero, walletcontract.ErrAccountNotFound
	}

	payer, err := TrustedWalletPayer(tx, order)
	if err != nil {
		return decimal.Zero, err
	}
	amount, err := wallets.ApplyOrderBalance(tx.Wallets(), walletcontract.OrderBalanceInput{
		OrderID:          order.ID,
		UserID:           payer,
		TotalAmount:      order.TotalAmount,
		WalletPaidAmount: order.WalletPaidAmount,
		Currency:         order.Currency,
		UseBalance:       useBalance,
	})
	if err != nil {
		return decimal.Zero, err
	}
	deducted := amount.Decimal.Round(2)
	if !useBalance || order.WalletPaidAmount.Decimal.GreaterThan(decimal.Zero) || deducted.LessThanOrEqual(decimal.Zero) {
		return deducted, nil
	}

	now := time.Now()
	onlineAmount := normalizeOrderAmount(order.TotalAmount.Decimal.Sub(deducted))
	if err := tx.Orders().UpdateFields(order.ID, map[string]interface{}{
		"wallet_paid_amount": money.FromDecimal(deducted),
		"online_paid_amount": money.FromDecimal(onlineAmount),
		"updated_at":         now,
	}); err != nil {
		return decimal.Zero, ErrOrderUpdateFailed
	}
	order.WalletPaidAmount = money.FromDecimal(deducted)
	order.OnlinePaidAmount = money.FromDecimal(onlineAmount)
	order.UpdatedAt = now
	return deducted, nil
}

// ReleaseWalletBalance atomically claims the order allocation before
// asking Wallet to credit it back. This prevents duplicate credits while
// keeping the aggregate write in the owning context.
func ReleaseWalletBalance(
	wallets *walletapp.Service,
	tx ordercontract.Transaction,
	order *orderdomain.Order,
	transactionType string,
	remark string,
) (decimal.Decimal, error) {
	if tx == nil {
		return decimal.Zero, ErrOrderUpdateFailed
	}
	if order == nil || order.UserID == 0 || order.WalletPaidAmount.Decimal.LessThanOrEqual(decimal.Zero) {
		return decimal.Zero, nil
	}
	if wallets == nil {
		return decimal.Zero, walletcontract.ErrAccountNotFound
	}

	payer, err := TrustedWalletPayer(tx, order)
	if err != nil {
		return decimal.Zero, err
	}
	claimed := false
	amount, err := wallets.ReleaseOrderBalance(
		tx.Wallets(),
		walletcontract.OrderReleaseInput{
			OrderID:          order.ID,
			UserID:           payer,
			WalletPaidAmount: order.WalletPaidAmount,
			TotalAmount:      order.TotalAmount,
			Currency:         order.Currency,
			TransactionType:  transactionType,
			Remark:           remark,
		},
		func(now time.Time) (bool, error) {
			affected, updateErr := tx.Orders().UpdateFieldsWhereWalletPaid(order.ID, map[string]interface{}{
				"wallet_paid_amount": money.FromDecimal(decimal.Zero),
				"online_paid_amount": money.FromDecimal(order.TotalAmount.Decimal.Round(2)),
				"updated_at":         now,
			})
			if updateErr != nil {
				return false, ErrOrderUpdateFailed
			}
			claimed = affected > 0
			return claimed, nil
		},
	)
	if err != nil {
		return decimal.Zero, err
	}
	if claimed {
		order.WalletPaidAmount = money.FromDecimal(decimal.Zero)
		order.OnlinePaidAmount = money.FromDecimal(order.TotalAmount.Decimal.Round(2))
		order.UpdatedAt = time.Now()
	}
	return amount.Decimal.Round(2), nil
}

// TeamOrders requires a transaction-bound adapter only for explicitly marked
// team purchases. Legacy orders never depend on optional team tables.
func TeamOrders(tx ordercontract.Transaction) (teamcontract.OrderStore, error) {
	provider, ok := tx.(interface {
		TeamOrders() teamcontract.OrderStore
	})
	if !ok || provider.TeamOrders() == nil {
		return nil, teamcontract.ErrConflict
	}
	return provider.TeamOrders(), nil
}

// TrustedWalletPayer never trusts a payer supplied by HTTP or by the browser.
// Missing snapshots fail closed for team orders, including refunds/cancellation.
func TrustedWalletPayer(tx ordercontract.Transaction, order *orderdomain.Order) (uint, error) {
	if order == nil {
		return 0, ErrOrderNotFound
	}
	if order.AccountTeamID == 0 {
		return order.UserID, nil
	}
	teams, err := TeamOrders(tx)
	if err != nil {
		return 0, err
	}
	payer, err := teams.PayerForOrder(order.ID)
	if err != nil {
		return 0, err
	}
	if payer == 0 {
		return 0, teamcontract.ErrConflict
	}
	return payer, nil
}
