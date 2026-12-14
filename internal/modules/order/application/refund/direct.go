package refund

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	teamcontract "github.com/dujiao-next/internal/modules/accountteam/contract"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/shopspring/decimal"
)

// ErrDirectRefundReview indicates a business conflict, not a transient storage failure.
var ErrDirectRefundReview = errors.New("direct order refund needs review")

type directRefundChecks interface {
	HasConflictingAfterSales(childID, parentID uint) (bool, error)
}

func directRefundRemark(reason string) string {
	if reason == "ineligible" {
		return "直接交付已关闭，账号不符合要求，实付金额已退回余额"
	}
	return "直接交付已关闭，未完成交付，实付金额已退回余额"
}

// RefundReleasedDirectOrder settles a verified DIRECT release. Only the
// supplier reconciliation worker may create the pending marker. Neither the
// refund amount nor the recipient can be supplied by that worker or by HTTP.
func (s *Service) RefundReleasedDirectOrder(orderID uint, orderNo string) error {
	if orderID == 0 || strings.TrimSpace(orderNo) == "" {
		return ErrDirectRefundReview
	}
	if s == nil || s.orderStore == nil || s.wallets == nil {
		return ErrOrderFetchFailed
	}
	err := s.orderStore.WithinTransaction(func(tx ordercontract.Transaction) error {
		orders := tx.Orders()
		child, err := orders.GetByIDForUpdateWithChildren(orderID)
		if err != nil {
			return err
		}
		if child == nil || child.OrderNo != orderNo || child.ParentID == nil || *child.ParentID == 0 ||
			child.UserID == 0 || child.PaidAt == nil || child.CanceledAt != nil || child.Currency != "CNY" ||
			!child.TotalAmount.Decimal.IsPositive() || len(child.Children) != 0 || len(child.Items) != 1 ||
			child.Items[0].Quantity != 1 || child.Items[0].FulfillmentType != constants.FulfillmentTypeUpstream {
			return ErrDirectRefundReview
		}
		parent, err := orders.GetByIDForUpdate(*child.ParentID)
		if err != nil {
			return err
		}
		if parent == nil || parent.ParentID != nil || parent.UserID != child.UserID || parent.AccountTeamID != child.AccountTeamID ||
			parent.Currency != child.Currency || parent.PaidAt == nil || parent.CanceledAt != nil || parent.RefundedAmount.Decimal.IsNegative() {
			return ErrDirectRefundReview
		}

		reference := fmt.Sprintf("order:%d:direct_released", child.ID)
		existing, err := tx.Wallets().Wallets().GetTransactionByReference(reference)
		if err != nil {
			return err
		}
		amount := child.TotalAmount.Decimal.Round(2)
		if child.DirectClosureStatus == "credited" {
			payer, err := orderapp.TrustedWalletPayer(tx, child)
			if err != nil {
				return err
			}
			if child.Status != constants.OrderStatusRefunded || !child.RefundedAmount.Decimal.Equal(amount) ||
				!matchesRefundReceipt(existing, child, payer, amount) {
				return ErrDirectRefundReview
			}
			return nil
		}
		if child.DirectClosureStatus != "pending" || existing != nil || !child.RefundedAmount.Decimal.IsZero() ||
			(child.Status != constants.OrderStatusPaid && child.Status != constants.OrderStatusFulfilling) {
			return ErrDirectRefundReview
		}
		if err := checkDirectRefund(tx, child, parent); err != nil {
			return err
		}
		remark := directRefundRemark(child.DirectClosureReason)
		if _, _, err := s.creditWalletRefund(tx, *child, amount, reference, remark, time.Now()); err != nil {
			return err
		}
		return orders.UpdateFields(child.ID, map[string]interface{}{"direct_closure_status": "credited"})
	})
	if errors.Is(err, walletcontract.ErrRefundExceeded) || errors.Is(err, teamcontract.ErrConflict) || errors.Is(err, teamcontract.ErrForbidden) {
		return ErrDirectRefundReview
	}
	return err
}

func checkDirectRefund(tx ordercontract.Transaction, child, parent *orderdomain.Order) error {
	switch parent.Status {
	case constants.OrderStatusPaid, constants.OrderStatusFulfilling, constants.OrderStatusPartiallyDelivered, constants.OrderStatusPartiallyRefunded:
	default:
		return ErrDirectRefundReview
	}
	checks, ok := tx.(directRefundChecks)
	if !ok {
		return ErrDirectRefundReview
	}
	conflict, err := checks.HasConflictingAfterSales(child.ID, parent.ID)
	if err != nil {
		return err
	}
	if conflict {
		return ErrDirectRefundReview
	}
	ids := []uint{child.ID, parent.ID}
	for _, id := range ids {
		_, found, err := tx.Fulfillments().FindByOrderIDForUpdate(id)
		if err != nil {
			return err
		}
		if found {
			return ErrDirectRefundReview
		}
	}
	records, err := tx.Orders().ListRefundRecordsByOrderIDs(ids)
	if err != nil {
		return err
	}
	if len(records) != 0 {
		return ErrDirectRefundReview
	}
	return checkDirectFunding(tx, child, parent)
}

// Checkout allocates funds to the parent only. A child can show the entire
// amount as online even after a full wallet payment. Switching payment methods
// may also leave earlier pairs of debits and releases on the same parent.
func checkDirectFunding(tx ordercontract.Transaction, child, parent *orderdomain.Order) error {
	wallet, online := parent.WalletPaidAmount.Decimal, parent.OnlinePaidAmount.Decimal
	if wallet.IsNegative() || online.IsNegative() || !wallet.Add(online).Equal(parent.TotalAmount.Decimal) {
		return ErrDirectRefundReview
	}
	payer, err := orderapp.TrustedWalletPayer(tx, child)
	if err != nil {
		return err
	}
	repo := tx.Wallets().Wallets()
	n, err := repo.CountOrderTransactionsByType(child.ID, constants.WalletTxnTypeAdminRefund)
	if err != nil {
		return err
	}
	if n != 0 {
		return ErrDirectRefundReview
	}
	net := decimal.Zero
	for page := 1; ; page++ {
		rows, total, err := repo.ListTransactions(walletcontract.TransactionListFilter{OrderID: parent.ID, Page: page, PageSize: 50})
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.UserID != payer || row.Currency != parent.Currency || !row.Amount.Decimal.IsPositive() {
				return ErrDirectRefundReview
			}
			switch {
			case row.Type == constants.WalletTxnTypeOrderPay && row.Direction == constants.WalletTxnDirectionOut:
				net = net.Add(row.Amount.Decimal)
			case row.Type == constants.WalletTxnTypeOrderRefund && row.Direction == constants.WalletTxnDirectionIn:
				net = net.Sub(row.Amount.Decimal)
			default:
				return ErrDirectRefundReview
			}
		}
		if int64(page*50) >= total {
			break
		}
	}
	if !net.Equal(wallet) {
		return ErrDirectRefundReview
	}
	return nil
}
