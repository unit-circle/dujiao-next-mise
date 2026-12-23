package application_test

import (
	"context"
	"errors"
	"fmt"
	teamcontract "github.com/dujiao-next/internal/modules/accountteam/contract"
	teamdomain "github.com/dujiao-next/internal/modules/accountteam/domain"
	teamstore "github.com/dujiao-next/internal/modules/accountteam/infrastructure/gormstore"
	carddomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	couponcontract "github.com/dujiao-next/internal/modules/coupon/contract"
	coupondomain "github.com/dujiao-next/internal/modules/coupon/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/misequote"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"strings"
	"testing"
	"time"
)

func TestMiseOrderPreservesRetailBindsExpiryAndRetriesWithoutDuplicates(t *testing.T) {
	f := newOrderResellerSnapshotFixture(t)
	q := misequote.Quote{ConnectionID: 3, ID: "11111111-1111-4111-8111-111111111111", SKU: "chatgpt-plus-us-direct", Title: "Synthetic direct product", Currency: "USD", Total: "1000", CNYRate: "7", ExpiresAt: time.Now().Add(5 * time.Minute)}
	b := misequote.Binding{Quote: q, UserID: f.buyer.ID, ProductID: f.product.ID, SKUID: f.sku.ID, UpstreamSKUID: 99, Retail: "100.00"}
	o, err := f.svc.CreateMiseOrder(b, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if o.TotalAmount.String() != "100.00" {
		t.Fatalf("retail changed: %s", o.TotalAmount.String())
	}
	if o.ExpiresAt == nil || o.ExpiresAt.After(q.ExpiresAt.Add(-29*time.Second)) {
		t.Fatal("payment can outlive supplier quote")
	}
	if len(o.Children) != 1 || o.Children[0].OrderNo != b.ChildOrderNo() {
		t.Fatalf("wrong bound child: %+v", o.Children)
	}
	if o.Children[0].Items[0].CostPrice.String() != "70.00" {
		t.Fatal("USD cost was not converted")
	}
	if len(o.Children[0].Items[0].ManualFormSubmissionJSON) != 0 {
		t.Fatal("customer form persisted")
	}
	o2, err := f.svc.CreateMiseOrder(b, "127.0.0.1")
	if err != nil || o2.ID != o.ID {
		t.Fatalf("retry created another order: %v", err)
	}
	var count int64
	f.db.Model(&orderdomain.Order{}).Count(&count)
	if count != 2 || f.queue.enqueued != 1 {
		t.Fatalf("orders=%d enqueued=%d", count, f.queue.enqueued)
	}
}

func TestMiseOrderRejectsExpiredAndBelowCostQuotes(t *testing.T) {
	f := newOrderResellerSnapshotFixture(t)
	b := misequote.Binding{Quote: misequote.Quote{ConnectionID: 3, ID: "expired", SKU: "test", Currency: "CNY", Total: "1000", ExpiresAt: time.Now()}, UserID: f.buyer.ID, ProductID: f.product.ID, SKUID: f.sku.ID, Retail: "100.00"}
	if _, err := f.svc.CreateMiseOrder(b, ""); err == nil {
		t.Fatal("expired quote accepted")
	}
	b.Quote.ID = "below-cost"
	b.Quote.ExpiresAt = time.Now().Add(5 * time.Minute)
	b.Quote.Total = "20000"
	if _, err := f.svc.CreateMiseOrder(b, ""); err == nil {
		t.Fatal("below-cost quote accepted")
	}
	var count int64
	f.db.Model(&orderdomain.Order{}).Count(&count)
	if count != 0 {
		t.Fatal("invalid quote created order")
	}
}

func TestMiseBatchOrderCreatesParentWithChildrenAndReplays(t *testing.T) {
	f := newOrderResellerSnapshotFixture(t)
	base := misequote.Quote{ConnectionID: 3, SKU: "chatgpt-plus-us-direct", Title: "Synthetic direct product", Currency: "USD", Total: "1000", CNYRate: "7", ExpiresAt: time.Now().Add(5 * time.Minute)}
	b1 := misequote.Binding{Quote: base, UserID: f.buyer.ID, ProductID: f.product.ID, SKUID: f.sku.ID, Retail: "100.00"}
	b1.Quote.ID = "batch-quote-1"
	b2 := misequote.Binding{Quote: base, UserID: f.buyer.ID, ProductID: f.product.ID, SKUID: f.sku.ID, Retail: "100.00"}
	b2.Quote.ID = "batch-quote-2"
	o, err := f.svc.CreateMiseBatchOrder([]misequote.Binding{b1, b2}, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Children) != 2 {
		t.Fatalf("expected 2 children, got %d", len(o.Children))
	}
	if !strings.HasPrefix(o.OrderNo, "MQB") {
		t.Fatalf("batch parent order number: %s", o.OrderNo)
	}
	if o.TotalAmount.String() != "200.00" {
		t.Fatalf("batch total: %s", o.TotalAmount.String())
	}
	// Each child's order number is its own binding-derived ChildOrderNo
	// (MQ<hash>-01); verify parent linkage and suffix shape.
	for _, child := range o.Children {
		if child.ParentID == nil || *child.ParentID != o.ID {
			t.Fatalf("child missing parent link: %+v", child)
		}
		if !strings.HasSuffix(child.OrderNo, "-01") {
			t.Fatalf("child order number lacks -01 suffix: %s", child.OrderNo)
		}
	}
	// Idempotent replay returns the same parent.
	o2, err := f.svc.CreateMiseBatchOrder([]misequote.Binding{b2, b1}, "127.0.0.1")
	if err != nil || o2.ID != o.ID {
		t.Fatalf("batch retry created another order: %v", err)
	}
	var count int64
	f.db.Model(&orderdomain.Order{}).Where("parent_id IS NULL").Count(&count)
	if count != 1 {
		t.Fatalf("expected 1 parent order, got %d", count)
	}
}

func TestMiseBatchOrderRejectsMixedTeamAndEmpty(t *testing.T) {
	f := newOrderResellerSnapshotFixture(t)
	if _, err := f.svc.CreateMiseBatchOrder(nil, ""); err == nil {
		t.Fatal("empty batch accepted")
	}
	q := misequote.Quote{ConnectionID: 3, ID: "batch-mixed", SKU: "chatgpt-plus-us-direct", Currency: "USD", Total: "1000", CNYRate: "7", ExpiresAt: time.Now().Add(5 * time.Minute)}
	b1 := misequote.Binding{Quote: q, UserID: f.buyer.ID, ProductID: f.product.ID, SKUID: f.sku.ID, Retail: "100.00", AccountTeamID: 1}
	b2 := b1
	b2.AccountTeamID = 2
	if _, err := f.svc.CreateMiseBatchOrder([]misequote.Binding{b1, b2}, ""); err == nil {
		t.Fatal("mixed-team batch accepted")
	}
}

func TestMisePlusUpgradeUsesApprovedSurchargeAndKeepsOrderOnRetry(t *testing.T) {
	f := newOrderResellerSnapshotFixture(t)
	if err := f.db.Model(&f.product).Update("slug", "chatgpt-plan-upgrade").Error; err != nil {
		t.Fatal(err)
	}
	q := misequote.Quote{ConnectionID: 3, ID: "11111111-1111-4111-8111-111111111111", SKU: "chatgpt-upgrade-plus-direct", Title: "private seller https://example.invalid/source", Currency: "USD", Total: "1000", CNYRate: "6.68", ExpiresAt: time.Now().Add(5 * time.Minute)}
	b := misequote.Binding{Quote: q, UserID: f.buyer.ID, ProductID: f.product.ID, SKUID: f.sku.ID, UpstreamSKUID: 99, Retail: "76.79"}
	if _, err := f.svc.CreateMiseOrder(b, "127.0.0.1"); err == nil {
		t.Fatal("incorrect Plus surcharge accepted")
	}
	b.Retail = "76.80"
	o, err := f.svc.CreateMiseOrder(b, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if o.TotalAmount.String() != "76.80" || len(o.Children) != 1 || len(o.Children[0].Items) != 1 {
		t.Fatalf("unexpected Plus order amount or shape: %+v", o)
	}
	item := o.Children[0].Items[0]
	if len(item.TitleJSON) == 0 || item.TitleJSON["zh-CN"] != f.product.TitleJSON["zh-CN"] || item.TitleJSON["zh-CN"] == q.Title {
		t.Fatal("direct orders and mail must use the shop product title")
	}
	if item.CostPrice.String() != "66.80" || item.SKUSnapshotJSON["sku_code"] != "chatgpt-upgrade-plus-direct" {
		t.Fatalf("Plus cost or supplier SKU lost: %+v", item)
	}
	retry, err := f.svc.CreateMiseOrder(b, "127.0.0.1")
	if err != nil || retry.ID != o.ID || retry.TotalAmount.String() != "76.80" || f.queue.enqueued != 1 {
		t.Fatalf("retry changed the accepted Plus order: %+v, %v", retry, err)
	}
}

func TestTeamMiseOrderReservesActualParentAndRollsBackOverLimit(t *testing.T) {
	f := newOrderResellerSnapshotFixture(t)
	sql, e := f.db.DB()
	if e != nil {
		t.Fatal(e)
	}
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { sql.Close() })
	if e = f.db.AutoMigrate(&carddomain.Secret{}, &teamdomain.Team{}, &teamdomain.Member{}, &teamdomain.Purchase{}, &teamdomain.AuditEntry{}); e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	team := teamdomain.Team{OwnerID: f.owner.ID, Name: "Verified team"}
	if e = f.db.Create(&team).Error; e != nil {
		t.Fatal(e)
	}
	member := teamdomain.Member{TeamID: team.ID, UserID: f.buyer.ID, Email: f.buyer.Email, Status: "active", CanPurchase: true, SpendLimit: money.FromDecimal(decimal.NewFromInt(100)), Currency: "CNY", InvitationID: "test", AcceptedAt: &now}
	if e = f.db.Create(&member).Error; e != nil {
		t.Fatal(e)
	}
	b := misequote.Binding{AccountTeamID: team.ID, Quote: misequote.Quote{ConnectionID: 3, ID: "team-quote-a", SKU: "chatgpt-plus-us-direct", Currency: "USD", Total: "1000", CNYRate: "7", ExpiresAt: now.Add(5 * time.Minute)}, UserID: f.buyer.ID, ProductID: f.product.ID, SKUID: f.sku.ID, Retail: "100.00"}
	order, e := f.svc.CreateMiseOrder(b, "127.0.0.1")
	if e != nil {
		t.Fatal(e)
	}
	if order.UserID != f.buyer.ID || order.AccountTeamID != team.ID || len(order.Children) != 1 || order.Children[0].AccountTeamID != team.ID {
		t.Fatalf("lost actor/team/child ownership: %+v", order)
	}
	var purchase teamdomain.Purchase
	if e = f.db.Where("order_id = ?", order.ID).Take(&purchase).Error; e != nil {
		t.Fatal(e)
	}
	if purchase.PayerOwnerID != f.owner.ID || purchase.ReservedAmount.String() != "100.00" {
		t.Fatalf("wrong payer snapshot %+v", purchase)
	}
	b.Quote.ID = "team-quote-b"
	if _, e = f.svc.CreateMiseOrder(b, "127.0.0.1"); !errors.Is(e, teamcontract.ErrLimitExceeded) {
		t.Fatalf("overlimit accepted or error lost: %v", e)
	}
	var count int64
	f.db.Model(&orderdomain.Order{}).Count(&count)
	if count != 2 {
		t.Fatalf("rejected order/children persisted: %d", count)
	}
	f.db.Model(&teamdomain.Purchase{}).Count(&count)
	if count != 1 {
		t.Fatalf("rejected snapshot persisted: %d", count)
	}
	if _, e = f.svc.CancelOrder(order.ID, f.buyer.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = f.svc.CreateMiseOrder(b, "127.0.0.1"); e != nil {
		t.Fatalf("cancel failed to free quota: %v", e)
	}
	overview, e := teamstore.New(f.db).Overview(context.Background(), f.owner.ID, time.Now())
	if e != nil || overview.Members[0].UsedAmount.String() != "100.00" {
		t.Fatalf("wrong usage %+v %v", overview, e)
	}
}

func TestMiseCouponPreviewOrderAndRetry(t *testing.T) {
	f := newOrderResellerSnapshotFixture(t)
	coupon := coupondomain.Coupon{Code: "DIRECT10", Type: "fixed", Value: money.FromDecimal(decimal.NewFromInt(10)), UsageLimit: 1, PerUserLimit: 1, ScopeType: "product", ScopeRefIDs: fmt.Sprintf("[%d]", f.product.ID), IsActive: true}
	if err := f.db.Create(&coupon).Error; err != nil {
		t.Fatal(err)
	}
	b := misequote.Binding{Quote: misequote.Quote{ConnectionID: 3, ID: "coupon-test", SKU: "chatgpt-plus-us-direct", Currency: "USD", Total: "1000", CNYRate: "7", ExpiresAt: time.Now().Add(5 * time.Minute)}, UserID: f.buyer.ID, ProductID: f.product.ID, SKUID: f.sku.ID, Retail: "100.00", CouponCode: coupon.Code}
	for i := 0; i < 2; i++ {
		preview, err := f.svc.PreviewMiseOrder(b)
		if err != nil || preview.Amount != "90.00" || preview.OriginalAmount != "100.00" || preview.DiscountAmount != "10.00" {
			t.Fatalf("bad preview: %+v %v", preview, err)
		}
	}
	var count int64
	f.db.Model(&coupondomain.CouponUsage{}).Count(&count)
	if count != 0 {
		t.Fatal("preview consumed coupon")
	}
	o, err := f.svc.CreateMiseOrder(b, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if o.TotalAmount.String() != "90.00" || o.DiscountAmount.String() != "10.00" || o.CouponID == nil || len(o.Children) != 1 || o.Children[0].TotalAmount.String() != "90.00" || o.Children[0].Items[0].CouponDiscount.String() != "10.00" {
		t.Fatalf("coupon totals differ: %+v", o)
	}
	retry, err := f.svc.CreateMiseOrder(b, "127.0.0.1")
	if err != nil || retry.ID != o.ID {
		t.Fatalf("retry failed: %v", err)
	}
	f.db.Model(&coupondomain.CouponUsage{}).Count(&count)
	if count != 1 {
		t.Fatalf("duplicate coupon usage: %d", count)
	}
	f.db.First(&coupon, coupon.ID)
	if coupon.UsedCount != 1 {
		t.Fatal("coupon count wrong")
	}
	b.Quote.ID = "second-quote"
	if _, err = f.svc.CreateMiseOrder(b, ""); !errors.Is(err, couponcontract.ErrUsageLimit) {
		t.Fatalf("coupon limit bypassed: %v", err)
	}
}

func TestMiseCouponRestrictionsAndExpiryBetweenPreviewAndOrder(t *testing.T) {
	for _, kind := range []string{"expired", "scope", "member", "zero", "changed-after-preview"} {
		t.Run(kind, func(t *testing.T) {
			f := newOrderResellerSnapshotFixture(t)
			c := coupondomain.Coupon{Code: "DIRECT", Type: "fixed", Value: money.FromDecimal(decimal.NewFromInt(10)), ScopeType: "product", ScopeRefIDs: fmt.Sprintf("[%d]", f.product.ID), IsActive: true}
			switch kind {
			case "expired":
				past := time.Now().Add(-time.Minute)
				c.EndsAt = &past
			case "scope":
				c.ScopeRefIDs = "[999999]"
			case "member":
				c.MemberLevels = []uint{999999}
			case "zero":
				c.Value = money.FromDecimal(decimal.NewFromInt(100))
			}
			if err := f.db.Create(&c).Error; err != nil {
				t.Fatal(err)
			}
			b := misequote.Binding{Quote: misequote.Quote{ConnectionID: 3, ID: "invalid-coupon", SKU: "chatgpt-plus-us-direct", Currency: "USD", Total: "1000", CNYRate: "7", ExpiresAt: time.Now().Add(5 * time.Minute)}, UserID: f.buyer.ID, ProductID: f.product.ID, SKUID: f.sku.ID, Retail: "100.00", CouponCode: c.Code}
			if kind == "changed-after-preview" {
				if _, err := f.svc.PreviewMiseOrder(b); err != nil {
					t.Fatal(err)
				}
				if err := f.db.Model(&c).Update("is_active", false).Error; err != nil {
					t.Fatal(err)
				}
			} else if _, err := f.svc.PreviewMiseOrder(b); err == nil {
				t.Fatal("invalid coupon preview accepted")
			}
			if _, err := f.svc.CreateMiseOrder(b, ""); err == nil {
				t.Fatal("invalid coupon order accepted")
			}
			var count int64
			f.db.Model(&orderdomain.Order{}).Count(&count)
			if count != 0 {
				t.Fatal("failed coupon created order")
			}
		})
	}
}
