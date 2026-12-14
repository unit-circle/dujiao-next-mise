package refund

import (
	"fmt"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"

	orderapp "github.com/dujiao-next/internal/modules/order/application"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
)

// AdminRefundToWalletInput describes an order refund whose settlement target
// is the registered user's wallet.
type AdminRefundToWalletInput struct {
	OrderID uint
	Amount  money.Amount
	Remark  string
	// IdempotencyKey is set only by the trusted after-sales worker.
	IdempotencyKey string
}

// AdminRefundToWallet executes the order refund workflow and delegates only
// the account credit to Wallet. Order state, refund records, affiliate
// reversals, and reseller accounting remain owned by the order context.
func (s *Service) AdminRefundToWallet(
	input AdminRefundToWalletInput,
) (*orderdomain.Order, *walletdomain.Transaction, *orderdomain.OrderRefundRecord, error) {
	if input.OrderID == 0 {
		return nil, nil, nil, ErrOrderNotFound
	}
	amount := input.Amount.Decimal.Round(2)
	if amount.LessThanOrEqual(decimal.Zero) {
		return nil, nil, nil, walletcontract.ErrInvalidAmount
	}
	if s == nil || s.wallets == nil {
		return nil, nil, nil, walletcontract.ErrAccountNotFound
	}
	if s.orderStore == nil {
		return nil, nil, nil, ErrOrderFetchFailed
	}
	if input.IdempotencyKey == "" {
		if err := s.checkEntitlementRefundAllowed(input.OrderID); err != nil {
			return nil, nil, nil, err
		}
	} else {
		guard, ok := s.entitlementRefundGuard.(ApprovedEntitlementRefundGuard)
		if !ok || !strings.HasPrefix(input.IdempotencyKey, "aftersales:") || len(input.IdempotencyKey) > 100 {
			return nil, nil, nil, ErrOrderStatusInvalid
		}
		if err := guard.CheckApprovedRefund(input.OrderID, input.IdempotencyKey, input.Amount); err != nil {
			return nil, nil, nil, err
		}
	}

	remark := strings.TrimSpace(input.Remark)
	reference := fmt.Sprintf("order:%d:admin_refund:%d", input.OrderID, time.Now().UnixNano())
	if input.IdempotencyKey != "" {
		reference = input.IdempotencyKey
	}
	var (
		transactionResult  *walletdomain.Transaction
		refundRecordResult *orderdomain.OrderRefundRecord
	)

	config := settingsapp.DefaultOrderRefundConfig()
	if s.settingService != nil {
		loaded, err := s.settingService.GetOrderRefundConfig()
		if err != nil {
			return nil, nil, nil, err
		}
		config = loaded
	}

	err := s.orderStore.WithinTransaction(func(tx ordercontract.Transaction) error {
		orderRepository := tx.Orders()
		locked, err := orderRepository.GetByIDForUpdate(input.OrderID)
		if err != nil {
			return err
		}
		if locked == nil {
			return ErrOrderNotFound
		}
		order := *locked
		if input.IdempotencyKey != "" {
			existing, err := tx.Wallets().Wallets().GetTransactionByReference(reference)
			if err != nil {
				return err
			}
			if existing != nil {
				payer, err := orderapp.TrustedWalletPayer(tx, &order)
				if err != nil {
					return err
				}
				if !matchesRefundReceipt(existing, &order, payer, amount) {
					return ErrOrderStatusInvalid
				}
				transactionResult = existing
				return nil
			}
		}
		if order.UserID == 0 {
			return walletcontract.ErrNotSupportedForGuest
		}
		if order.PaidAt == nil {
			return ErrOrderStatusInvalid
		}
		now := time.Now()
		if input.IdempotencyKey == "" && settingsapp.IsOrderRefundWindowExpired(order.CreatedAt, order.PaidAt, config.MaxRefundDays, now) {
			return ErrOrderRefundExpired
		}
		transactionResult, refundRecordResult, err = s.creditWalletRefund(tx, order, amount, reference, remark, now)
		return err
	})
	if err != nil {
		return nil, nil, nil, err
	}

	order, err := s.orderStore.GetByID(input.OrderID)
	if err != nil {
		return nil, nil, nil, ErrOrderFetchFailed
	}
	if order == nil {
		return nil, nil, nil, ErrOrderNotFound
	}
	return order, transactionResult, refundRecordResult, nil
}

func matchesRefundReceipt(receipt *walletdomain.Transaction, order *orderdomain.Order, payer uint, amount decimal.Decimal) bool {
	return receipt != nil && receipt.OrderID != nil && *receipt.OrderID == order.ID &&
		receipt.UserID == payer && receipt.Amount.Decimal.Equal(amount) && receipt.Currency == order.Currency &&
		receipt.Type == constants.WalletTxnTypeAdminRefund && receipt.Direction == constants.WalletTxnDirectionIn
}

// creditWalletRefund requires the caller to lock the order and validate the
// refund authorization and reference in this transaction before settlement.
func (s *Service) creditWalletRefund(
	tx ordercontract.Transaction, order orderdomain.Order, amount decimal.Decimal,
	reference, remark string, now time.Time,
) (*walletdomain.Transaction, *orderdomain.OrderRefundRecord, error) {
	orderRepository := tx.Orders()
	walletRemark := remark
	if walletRemark == "" {
		walletRemark = "管理员退款到余额"
	}
	if order.TotalAmount.Decimal.LessThanOrEqual(decimal.Zero) {
		return nil, nil, ErrOrderStatusInvalid
	}
	refundedBefore := order.RefundedAmount.Decimal.Round(2)
	refundable := order.TotalAmount.Decimal.Sub(refundedBefore).Round(2)
	if amount.GreaterThan(refundable) {
		return nil, nil, walletcontract.ErrRefundExceeded
	}
	if err := reserveParentRefund(orderRepository, &order, amount, now); err != nil {
		return nil, nil, err
	}

	payer, err := orderapp.TrustedWalletPayer(tx, &order)
	if err != nil {
		return nil, nil, err
	}
	_, transaction, err := s.wallets.CreditInTransaction(
		tx.Wallets(),
		walletcontract.CreditInput{
			UserID:    payer,
			Amount:    money.FromDecimal(amount),
			Currency:  order.Currency,
			Type:      constants.WalletTxnTypeAdminRefund,
			Reference: reference,
			Remark:    walletRemark,
			OrderID:   &order.ID,
		},
	)
	if err != nil {
		return nil, nil, err
	}

	newRefunded := refundedBefore.Add(amount).Round(2)
	updates := map[string]interface{}{
		"refunded_amount": money.FromDecimal(newRefunded),
		"updated_at":      now,
	}
	markRefunded := newRefunded.GreaterThanOrEqual(order.TotalAmount.Decimal.Round(2))
	if markRefunded {
		updates["status"] = constants.OrderStatusRefunded
	} else {
		updates["status"] = constants.OrderStatusPartiallyRefunded
	}
	if err := orderRepository.UpdateFields(order.ID, updates); err != nil {
		return nil, nil, ErrOrderUpdateFailed
	}
	if order.ParentID == nil {
		targetStatus := constants.OrderStatusPartiallyRefunded
		if markRefunded {
			targetStatus = constants.OrderStatusRefunded
		}
		if err := applyParentRefundChildStatusUpdates(orderRepository, order.ID, targetStatus, now); err != nil {
			return nil, nil, ErrOrderUpdateFailed
		}
	} else if _, err := orderapp.SyncParentStatus(orderRepository, *order.ParentID, now); err != nil {
		return nil, nil, ErrOrderUpdateFailed
	}
	if s.affiliateRefund != nil {
		if err := s.affiliateRefund.HandleOrderRefunded(
			tx.Affiliates(),
			&order,
			amount,
			refundedBefore,
			"order_refunded_to_wallet",
		); err != nil {
			return nil, nil, err
		}
	}

	currency := strings.ToUpper(strings.TrimSpace(order.Currency))
	if currency == "" {
		currency = "CNY"
	}
	record := &orderdomain.OrderRefundRecord{
		UserID:                   order.UserID,
		GuestEmail:               order.GuestEmail,
		OrderID:                  order.ID,
		Type:                     constants.OrderRefundTypeWallet,
		Amount:                   money.FromDecimal(amount),
		PaymentFeeRefunded:       false,
		PaymentFeeRefundedAmount: money.FromDecimal(decimal.Zero),
		Currency:                 currency,
		Remark:                   remark,
		CreatedAt:                now,
		UpdatedAt:                now,
	}
	if err := orderRepository.CreateRefundRecord(record); err != nil {
		return nil, nil, ErrRefundRecordCreateFailed
	}
	if s.resellerAccounting != nil {
		if err := s.resellerAccounting.HandleRefundDeduct(tx.ResellerAccounting(), &order, record, refundedBefore); err != nil {
			return nil, nil, err
		}
	}
	if err := orderRepository.ApplyOrderRefund(order.UserID, amount); err != nil {
		return nil, nil, err
	}
	return transaction, record, nil
}
