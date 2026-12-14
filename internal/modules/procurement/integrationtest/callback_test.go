package procurement_test

import (
	"context"
	"errors"

	"github.com/dujiao-next/internal/config"
	procurementapp "github.com/dujiao-next/internal/modules/procurement/application"
	"testing"
	"time"

	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"

	"github.com/dujiao-next/internal/constants"
	procurementcontract "github.com/dujiao-next/internal/modules/procurement/contract"
	procurementgormstore "github.com/dujiao-next/internal/modules/procurement/infrastructure/gormstore"
)

type procurementCallbackStatusFixture struct {
	orderNo                   string
	initialOrderStatus        string
	initialProcurementStatus  string
	callbackStatus            string
	expectedProcurementStatus string
	expectedOrderStatus       string
}

func assertProcurementCallbackStatus(t *testing.T, fixture procurementCallbackStatusFixture) {
	t.Helper()
	db := setupProcurementTestDB(t)

	order := createProcTestOrder(t, db, fixture.orderNo, fixture.initialOrderStatus, constants.FulfillmentTypeUpstream)
	proc := createTestProcurementOrder(t, db, 1, order.ID, order.OrderNo, fixture.initialProcurementStatus)

	connSvc := newTestSiteConnectionService(db, "test-key", t.TempDir())
	svc := newTestProcurementService(db, connSvc)

	if err := svc.HandleUpstreamCallback(proc.ID, fixture.callbackStatus, nil); err != nil {
		t.Fatalf("HandleUpstreamCallback: %v", err)
	}

	var updatedProc ProcurementOrder
	if err := db.First(&updatedProc, proc.ID).Error; err != nil {
		t.Fatalf("load procurement: %v", err)
	}
	if updatedProc.Status != fixture.expectedProcurementStatus {
		t.Errorf("expected procurement status %q, got %q", fixture.expectedProcurementStatus, updatedProc.Status)
	}

	var updatedOrder orderdomain.Order
	if err := db.First(&updatedOrder, order.ID).Error; err != nil {
		t.Fatalf("load order: %v", err)
	}
	if updatedOrder.Status != fixture.expectedOrderStatus {
		t.Errorf("expected order status %q, got %q", fixture.expectedOrderStatus, updatedOrder.Status)
	}
}

// ── Phase 1 tests: order rollback on procurement failure ──

func TestRejectProcurement_RollsBackOrderStatus(t *testing.T) {
	db := setupProcurementTestDB(t)

	order := createProcTestOrder(t, db, "PROC-REJECT-001", constants.OrderStatusFulfilling, constants.FulfillmentTypeUpstream)
	proc := createTestProcurementOrder(t, db, 1, order.ID, order.OrderNo, "pending")

	connSvc := newTestSiteConnectionService(db, "test-key", t.TempDir())
	svc := newTestProcurementService(db, connSvc)

	if err := svc.SubmitToUpstream(proc.ID); err != nil {
		t.Fatalf("SubmitToUpstream with missing connection: %v", err)
	}

	// 验证采购单状态 = rejected
	var updatedProc ProcurementOrder
	if err := db.First(&updatedProc, proc.ID).Error; err != nil {
		t.Fatalf("load procurement: %v", err)
	}
	if updatedProc.Status != "rejected" {
		t.Errorf("expected procurement status 'rejected', got %q", updatedProc.Status)
	}

	// 验证本地订单状态从 fulfilling 回退到 paid
	var updatedOrder orderdomain.Order
	if err := db.First(&updatedOrder, order.ID).Error; err != nil {
		t.Fatalf("load order: %v", err)
	}
	if updatedOrder.Status != constants.OrderStatusPaid {
		t.Errorf("expected order status %q, got %q", constants.OrderStatusPaid, updatedOrder.Status)
	}
}

func TestHandleUpstreamCallback_Canceled_RollsBackOrder(t *testing.T) {
	db := setupProcurementTestDB(t)

	order := createProcTestOrder(t, db, "PROC-CANCEL-001", constants.OrderStatusFulfilling, constants.FulfillmentTypeUpstream)
	proc := createTestProcurementOrder(t, db, 1, order.ID, order.OrderNo, "accepted")

	connSvc := newTestSiteConnectionService(db, "test-key", t.TempDir())
	svc := newTestProcurementService(db, connSvc)

	if err := svc.HandleUpstreamCallback(proc.ID, "canceled", nil); err != nil {
		t.Fatalf("HandleUpstreamCallback: %v", err)
	}

	// 验证采购单状态 = canceled
	var updatedProc ProcurementOrder
	if err := db.First(&updatedProc, proc.ID).Error; err != nil {
		t.Fatalf("load procurement: %v", err)
	}
	if updatedProc.Status != "canceled" {
		t.Errorf("expected procurement status 'canceled', got %q", updatedProc.Status)
	}

	// 验证本地订单状态从 fulfilling 回退到 paid
	var updatedOrder orderdomain.Order
	if err := db.First(&updatedOrder, order.ID).Error; err != nil {
		t.Fatalf("load order: %v", err)
	}
	if updatedOrder.Status != constants.OrderStatusPaid {
		t.Errorf("expected order status %q, got %q", constants.OrderStatusPaid, updatedOrder.Status)
	}
}

func TestHandleUpstreamCallback_Delivered_CreatesFulfillment(t *testing.T) {
	db := setupProcurementTestDB(t)

	order := createProcTestOrder(t, db, "PROC-DELIVER-001", constants.OrderStatusFulfilling, constants.FulfillmentTypeUpstream)
	proc := createTestProcurementOrder(t, db, 1, order.ID, order.OrderNo, "accepted")

	connSvc := newTestSiteConnectionService(db, "test-key", t.TempDir())
	svc := newTestProcurementService(db, connSvc)

	now := time.Now()
	fulfillment := &procurementcontract.Fulfillment{
		Type:        constants.FulfillmentTypeUpstream,
		Status:      constants.FulfillmentStatusDelivered,
		Payload:     "CDK-001\nCDK-002",
		DeliveredAt: &now,
	}

	if err := svc.HandleUpstreamCallback(proc.ID, "delivered", fulfillment); err != nil {
		t.Fatalf("HandleUpstreamCallback: %v", err)
	}

	// 验证采购单状态 = fulfilled
	var updatedProc ProcurementOrder
	if err := db.First(&updatedProc, proc.ID).Error; err != nil {
		t.Fatalf("load procurement: %v", err)
	}
	if updatedProc.Status != "fulfilled" {
		t.Errorf("expected procurement status 'fulfilled', got %q", updatedProc.Status)
	}

	// 验证本地订单状态 = delivered
	var updatedOrder orderdomain.Order
	if err := db.First(&updatedOrder, order.ID).Error; err != nil {
		t.Fatalf("load order: %v", err)
	}
	if updatedOrder.Status != constants.OrderStatusDelivered {
		t.Errorf("expected order status %q, got %q", constants.OrderStatusDelivered, updatedOrder.Status)
	}

	// 验证 Fulfillment 记录已创建
	var ff fulfillmentdomain.Fulfillment
	if err := db.Where("order_id = ?", order.ID).First(&ff).Error; err != nil {
		t.Fatalf("expected fulfillment record to exist: %v", err)
	}
	if ff.Payload != "CDK-001\nCDK-002" {
		t.Errorf("unexpected fulfillment payload: %q", ff.Payload)
	}
	if ff.Type != constants.FulfillmentTypeUpstream {
		t.Errorf("expected fulfillment type %q, got %q", constants.FulfillmentTypeUpstream, ff.Type)
	}
}

func TestHandleUpstreamCallback_Delivered_SynchronizesParentStatus(t *testing.T) {
	db := setupProcurementTestDB(t)
	parent := createProcTestOrder(t, db, "PROC-PARENT-DELIVERED", constants.OrderStatusFulfilling, constants.FulfillmentTypeUpstream)
	child := createProcTestOrder(t, db, "PROC-CHILD-DELIVERED", constants.OrderStatusFulfilling, constants.FulfillmentTypeUpstream)
	if err := db.Model(&child).Update("parent_id", parent.ID).Error; err != nil {
		t.Fatalf("set child parent: %v", err)
	}
	proc := createTestProcurementOrder(t, db, 1, child.ID, child.OrderNo, constants.ProcurementStatusAccepted)

	svc := newTestProcurementService(db, newTestSiteConnectionService(db, "test-key", t.TempDir()))
	if err := svc.HandleUpstreamCallback(proc.ID, "delivered", nil); err != nil {
		t.Fatalf("HandleUpstreamCallback: %v", err)
	}

	var updatedParent orderdomain.Order
	if err := db.First(&updatedParent, parent.ID).Error; err != nil {
		t.Fatalf("load parent order: %v", err)
	}
	if updatedParent.Status != constants.OrderStatusDelivered {
		t.Fatalf("parent status = %q, want %q", updatedParent.Status, constants.OrderStatusDelivered)
	}
}

func TestHandleUpstreamCallback_PartiallyRefunded_AfterFulfilledUpdatesProcurementStatus(t *testing.T) {
	assertProcurementCallbackStatus(t, procurementCallbackStatusFixture{
		orderNo:                   "PROC-REFUND-KEEP-001",
		initialOrderStatus:        constants.OrderStatusDelivered,
		initialProcurementStatus:  constants.ProcurementStatusFulfilled,
		callbackStatus:            "partially_refunded",
		expectedProcurementStatus: constants.ProcurementStatusPartiallyRefunded,
		expectedOrderStatus:       constants.OrderStatusDelivered,
	})
}

func TestHandleUpstreamCallback_PartiallyRefunded_WhileFulfillingKeepsOrderStatus(t *testing.T) {
	assertProcurementCallbackStatus(t, procurementCallbackStatusFixture{
		orderNo:                   "PROC-REFUND-FULFILLING-001",
		initialOrderStatus:        constants.OrderStatusFulfilling,
		initialProcurementStatus:  constants.ProcurementStatusAccepted,
		callbackStatus:            "partially_refunded",
		expectedProcurementStatus: constants.ProcurementStatusPartiallyRefunded,
		expectedOrderStatus:       constants.OrderStatusFulfilling,
	})
}

func TestHandleUpstreamCallback_Refunded_AfterCompletedKeepsOrderStatus(t *testing.T) {
	assertProcurementCallbackStatus(t, procurementCallbackStatusFixture{
		orderNo:                   "PROC-REFUND-COMPLETED-001",
		initialOrderStatus:        constants.OrderStatusCompleted,
		initialProcurementStatus:  constants.ProcurementStatusFulfilled,
		callbackStatus:            "refunded",
		expectedProcurementStatus: constants.ProcurementStatusRefunded,
		expectedOrderStatus:       constants.OrderStatusCompleted,
	})
}

// 秒发货的回调可能先于下单响应把采购单推进到 fulfilled；随后的提交 / 轮询写入
// 必须基于读到的旧状态做比较后再写，不能把状态回退为 accepted。
func TestProcurementStoreUpdateStatusIsCompareAndSet(t *testing.T) {
	db := setupProcurementTestDB(t)
	order := createProcTestOrder(t, db, "PROC-CAS-001", constants.OrderStatusDelivered, constants.FulfillmentTypeUpstream)
	proc := createTestProcurementOrder(t, db, 1, order.ID, order.OrderNo, constants.ProcurementStatusFulfilled)

	store := procurementgormstore.New(db)
	written, err := store.UpdateStatus(proc.ID, constants.ProcurementStatusPending, constants.ProcurementStatusAccepted, nil)
	if err != nil || written {
		t.Fatalf("stale transition must not be written: written=%v err=%v", written, err)
	}
	var reloaded ProcurementOrder
	db.First(&reloaded, proc.ID)
	if reloaded.Status != constants.ProcurementStatusFulfilled {
		t.Fatalf("expected status to stay fulfilled, got %q", reloaded.Status)
	}
}

// 本地订单已全额退款后，上游交付回调不能再生成交付记录，也不能把退款状态覆盖成已交付。
func TestHandleUpstreamCallback_Delivered_AfterLocalRefundDoesNotDeliver(t *testing.T) {
	db := setupProcurementTestDB(t)

	order := createProcTestOrder(t, db, "PROC-REFUNDED-DELIVER-001", constants.OrderStatusRefunded, constants.FulfillmentTypeUpstream)
	proc := createTestProcurementOrder(t, db, 1, order.ID, order.OrderNo, "accepted")
	svc := newTestProcurementService(db, newTestSiteConnectionService(db, "test-key", t.TempDir()))

	fulfillment := &procurementcontract.Fulfillment{
		Type: constants.FulfillmentTypeUpstream, Status: constants.FulfillmentStatusDelivered, Payload: "CDK-001",
	}
	if err := svc.HandleUpstreamCallback(proc.ID, "delivered", fulfillment); err != nil {
		t.Fatalf("HandleUpstreamCallback: %v", err)
	}

	var updatedOrder orderdomain.Order
	if err := db.First(&updatedOrder, order.ID).Error; err != nil {
		t.Fatalf("load order: %v", err)
	}
	if updatedOrder.Status != constants.OrderStatusRefunded {
		t.Errorf("expected order to stay refunded, got %q", updatedOrder.Status)
	}
	var count int64
	if err := db.Model(&fulfillmentdomain.Fulfillment{}).Where("order_id = ?", order.ID).Count(&count).Error; err != nil {
		t.Fatalf("count fulfillments: %v", err)
	}
	if count != 0 {
		t.Errorf("expected no fulfillment for a refunded order, got %d", count)
	}
	// 采购单进入终态，上游重发的交付回调不会再被处理
	var updatedProc ProcurementOrder
	if err := db.First(&updatedProc, proc.ID).Error; err != nil {
		t.Fatalf("load procurement: %v", err)
	}
	if updatedProc.Status != constants.ProcurementStatusFulfilled {
		t.Errorf("expected procurement status fulfilled, got %q", updatedProc.Status)
	}
}

// 全额退款是终态：迟到的部分退款通知不能把它降级，随后的交付通知也不能再发货。
func TestHandleUpstreamCallback_StalePartialRefundCannotDowngradeRefunded(t *testing.T) {
	db := setupProcurementTestDB(t)

	order := createProcTestOrder(t, db, "PROC-REFUND-ORDER-001", constants.OrderStatusFulfilling, constants.FulfillmentTypeUpstream)
	proc := createTestProcurementOrder(t, db, 1, order.ID, order.OrderNo, "accepted")
	svc := newTestProcurementService(db, newTestSiteConnectionService(db, "test-key", t.TempDir()))

	fulfillment := &procurementcontract.Fulfillment{
		Type: constants.FulfillmentTypeUpstream, Status: constants.FulfillmentStatusDelivered, Payload: "CDK-001",
	}
	for _, status := range []string{"refunded", "partially_refunded", "delivered"} {
		var payload *procurementcontract.Fulfillment
		if status == "delivered" {
			payload = fulfillment
		}
		if err := svc.HandleUpstreamCallback(proc.ID, status, payload); err != nil {
			t.Fatalf("HandleUpstreamCallback(%s): %v", status, err)
		}
	}

	var updatedProc ProcurementOrder
	if err := db.First(&updatedProc, proc.ID).Error; err != nil {
		t.Fatalf("load procurement: %v", err)
	}
	if updatedProc.Status != constants.ProcurementStatusRefunded {
		t.Errorf("expected procurement to stay refunded, got %q", updatedProc.Status)
	}
	var count int64
	if err := db.Model(&fulfillmentdomain.Fulfillment{}).Where("order_id = ?", order.ID).Count(&count).Error; err != nil {
		t.Fatalf("count fulfillments: %v", err)
	}
	if count != 0 {
		t.Errorf("expected no fulfillment after full refund, got %d", count)
	}
}

type directProbe struct {
	legacy bool
	procurementcontract.UpstreamConnection
	reply procurementcontract.SupplierRefundOrder
	err   error
	gets  int
}

func (f *directProbe) Open(uint) (procurementcontract.UpstreamConnection, error) { return f, nil }
func (f *directProbe) ReadDirectOrder(string) (*procurementcontract.DirectOrderBinding, error) {
	return &procurementcontract.DirectOrderBinding{AutoRefundOnRelease: !f.legacy, ConnectionID: 4, SKUID: 9, UserID: 1, ProductID: 1, LocalSKUID: 1, QuoteID: "q1", SKU: "direct", TotalMinor: "1577", Currency: "USD"}, nil
}
func (f *directProbe) GetSupplierRefund(context.Context, uint) (*procurementcontract.SupplierRefundOrder, error) {
	f.gets++
	return &f.reply, f.err
}
func (f *directProbe) RequestSupplierRefund(context.Context, uint, string) (*procurementcontract.SupplierRefundOrder, error) {
	panic("must not request a second supplier refund")
}

func TestDirectReleaseVerificationAndRecovery(t *testing.T) {
	for _, scenario := range []string{"timeout", "wrong_uuid", "wrong_quote", "wrong_sku", "wrong_amount", "wrong_currency", "code", "waiting", "delivered", "approved", "manual", "transient", "history", "legacy_accepted", "late_delivery", "conflict"} {
		t.Run(scenario, func(t *testing.T) {
			db := setupProcurementTestDB(t)
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { _ = sqlDB.Close() })
			o := createProcTestOrder(t, db, "MQtest-01", "fulfilling", "upstream")
			if err = db.Model(o).Update("parent_id", 999).Error; err != nil {
				t.Fatal(err)
			}
			p := createTestProcurementOrder(t, db, 4, o.ID, o.OrderNo, "accepted")
			if err = db.Model(p).Updates(map[string]any{"upstream_order_id": 77, "upstream_order_no": "item", "upstream_currency": "USD", "upstream_amount": 15.77}).Error; err != nil {
				t.Fatal(err)
			}
			c := &directProbe{reply: procurementcontract.SupplierRefundOrder{OrderNo: "item", OrderID: 77, QuoteID: "q1", SKU: "direct", TotalMinor: "1577", Currency: "USD", FulfillmentMode: "DIRECT", Quantity: 1, OrderStatus: "RELEASED", State: "NONE", ClosureReason: "ineligible"}}
			switch scenario {
			case "legacy_accepted":
				c.legacy = true
			case "timeout":
				c.err = context.DeadlineExceeded
			case "wrong_uuid":
				c.reply.OrderNo = "other"
			case "wrong_quote":
				c.reply.QuoteID = "stale"
			case "wrong_sku":
				c.reply.SKU = "other"
			case "wrong_amount":
				c.reply.TotalMinor = "1555"
			case "wrong_currency":
				c.reply.Currency = "CNY"
			case "code":
				c.reply.FulfillmentMode = "REDEEM_CODE"
			case "waiting":
				c.reply.OrderStatus = "WAITING"
			case "delivered":
				c.reply.OrderStatus = "DELIVERED"
			case "approved":
				c.reply.OrderStatus = "REFUNDED"
				c.reply.State = "APPROVED"
			case "history":
				if err = db.Model(p).Update("status", "canceled").Error; err != nil {
					t.Fatal(err)
				}
				if err = db.Model(o).Update("status", "refunded").Error; err != nil {
					t.Fatal(err)
				}
			case "manual":
				if err = db.Model(o).Update("status", "refunded").Error; err != nil {
					t.Fatal(err)
				}
			}
			store := procurementgormstore.New(db)
			life := store.NewLifecycle(nil, nil, config.EmailConfig{})
			attempts := 0
			conflict := errors.New("requires review")
			svc := procurementapp.NewService(procurementapp.Options{Repository: store, DirectOrders: c, Connections: c, OrderLifecycle: life,
				RefundDirect: func(id uint, no string) error {
					attempts++
					if id != o.ID || no != o.OrderNo {
						t.Fatal("bad binding")
					}
					if scenario == "conflict" {
						return conflict
					}
					if attempts == 1 {
						return errors.New("temporary storage error")
					}
					return db.Model(o).Updates(map[string]any{"status": "refunded", "refunded_amount": 100, "direct_closure_status": "credited"}).Error
				}, NeedsReview: func(e error) bool { return errors.Is(e, conflict) }})
			err = svc.HandleUpstreamCallback(p.ID, "canceled", nil)
			fetch := func() *ProcurementOrder {
				got, e := svc.GetByID(p.ID)
				if e != nil {
					t.Fatal(e)
				}
				return got
			}
			got := fetch()
			switch scenario {
			case "legacy_accepted":
				if err != nil || attempts != 0 || got.Status != "canceled" || got.DirectClosure == nil || got.DirectClosure.RefundStatus != "review" {
					t.Fatal("legacy release must require human review and must never credit")
				}
				if err = svc.HandleUpstreamCallback(p.ID, "canceled", nil); err != nil || attempts != 0 {
					t.Fatal("late release attempted historical credit")
				}
			case "history":
				if err != nil || attempts != 0 || c.gets != 0 || got.Status != "canceled" || got.DirectClosure == nil || got.DirectClosure.RefundStatus != "review" {
					t.Fatal("historical order reopened or misrepresented")
				}
			case "transient", "late_delivery":
				if err == nil || attempts != 1 || got.Status != "accepted" || got.DirectClosure == nil || got.DirectClosure.RefundStatus != "pending" {
					t.Fatalf("lost retry %v %+v", err, got)
				}
				if scenario == "late_delivery" {
					if delivered, e := life.DeliverUpstreamOrder(o.ID, nil, time.Now()); e != nil || delivered {
						t.Fatal("delivery after release")
					}
					if changed, e := store.UpdateStatus(p.ID, "accepted", "fulfilled", nil); e != nil || changed {
						t.Fatal("lost release on late callback")
					}
				}
				for range 2 {
					if e := svc.HandleUpstreamCallback(p.ID, "canceled", nil); e != nil {
						t.Fatal(e)
					}
				}
				if e := store.MarkFulfilling(o.ID, time.Now()); e != nil {
					t.Fatal(e)
				}
				got = fetch()
				if attempts != 2 || got.Status != "canceled" || got.DirectClosure == nil || got.DirectClosure.RefundStatus != "credited" || got.DirectClosure.Reason != "ineligible" || got.DirectClosure.Amount != "100.00" || got.LocalOrder.Status != "refunded" {
					t.Fatalf("bad recovery %+v", got)
				}
			case "conflict":
				if err != nil || attempts != 1 || got.Status != "canceled" || got.DirectClosure == nil || got.DirectClosure.RefundStatus != "review" {
					t.Fatal("review was not persisted")
				}
			default:
				if err == nil || attempts != 0 || got.Status != "accepted" || got.DirectClosure != nil && scenario != "manual" {
					t.Fatalf("unverified refund %+v err=%v", got, err)
				}
			}
		})
	}
}
