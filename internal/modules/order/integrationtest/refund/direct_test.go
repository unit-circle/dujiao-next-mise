package refund_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	teamdomain "github.com/dujiao-next/internal/modules/accountteam/domain"
	afterdomain "github.com/dujiao-next/internal/modules/aftersales/domain"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	"github.com/dujiao-next/internal/modules/order/application/refund"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	orderstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	"github.com/dujiao-next/internal/modules/order/transport/presenter"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	procurementapp "github.com/dujiao-next/internal/modules/procurement/application"
	pc "github.com/dujiao-next/internal/modules/procurement/contract"
	procurementdomain "github.com/dujiao-next/internal/modules/procurement/domain"
	procurementstore "github.com/dujiao-next/internal/modules/procurement/infrastructure/gormstore"
	"github.com/dujiao-next/internal/modules/procurement/infrastructure/orderreader"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/queue"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/hibiken/asynq"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

func setupDirectRefund(t *testing.T) (*refund.Service, *gorm.DB, *orderdomain.Order, *orderdomain.Order) {
	t.Helper()
	return setupDirectRefundAmount(t, decimal.RequireFromString("119.59"))
}

func setupDirectRefundAmount(t *testing.T, amount decimal.Decimal) (*refund.Service, *gorm.DB, *orderdomain.Order, *orderdomain.Order) {
	t.Helper()
	svc, db := setupOrderRefundWalletTest(t)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	requireDirectDB(t, db.AutoMigrate(&afterdomain.Request{}, &teamdomain.Purchase{}))
	createTestUser(t, db, 71)
	parent := createTestOrder(t, db, 71, "DIRECT", amount)
	now := time.Now()
	parent.PaidAt = &now
	parent.Status = constants.OrderStatusPaid
	requireDirectDB(t, db.Save(parent).Error)
	child := createTestChildOrderWithFulfillmentType(t, db, parent, "DIRECT-01", constants.OrderStatusFulfilling, parent.TotalAmount.Decimal, constants.FulfillmentTypeUpstream, false)
	requireDirectDB(t, db.Model(child).Updates(map[string]any{"direct_closure_status": "pending", "original_amount": 125}).Error)
	return svc, db, parent, child
}

func TestReleasedDirectOrderReconcilesParentWalletPayment(t *testing.T) {
	for _, switched := range []bool{false, true} {
		t.Run(fmt.Sprintf("previous_wallet_release=%t", switched), func(t *testing.T) {
			paid := decimal.NewFromInt(120)
			svc, db, parent, child := setupDirectRefundAmount(t, paid)
			requireDirectDB(t, db.Model(child).Update("status", constants.OrderStatusPaid).Error)
			start := decimal.NewFromInt(500)
			account := walletdomain.Account{UserID: parent.UserID, Balance: money.FromDecimal(start)}
			requireDirectDB(t, db.Create(&account).Error)
			wallets := walletServiceForTest(db)
			requireDirectDB(t, db.Transaction(func(dbtx *gorm.DB) error {
				tx := orderstore.UseTransaction(dbtx, strings.Repeat("x", 32))
				if switched {
					if _, err := orderapp.ApplyWalletBalance(wallets, tx, parent, true); err != nil {
						return err
					}
					if _, err := orderapp.ReleaseWalletBalance(wallets, tx, parent, constants.WalletTxnTypeOrderRefund, "test"); err != nil {
						return err
					}
				}
				_, err := orderapp.ApplyWalletBalance(wallets, tx, parent, true)
				return err
			}))
			payment := paymentdomain.Payment{OrderID: parent.ID, Status: constants.PaymentStatusSuccess, ProviderType: constants.PaymentProviderWallet,
				Amount: parent.TotalAmount, Currency: parent.Currency, PaidAt: parent.PaidAt}
			requireDirectDB(t, db.Create(&payment).Error)
			requireDirectDB(t, db.First(&account, account.ID).Error)
			if !account.Balance.Decimal.Equal(start.Sub(paid)) || !parent.WalletPaidAmount.Decimal.Equal(paid) ||
				!parent.OnlinePaidAmount.Decimal.IsZero() || !child.OnlinePaidAmount.Decimal.Equal(paid) || !child.WalletPaidAmount.Decimal.IsZero() {
				t.Fatal("fixture must allocate the debit on the parent only")
			}
			for range 2 {
				requireDirectDB(t, svc.RefundReleasedDirectOrder(child.ID, child.OrderNo))
			}
			requireDirectDB(t, db.First(parent, parent.ID).Error)
			requireDirectDB(t, db.First(child, child.ID).Error)
			requireDirectDB(t, db.First(&account, account.ID).Error)
			requireDirectDB(t, db.First(&payment, payment.ID).Error)
			requireDirectCount(t, db, &orderdomain.OrderRefundRecord{}, 1)
			requireDirectCount(t, db.Where("order_id = ? AND type = ?", child.ID, constants.WalletTxnTypeAdminRefund), &walletdomain.Transaction{}, 1)
			if !account.Balance.Decimal.Equal(start) || payment.Status != constants.PaymentStatusSuccess ||
				parent.Status != constants.OrderStatusRefunded || child.Status != constants.OrderStatusRefunded ||
				!child.RefundedAmount.Decimal.Equal(paid) || !parent.RefundedAmount.Decimal.Equal(paid) ||
				!parent.WalletPaidAmount.Decimal.Equal(paid) || !child.OnlinePaidAmount.Decimal.Equal(paid) || child.DirectClosureStatus != "credited" {
				t.Fatal("refund failed to restore the wallet once or changed original payment evidence")
			}
		})
	}
}

func requireDirectDB(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func requireDirectCount(t *testing.T, db *gorm.DB, model any, want int64) {
	t.Helper()
	var count int64
	requireDirectDB(t, db.Model(model).Count(&count).Error)
	if count != want {
		t.Fatalf("%T count=%d, want %d", model, count, want)
	}
}

func TestReleasedDirectOrderCreditsTeamPayerOnce(t *testing.T) {
	svc, db, parent, child := setupDirectRefund(t)
	requireDirectDB(t, db.Model(child).Update("direct_closure_reason", "ineligible").Error)
	createTestUser(t, db, 72)
	requireDirectDB(t, db.Model(&orderdomain.Order{}).Where("id IN ?", []uint{parent.ID, child.ID}).Update("account_team_id", 9).Error)
	requireDirectDB(t, db.Create(&teamdomain.Purchase{OrderID: parent.ID, TeamID: 9, MemberID: 7,
		ActorUserID: child.UserID, PayerOwnerID: 72, Currency: "CNY", ReservedAmount: parent.TotalAmount}).Error)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if err := svc.RefundReleasedDirectOrder(child.ID, child.OrderNo); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	requireDirectCount(t, db, &walletdomain.Account{}, 1)
	requireDirectCount(t, db, &walletdomain.Transaction{}, 1)
	requireDirectCount(t, db, &orderdomain.OrderRefundRecord{}, 1)
	requireDirectCount(t, db, &afterdomain.Request{}, 0)
	var account walletdomain.Account
	var receipt walletdomain.Transaction
	var record orderdomain.OrderRefundRecord
	requireDirectDB(t, db.First(&account).Error)
	requireDirectDB(t, db.First(&receipt).Error)
	requireDirectDB(t, db.First(&record).Error)
	if account.UserID != 72 || !account.Balance.Decimal.Equal(parent.TotalAmount.Decimal) || receipt.UserID != 72 ||
		receipt.Reference != fmt.Sprintf("order:%d:direct_released", child.ID) || receipt.OrderID == nil || *receipt.OrderID != child.ID ||
		receipt.Currency != "CNY" || !receipt.Amount.Decimal.Equal(parent.TotalAmount.Decimal) || receipt.Direction != constants.WalletTxnDirectionIn ||
		record.OrderID != child.ID || !record.Amount.Decimal.Equal(receipt.Amount.Decimal) || record.Remark != receipt.Remark ||
		!strings.Contains(record.Remark, "直接交付已关闭") || !strings.Contains(record.Remark, "账号不符合要求") {
		t.Fatal("invalid direct wallet credit or refund receipt")
	}
	for _, id := range []uint{child.ID, parent.ID} {
		var updated orderdomain.Order
		requireDirectDB(t, db.First(&updated, id).Error)
		if updated.Status != constants.OrderStatusRefunded || !updated.RefundedAmount.Decimal.Equal(parent.TotalAmount.Decimal) ||
			(id == child.ID && updated.DirectClosureStatus != "credited") {
			t.Fatalf("wrong state for order %d", id)
		}
	}
	requireDirectDB(t, db.Model(&receipt).Update("direction", constants.WalletTxnDirectionOut).Error)
	if err := svc.RefundReleasedDirectOrder(child.ID, child.OrderNo); !errors.Is(err, refund.ErrDirectRefundReview) {
		t.Fatalf("corrupt credit receipt accepted: %v", err)
	}
}

func TestReleasedDirectOrderOnlyRefundsFailedLine(t *testing.T) {
	svc, db, parent, child := setupDirectRefund(t)
	requireDirectDB(t, db.Model(parent).Updates(map[string]any{
		"status": constants.OrderStatusPartiallyDelivered, "total_amount": "129.59", "online_paid_amount": "129.59",
	}).Error)
	sibling := createTestChildOrderWithFulfillmentType(t, db, parent, "DIRECT-02", constants.OrderStatusDelivered,
		decimal.NewFromInt(10), constants.FulfillmentTypeAuto, true)
	requireDirectDB(t, db.Model(child).Updates(map[string]any{"status": constants.OrderStatusPaid, "direct_closure_reason": "private-detail"}).Error)
	requireDirectDB(t, svc.RefundReleasedDirectOrder(child.ID, child.OrderNo))
	requireDirectDB(t, db.First(parent, parent.ID).Error)
	requireDirectDB(t, db.First(sibling, sibling.ID).Error)
	var receipt walletdomain.Transaction
	requireDirectDB(t, db.First(&receipt).Error)
	if parent.Status != constants.OrderStatusPartiallyRefunded || !parent.RefundedAmount.Decimal.Equal(child.TotalAmount.Decimal) ||
		sibling.Status != constants.OrderStatusDelivered || !sibling.RefundedAmount.Decimal.IsZero() ||
		receipt.UserID != child.UserID || !receipt.Amount.Decimal.Equal(child.TotalAmount.Decimal) || strings.Contains(receipt.Remark, "private-detail") {
		t.Fatal("direct closure affected unrelated items, disclosed supplier text or credited the wrong amount")
	}
}

func TestReleasedDirectOrderRefusesUnsafeCredits(t *testing.T) {
	for _, name := range []string{"unverified", "mismatched", "unpaid", "delivered", "fulfillment", "partial",
		"refunded", "exhausted_parent", "foreign_parent", "missing_payer", "active_case", "settled_case", "cash_refund", "wrong_item", "missing_debit"} {
		t.Run(name, func(t *testing.T) {
			svc, db, parent, child := setupDirectRefund(t)
			switch name {
			case "unverified":
				requireDirectDB(t, db.Model(child).Update("direct_closure_status", "").Error)
			case "mismatched":
				child.OrderNo = parent.OrderNo
			case "unpaid":
				requireDirectDB(t, db.Model(child).Update("paid_at", nil).Error)
			case "delivered":
				requireDirectDB(t, db.Model(child).Update("status", constants.OrderStatusDelivered).Error)
			case "fulfillment":
				requireDirectDB(t, db.Create(&fulfillmentdomain.Fulfillment{OrderID: child.ID, Type: constants.FulfillmentTypeUpstream, Status: constants.FulfillmentStatusDelivered}).Error)
			case "partial":
				requireDirectDB(t, db.Model(child).Update("refunded_amount", 1).Error)
			case "refunded":
				requireDirectDB(t, db.Model(child).Update("status", constants.OrderStatusRefunded).Error)
			case "exhausted_parent":
				requireDirectDB(t, db.Model(parent).Update("refunded_amount", 1).Error)
			case "foreign_parent":
				requireDirectDB(t, db.Model(parent).Update("user_id", 77).Error)
			case "missing_payer":
				requireDirectDB(t, db.Model(&orderdomain.Order{}).Where("id IN ?", []uint{child.ID, parent.ID}).Update("account_team_id", 9).Error)
			case "missing_debit":
				requireDirectDB(t, db.Model(parent).Updates(map[string]any{"wallet_paid_amount": parent.TotalAmount, "online_paid_amount": 0}).Error)
			case "active_case":
				requireDirectDB(t, db.Create(&afterdomain.Request{OrderID: child.ID, ActiveOrderID: &child.ID, Status: "pending"}).Error)
			case "settled_case":
				requireDirectDB(t, db.Create(&afterdomain.Request{OrderID: child.ID, Status: "refunded"}).Error)
			case "cash_refund":
				requireDirectDB(t, db.Create(&orderdomain.OrderRefundRecord{OrderID: child.ID, Type: "manual", Amount: child.TotalAmount}).Error)
			case "wrong_item":
				requireDirectDB(t, db.Model(&orderdomain.OrderItem{}).Where("order_id = ?", child.ID).Update("fulfillment_type", constants.FulfillmentTypeAuto).Error)
			}
			if err := svc.RefundReleasedDirectOrder(child.ID, child.OrderNo); !errors.Is(err, refund.ErrDirectRefundReview) {
				t.Fatalf("expected manual review for %s, got %v", name, err)
			}
			requireDirectCount(t, db, &walletdomain.Transaction{}, 0)
			requireDirectCount(t, db, &walletdomain.Account{}, 0)
		})
	}
}

func TestReleasedDirectOrderRollsBackLateFailureAndRetries(t *testing.T) {
	svc, db, parent, child := setupDirectRefund(t)
	requireDirectDB(t, db.Exec("CREATE TRIGGER stop_credit BEFORE UPDATE OF direct_closure_status ON orders WHEN NEW.direct_closure_status = 'credited' BEGIN SELECT RAISE(ABORT, 'transient'); END").Error)
	if err := svc.RefundReleasedDirectOrder(child.ID, child.OrderNo); err == nil || errors.Is(err, refund.ErrDirectRefundReview) {
		t.Fatalf("expected retryable failure, got %v", err)
	}
	requireDirectCount(t, db, &walletdomain.Transaction{}, 0)
	requireDirectCount(t, db, &walletdomain.Account{}, 0)
	requireDirectCount(t, db, &orderdomain.OrderRefundRecord{}, 0)
	requireDirectDB(t, db.First(parent, parent.ID).Error)
	requireDirectDB(t, db.First(child, child.ID).Error)
	if !parent.RefundedAmount.Decimal.IsZero() || !child.RefundedAmount.Decimal.IsZero() ||
		child.DirectClosureStatus != "pending" || child.Status != constants.OrderStatusFulfilling {
		t.Fatal("failed wallet transaction changed order state")
	}
	requireDirectDB(t, db.Exec("DROP TRIGGER stop_credit").Error)
	requireDirectDB(t, svc.RefundReleasedDirectOrder(child.ID, child.OrderNo))
	requireDirectCount(t, db, &walletdomain.Transaction{}, 1)
}

type releasedDirectSupplier struct {
	pc.UpstreamConnection
	pc.SupplierRefundConnection
	binding pc.DirectOrderBinding
	line    *procurementdomain.Order
	reads   int
	checks  int
}

func (s *releasedDirectSupplier) ReadDirectOrder(no string) (*pc.DirectOrderBinding, error) {
	if no != s.line.LocalOrderNo {
		return nil, pc.ErrSupplierRefundBinding
	}
	return &s.binding, nil
}

func (s *releasedDirectSupplier) Open(id uint) (pc.UpstreamConnection, error) {
	if id != s.line.ConnectionID {
		return nil, pc.ErrConnectionNotFound
	}
	return s, nil
}

func (s *releasedDirectSupplier) GetOrder(_ context.Context, id uint) (*pc.UpstreamOrder, error) {
	s.reads++
	return &pc.UpstreamOrder{OrderID: id, OrderNo: s.line.UpstreamOrderNo, Status: "canceled"}, nil
}

func (s *releasedDirectSupplier) GetSupplierRefund(_ context.Context, id uint) (*pc.SupplierRefundOrder, error) {
	s.checks++
	return &pc.SupplierRefundOrder{OrderID: id, OrderNo: s.line.UpstreamOrderNo, QuoteID: s.binding.QuoteID, SKU: s.binding.SKU,
		TotalMinor: s.binding.TotalMinor, Currency: s.binding.Currency, Quantity: 1, FulfillmentMode: "DIRECT",
		OrderStatus: "RELEASED", State: "NONE", ClosureReason: "ineligible"}, nil
}

type refundEmails []queue.OrderStatusEmailPayload

func (q *refundEmails) EnqueueOrderStatusEmail(payload queue.OrderStatusEmailPayload, _ ...asynq.Option) error {
	*q = append(*q, payload)
	return nil
}

func TestReleasedDirectOrderProcurementCreditsOnceAndQueuesOneEmail(t *testing.T) {
	paid := decimal.NewFromInt(120)
	svc, db, parent, child := setupDirectRefundAmount(t, paid)
	requireDirectDB(t, db.Model(child).Updates(map[string]any{"status": constants.OrderStatusPaid, "direct_closure_status": ""}).Error)
	account := walletdomain.Account{UserID: parent.UserID, Balance: money.FromDecimal(paid)}
	requireDirectDB(t, db.Create(&account).Error)
	orders := orderstore.New(db, strings.Repeat("x", 32))
	requireDirectDB(t, db.Transaction(func(dbtx *gorm.DB) error {
		_, err := orderapp.ApplyWalletBalance(walletServiceForTest(db), orderstore.UseTransaction(dbtx, strings.Repeat("x", 32)), parent, true)
		return err
	}))
	conn := createTestSiteConnection(t, db, 6)
	store := procurementstore.New(db)
	line := &procurementdomain.Order{
		ConnectionID: conn.ID, LocalOrderID: child.ID, LocalOrderNo: child.OrderNo,
		UpstreamOrderID: 93, UpstreamOrderNo: "92156347-82e0-45ac-b491-c93aacb8bc32", Status: constants.ProcurementStatusAccepted,
		UpstreamAmount: money.FromDecimal(decimal.RequireFromString("15.77")), UpstreamCurrency: "USD",
		LocalSellAmount: child.TotalAmount, Currency: "CNY",
	}
	requireDirectDB(t, store.Create(line))
	var item orderdomain.OrderItem
	requireDirectDB(t, db.Where("order_id = ?", child.ID).First(&item).Error)
	source := &releasedDirectSupplier{line: line, binding: pc.DirectOrderBinding{AutoRefundOnRelease: true,
		ConnectionID: conn.ID, UserID: child.UserID, ProductID: item.ProductID, LocalSKUID: item.SKUID, SKUID: 25,
		QuoteID: "ce4375ba-eaf7-4d79-87d0-3cef73d72515", SKU: "direct-test", TotalMinor: "1577", Currency: "USD",
	}}
	var emails refundEmails
	options := procurementapp.Options{
		DirectOrders: source, Connections: source, Repository: store, Orders: orderreader.New(orders),
		OrderLifecycle: store.NewLifecycle(&emails, nil, config.EmailConfig{}),
		RefundDirect:   svc.RefundReleasedDirectOrder,
		NeedsReview:    func(err error) bool { return errors.Is(err, refund.ErrDirectRefundReview) },
	}
	// Stop after the wallet commit and before the procurement finalization.
	// A restarted worker must reuse the receipt and issue one notification.
	interrupted := options
	stop := errors.New("worker stopped after wallet commit")
	interrupted.RefundDirect = func(id uint, no string) error {
		if err := svc.RefundReleasedDirectOrder(id, no); err != nil {
			return err
		}
		return stop
	}
	if err := procurementapp.NewService(interrupted).PollUpstreamStatus(line.ID); !errors.Is(err, stop) {
		t.Fatalf("expected interrupted settlement, got %v", err)
	}
	if len(emails) != 0 {
		t.Fatal("queued refund notification before procurement finalization")
	}
	service := procurementapp.NewService(options)
	requireDirectDB(t, service.PollUpstreamStatus(line.ID))
	requireDirectDB(t, service.PollUpstreamStatus(line.ID))
	requireDirectDB(t, service.HandleUpstreamCallback(line.ID, "canceled", nil))
	saved, err := store.GetByID(line.ID)
	requireDirectDB(t, err)
	if saved == nil || saved.Status != constants.ProcurementStatusCanceled || saved.SupplierRefundOrderStatus != "RELEASED" ||
		source.reads != 2 || source.checks != 2 || len(emails) != 1 || emails[0].OrderID != child.ID || emails[0].Status != constants.OrderStatusRefunded {
		t.Fatalf("invalid procurement finalization, reads=%d checks=%d queued=%d", source.reads, source.checks, len(emails))
	}
	requireDirectDB(t, db.First(&account, account.ID).Error)
	requireDirectCount(t, db, &walletdomain.Transaction{}, 2)
	requireDirectCount(t, db, &orderdomain.OrderRefundRecord{}, 1)
	if !account.Balance.Decimal.Equal(paid) {
		t.Fatalf("expected local payment back once, balance=%s", account.Balance.Decimal)
	}
	root, err := orders.GetByID(parent.ID)
	requireDirectDB(t, err)
	summary := presenter.NewOrderSummary(root)
	detail := presenter.NewOrderDetail(root)
	if len(summary.Children) != 1 || len(detail.Children) != 1 || summary.DirectClosure == nil ||
		summary.DirectClosure.RefundStatus != "credited" || summary.DirectClosure.Reason != "ineligible" ||
		summary.DirectClosure.Amount != "120.00" || summary.DirectClosure.Currency != "CNY" ||
		detail.DirectClosure == nil || detail.Children[0].DirectClosure == nil || summary.Children[0].DirectClosure == nil ||
		*detail.DirectClosure != *summary.DirectClosure || *detail.Children[0].DirectClosure != *summary.DirectClosure ||
		*summary.Children[0].DirectClosure != *summary.DirectClosure {
		t.Fatal("inconsistent parent/child refund presentation")
	}
	emailOrder, err := orders.GetByID(emails[0].OrderID)
	requireDirectDB(t, err)
	message, err := svc.ResolveOrderStatusEmailRefundDetails(emailOrder, emails[0].RefundRecordID)
	requireDirectDB(t, err)
	if !message.Amount.Decimal.Equal(paid) || !strings.Contains(message.Reason, "账号不符合要求") {
		t.Fatal("refund email missing local amount or closure reason")
	}
	for _, state := range []string{"", "pending", "review"} {
		other := *emailOrder
		other.DirectClosureStatus = state
		info, err := svc.ResolveOrderStatusEmailRefundDetails(&other, 0)
		requireDirectDB(t, err)
		if info.Reason != "" {
			t.Fatalf("direct reason included for uncredited order with state %q", state)
		}
	}
}
