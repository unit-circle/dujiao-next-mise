package application_test

import (
	"context"
	"errors"
	teamcontract "github.com/dujiao-next/internal/modules/accountteam/contract"
	teamdomain "github.com/dujiao-next/internal/modules/accountteam/domain"
	teamstore "github.com/dujiao-next/internal/modules/accountteam/infrastructure/gormstore"
	carddomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/misequote"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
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
