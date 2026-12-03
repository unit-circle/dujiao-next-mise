package application_test

import (
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/misequote"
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

func TestMisePlusUpgradeUsesApprovedSurchargeAndKeepsOrderOnRetry(t *testing.T) {
	f := newOrderResellerSnapshotFixture(t)
	if err := f.db.Model(&f.product).Update("slug", "chatgpt-plan-upgrade").Error; err != nil {
		t.Fatal(err)
	}
	q := misequote.Quote{ConnectionID: 3, ID: "11111111-1111-4111-8111-111111111111", SKU: "chatgpt-upgrade-plus-direct", Title: "Synthetic Plus upgrade", Currency: "USD", Total: "1000", CNYRate: "6.68", ExpiresAt: time.Now().Add(5 * time.Minute)}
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
	if item.CostPrice.String() != "66.80" || item.SKUSnapshotJSON["sku_code"] != "chatgpt-upgrade-plus-direct" {
		t.Fatalf("Plus cost or supplier SKU lost: %+v", item)
	}
	retry, err := f.svc.CreateMiseOrder(b, "127.0.0.1")
	if err != nil || retry.ID != o.ID || retry.TotalAmount.String() != "76.80" || f.queue.enqueued != 1 {
		t.Fatalf("retry changed the accepted Plus order: %+v, %v", retry, err)
	}
}
