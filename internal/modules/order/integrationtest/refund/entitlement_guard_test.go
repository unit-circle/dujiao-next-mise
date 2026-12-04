package refund_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	. "github.com/dujiao-next/internal/modules/order/application/refund"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

type entitlementRefundGuardFunc func(uint) error

func (f entitlementRefundGuardFunc) CheckRefundAllowed(id uint) error { return f(id) }

func TestEntitlementGuardBlocksEveryRefundPathWithoutChangingFunds(t *testing.T) {
	for _, mode := range []string{"manual", "wallet"} {
		for _, target := range []string{"order", "child"} {
			t.Run(mode+"/"+target, func(t *testing.T) {
				svc, db := setupOrderRefundWalletTest(t)
				createTestUser(t, db, 1)
				now := time.Now()
				ten := money.FromDecimal(decimal.NewFromInt(10))
				order := &orderdomain.Order{OrderNo: "ENTITLEMENT-REFUND", UserID: 1, Status: constants.OrderStatusPaid, Currency: "CNY", TotalAmount: ten, PaidAt: &now, CreatedAt: now}
				if err := db.Create(order).Error; err != nil {
					t.Fatal(err)
				}
				blockedID := order.ID
				if target == "child" {
					child := &orderdomain.Order{OrderNo: "ENTITLEMENT-CHILD", ParentID: &order.ID, UserID: 1, Status: constants.OrderStatusPaid, Currency: "CNY", TotalAmount: ten, PaidAt: &now, CreatedAt: now}
					if err := db.Create(child).Error; err != nil {
						t.Fatal(err)
					}
					blockedID = child.ID
				}
				blocked := errors.New("entitlement must be reclaimed first")
				var checked []uint
				svc.SetEntitlementRefundGuard(entitlementRefundGuardFunc(func(id uint) error {
					checked = append(checked, id)
					if id == blockedID {
						return blocked
					}
					return nil
				}))
				var err error
				if mode == "manual" {
					_, _, err = svc.AdminManualRefund(AdminManualRefundInput{OrderID: order.ID, Amount: ten})
				} else {
					_, _, _, err = svc.AdminRefundToWallet(AdminRefundToWalletInput{OrderID: order.ID, Amount: ten})
				}
				if !errors.Is(err, blocked) {
					t.Fatalf("guard error lost: %v", err)
				}
				want := []uint{order.ID}
				if blockedID != order.ID {
					want = append(want, blockedID)
				}
				if !reflect.DeepEqual(checked, want) {
					t.Fatalf("guard calls = %v, want %v", checked, want)
				}
				var orders []orderdomain.Order
				if err := db.Find(&orders).Error; err != nil {
					t.Fatal(err)
				}
				for _, current := range orders {
					if current.Status != constants.OrderStatusPaid || !current.RefundedAmount.Decimal.IsZero() {
						t.Fatalf("blocked order mutated: %+v", current)
					}
				}
				for _, model := range []any{&orderdomain.OrderRefundRecord{}, &walletdomain.Transaction{}, &walletdomain.Account{}} {
					var count int64
					if err := db.Model(model).Count(&count).Error; err != nil || count != 0 {
						t.Fatalf("blocked refund wrote %T rows: %d, %v", model, count, err)
					}
				}
			})
		}
	}
}

func TestEntitlementGuardAllowsOrdinaryRefund(t *testing.T) {
	svc, db := setupOrderRefundServiceTest(t)
	now := time.Now()
	ten := money.FromDecimal(decimal.NewFromInt(10))
	order := &orderdomain.Order{OrderNo: "ORDINARY-REFUND", Status: constants.OrderStatusPaid, Currency: "CNY", TotalAmount: ten, PaidAt: &now, CreatedAt: now}
	if err := db.Create(order).Error; err != nil {
		t.Fatal(err)
	}
	var checked []uint
	svc.SetEntitlementRefundGuard(entitlementRefundGuardFunc(func(id uint) error { checked = append(checked, id); return nil }))
	after, record, err := svc.AdminManualRefund(AdminManualRefundInput{OrderID: order.ID, Amount: ten})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(checked, []uint{order.ID}) || record == nil || after.Status != constants.OrderStatusRefunded {
		t.Fatalf("ordinary refund changed: calls=%v, order=%+v, record=%+v", checked, after, record)
	}
}
