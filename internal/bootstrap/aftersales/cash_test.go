package aftersalesbootstrap

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/constants"
	afterapp "github.com/dujiao-next/internal/modules/aftersales/application"
	ac "github.com/dujiao-next/internal/modules/aftersales/contract"
	ad "github.com/dujiao-next/internal/modules/aftersales/domain"
	astore "github.com/dujiao-next/internal/modules/aftersales/infrastructure/gormstore"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	od "github.com/dujiao-next/internal/modules/order/domain"
	orderstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	smscontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	wd "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func cashFixture(t *testing.T, gift bool) (*afterapp.Service, *gorm.DB, *ad.Request) {
	t.Helper()
	db, e := gorm.Open(sqlite.Open(fmt.Sprintf("file:aftersales-cash-%s?mode=memory&cache=shared", uuid.NewString())), &gorm.Config{DisableForeignKeyConstraintWhenMigrating: true, Logger: logger.Default.LogMode(logger.Silent)})
	if e != nil {
		t.Fatal(e)
	}
	pool, _ := db.DB()
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	if e = db.AutoMigrate(&ad.Request{}, &ad.Audit{}, &wd.Account{}, &wd.Transaction{}, &od.Order{}); e != nil {
		t.Fatal(e)
	}
	ten := money.FromDecimal(decimal.NewFromInt(10))
	zero := money.FromDecimal(decimal.Zero)
	now := time.Now()
	order := &od.Order{OrderNo: "CASH-ORDER", UserID: 7, Status: constants.OrderStatusRefunded, Currency: "CNY", TotalAmount: ten, WalletPaidAmount: ten, OnlinePaidAmount: zero, RefundedAmount: ten, PaidAt: &now}
	if e = db.Create(order).Error; e != nil {
		t.Fatal(e)
	}
	if e = db.Create(&wd.Account{UserID: 7, Balance: ten, FrozenBalance: zero}).Error; e != nil {
		t.Fatal(e)
	}
	typeName := constants.WalletTxnTypeRecharge
	if gift {
		typeName = constants.WalletTxnTypeGiftCard
	}
	rows := []wd.Transaction{
		{UserID: 7, Type: typeName, Direction: constants.WalletTxnDirectionIn, Amount: ten, BalanceBefore: zero, BalanceAfter: ten, Currency: "CNY", Reference: "fund"},
		{UserID: 7, OrderID: &order.ID, Type: constants.WalletTxnTypeOrderPay, Direction: constants.WalletTxnDirectionOut, Amount: ten, BalanceBefore: ten, BalanceAfter: zero, Currency: "CNY", Reference: "pay"},
		{UserID: 7, OrderID: &order.ID, Type: constants.WalletTxnTypeAdminRefund, Direction: constants.WalletTxnDirectionIn, Amount: ten, BalanceBefore: zero, BalanceAfter: ten, Currency: "CNY", Reference: "refund"},
	}
	if e = db.Create(&rows).Error; e != nil {
		t.Fatal(e)
	}
	r := &ad.Request{RequestKey: "aftersales:" + uuid.NewString(), OrderID: order.ID, OrderNo: order.OrderNo, UserID: 7, WalletUserID: 7, Kind: "sms", Status: "refunded", RequestedAmount: "10.00", ApprovedAmount: "10.00", Currency: "CNY", CashStatus: "none", CashAmount: "0.00", ApprovedBy: 9}
	if e = db.Create(r).Error; e != nil {
		t.Fatal(e)
	}
	repo := astore.New(db, func(tx *gorm.DB) ac.CashLedger { return cashAdapter{tx: tx} })
	return afterapp.New(repo, nil, nil), db, r
}

func cashBalance(t *testing.T, db *gorm.DB, balance, frozen string) {
	t.Helper()
	v, e := (cashAdapter{tx: db}).Lock(7, "CNY")
	if e != nil {
		t.Fatal(e)
	}
	if v.Balance != balance || v.Frozen != frozen {
		t.Fatalf("balance=%#v want %s/%s", v, balance, frozen)
	}
}

func TestAfterSalesCashGiftPurchaseRefundCannotBecomeWithdrawable(t *testing.T) {
	s, db, r := cashFixture(t, true)
	if _, e := s.Cash(9, r.ID, ac.CashInput{Action: "freeze", Channel: "alipay", Recipient: "synthetic@example.com"}); !errors.Is(e, ac.ErrFunds) {
		t.Fatalf("gift refund cashout=%v", e)
	}
	cashBalance(t, db, "10.00", "0.00")
	var n int64
	db.Model(&wd.Transaction{}).Count(&n)
	if n != 3 {
		t.Fatalf("failed cashout wrote ledger: %d", n)
	}
}

func TestAfterSalesCashFreezeCancelRefreezeAndPaidAreIdempotent(t *testing.T) {
	s, db, r := cashFixture(t, false)
	freeze := ac.CashInput{Action: "freeze", Channel: "alipay", Recipient: "synthetic@example.com"}
	for i := 0; i < 2; i++ {
		if _, e := s.Cash(9, r.ID, freeze); e != nil {
			t.Fatal(e)
		}
	}
	cashBalance(t, db, "0.00", "10.00")
	if _, e := s.Cash(10, r.ID, ac.CashInput{Action: "paid", PayoutReference: "transfer-1"}); !errors.Is(e, ac.ErrConflict) {
		t.Fatalf("other admin paid=%v", e)
	}
	for i := 0; i < 2; i++ {
		if _, e := s.Cash(9, r.ID, ac.CashInput{Action: "cancel"}); e != nil {
			t.Fatal(e)
		}
	}
	cashBalance(t, db, "10.00", "0.00")
	if _, e := s.Cash(9, r.ID, freeze); e != nil {
		t.Fatal(e)
	}
	cashBalance(t, db, "0.00", "10.00")
	for i := 0; i < 2; i++ {
		if _, e := s.Cash(9, r.ID, ac.CashInput{Action: "paid", PayoutReference: "transfer-1"}); e != nil {
			t.Fatal(e)
		}
	}
	cashBalance(t, db, "0.00", "0.00")
	if _, e := s.Cash(9, r.ID, ac.CashInput{Action: "cancel"}); !errors.Is(e, ac.ErrConflict) {
		t.Fatalf("paid refund released=%v", e)
	}
	if _, e := s.Cash(9, r.ID, ac.CashInput{Action: "paid", PayoutReference: "different"}); !errors.Is(e, ac.ErrConflict) {
		t.Fatalf("changed receipt accepted=%v", e)
	}
	var n int64
	db.Model(&wd.Transaction{}).Count(&n)
	if n != 7 {
		t.Fatalf("expected 3 original + 4 movements, got %d", n)
	}
}

func TestAfterSalesCashConcurrentFreezeAndPaidWriteEachMovementOnce(t *testing.T) {
	s, db, r := cashFixture(t, false)
	for _, in := range []ac.CashInput{{Action: "freeze", Channel: "wechat", Recipient: "synthetic"}, {Action: "paid", PayoutReference: "synthetic-transfer"}} {
		var wg sync.WaitGroup
		for i := 0; i < 12; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, e := s.Cash(9, r.ID, in); e != nil {
					t.Error(e)
				}
			}()
		}
		wg.Wait()
	}
	cashBalance(t, db, "0.00", "0.00")
	var n int64
	db.Model(&wd.Transaction{}).Count(&n)
	if n != 5 {
		t.Fatalf("concurrent duplicate ledger movements: %d", n)
	}
}

func TestAfterSalesCashRecordFailureRollsBackBalanceAndCase(t *testing.T) {
	s, db, r := cashFixture(t, false)
	if e := db.Exec("CREATE TRIGGER reject_cash_record BEFORE INSERT ON wallet_transactions WHEN NEW.type = 'withdraw_freeze' BEGIN SELECT RAISE(ABORT, 'synthetic ledger failure'); END").Error; e != nil {
		t.Fatal(e)
	}
	if _, e := s.Cash(9, r.ID, ac.CashInput{Action: "freeze", Channel: "alipay", Recipient: "synthetic"}); e == nil {
		t.Fatal("expected ledger failure")
	}
	cashBalance(t, db, "10.00", "0.00")
	var saved ad.Request
	if e := db.First(&saved, r.ID).Error; e != nil {
		t.Fatal(e)
	}
	if saved.CashStatus != "none" || saved.CashAttempt != 0 {
		t.Fatalf("transaction failed but case persisted %#v", saved)
	}
	var n int64
	db.Model(&ad.Audit{}).Count(&n)
	if n != 0 {
		t.Fatalf("transaction failure persisted audit %d", n)
	}
}

func TestAfterSalesCashInsufficientFundsOrWrongCurrencyDoesNotFreeze(t *testing.T) {
	for _, mode := range []string{"spent", "currency", "not_refunded"} {
		t.Run(mode, func(t *testing.T) {
			s, db, r := cashFixture(t, false)
			switch mode {
			case "spent":
				ten := money.FromDecimal(decimal.NewFromInt(10))
				zero := money.FromDecimal(decimal.Zero)
				if e := db.Create(&wd.Transaction{UserID: 7, Type: "purchase", Direction: "out", Amount: ten, BalanceBefore: ten, BalanceAfter: zero, Currency: "CNY", Reference: "later-spend"}).Error; e != nil {
					t.Fatal(e)
				}
				db.Model(&wd.Account{}).Where("user_id = ?", 7).Update("balance", 0)
			case "currency":
				db.Model(r).Update("currency", "USD")
			case "not_refunded":
				db.Model(r).Update("status", "pending")
			}
			var before int64
			db.Model(&wd.Transaction{}).Count(&before)
			if _, e := s.Cash(9, r.ID, ac.CashInput{Action: "freeze", Channel: "wechat", Recipient: "synthetic"}); e == nil {
				t.Fatal("invalid cashout accepted")
			}
			var after int64
			db.Model(&wd.Transaction{}).Count(&after)
			if before != after {
				t.Fatal("rejection changed ledger")
			}
		})
	}
}

func TestAfterSalesReadIdentifiesImmutableNumericAndLegacyStringSMSOrders(t *testing.T) {
	for _, mode := range []string{"direct", "card"} {
		for _, uses := range []any{3, "3", "1.5"} {
			t.Run(fmt.Sprintf("%s-%T-%v", mode, uses, uses), func(t *testing.T) {
				_, db, request := cashFixture(t, false)
				if err := db.AutoMigrate(&od.OrderItem{}, &fulfillmentdomain.Fulfillment{}); err != nil {
					t.Fatal(err)
				}
				if err := db.Create(&od.OrderItem{OrderID: request.OrderID, ProductID: 1, SKUID: 1, Quantity: 2, TitleJSON: jsonmap.JSON{"zh-CN": "SMS fixture"}, SKUSnapshotJSON: jsonmap.JSON{"spec_values": map[string]any{"sms_receive_uses": uses, "sms_receive_mode": mode}}}).Error; err != nil {
					t.Fatal(err)
				}
				// There is deliberately no current product/offer. Old paid snapshots
				// remain the source of truth for eligibility classification.
				d := dependencies{c: &container.Container{OrderStore: orderstore.New(db, "fixture-only-secret"), SettingService: settingsapp.NewService(nil)}}
				o, err := d.Read(context.Background(), request.OrderNo, request.UserID)
				if uses == "1.5" {
					if !errors.Is(err, smscontract.ErrInvalid) {
						t.Fatalf("malformed SMS snapshot fell through to supplier: %+v %v", o, err)
					}
					return
				}
				if err != nil || o == nil || o.Kind != "sms" || o.UserID != request.UserID || o.ID != request.OrderID {
					t.Fatalf("SMS aftersales classification %+v %v", o, err)
				}
				if foreign, err := d.Read(context.Background(), request.OrderNo, request.UserID+1); err != nil || foreign != nil {
					t.Fatalf("foreign order read %+v %v", foreign, err)
				}
			})
		}
	}
}
