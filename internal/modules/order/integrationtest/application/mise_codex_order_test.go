package application_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/misequote"
)

func TestMiseCodexFixedDenominationsKeepRetailAndOneItem(t *testing.T) {
	for _, tc := range []struct {
		credits int
		price   string
	}{{250, "80.00"}, {500, "150.00"}, {1000, "300.00"}, {2000, "580.00"}, {2500, "710.00"}} {
		t.Run(strconv.Itoa(tc.credits), func(t *testing.T) {
			f := newOrderResellerSnapshotFixture(t)
			code, _ := misequote.CodexFixedCode(tc.credits)
			if err := f.db.Model(&f.sku).Updates(map[string]any{"sku_code": code, "price_amount": tc.price}).Error; err != nil {
				t.Fatal(err)
			}
			q := misequote.Quote{ConnectionID: 3, ID: "synthetic-fixed", SKU: strings.TrimSuffix(code, "-code") + "-direct", CodexCredits: tc.credits, Title: "Codex", Currency: "USD", Total: "1000", CNYRate: "6.68", ExpiresAt: time.Now().Add(5 * time.Minute)}
			b := misequote.Binding{Quote: q, UserID: f.buyer.ID, ProductID: f.product.ID, SKUID: f.sku.ID, UpstreamSKUID: 99, Retail: tc.price}
			o, err := f.svc.CreateMiseOrder(b, "127.0.0.1")
			if err != nil {
				t.Fatal(err)
			}
			item := o.Children[0].Items[0]
			if item.Quantity != 1 || item.UnitPrice.String() != tc.price || item.TotalPrice.String() != tc.price || item.CostPrice.String() != "66.80" || fmt.Sprint(item.SKUSnapshotJSON[misequote.CodexCreditsInput]) != strconv.Itoa(tc.credits) {
				t.Fatalf("credits/price not frozen as one item: %+v", item)
			}
			b.Quote.CodexCredits += 250
			retry, err := f.svc.CreateMiseOrder(b, "127.0.0.1")
			if err != nil || retry.ID != o.ID || retry.TotalAmount.String() != tc.price || f.queue.enqueued != 1 {
				t.Fatalf("retry replaced an accepted order: %+v %v", retry, err)
			}
		})
	}
}

func TestMiseCodexRejectsMismatchedQuantityOrLocalSKU(t *testing.T) {
	f := newOrderResellerSnapshotFixture(t)
	if err := f.db.Model(&f.sku).Updates(map[string]any{"sku_code": misequote.CodexAnchorCode, "price_amount": "80.00"}).Error; err != nil {
		t.Fatal(err)
	}
	b := misequote.Binding{Quote: misequote.Quote{ConnectionID: 3, ID: "synthetic-invalid-fixed", SKU: "codex-credits-500-direct", CodexCredits: 500, Currency: "USD", Total: "1000", CNYRate: "6.68", ExpiresAt: time.Now().Add(5 * time.Minute)}, UserID: f.buyer.ID, ProductID: f.product.ID, SKUID: f.sku.ID, Retail: "80.00"}
	if _, err := f.svc.CreateMiseOrder(b, ""); err == nil {
		t.Fatal("500 quote used local 250 retail")
	}
	b.Quote.CodexCredits = 250
	if _, err := f.svc.CreateMiseOrder(b, ""); err == nil {
		t.Fatal("mismatched fixed credit count accepted")
	}
	b.Quote.SKU = misequote.CodexCustomSKU
	if _, err := f.svc.CreateMiseOrder(b, ""); err == nil {
		t.Fatal("fixed denomination bypassed canonical SKU")
	}
	var count int64
	f.db.Model(&orderdomain.Order{}).Count(&count)
	if count != 0 {
		t.Fatal("invalid credit binding created an order")
	}
}

func TestMiseCustomCodexOrderFreezesTotalQuantityAndDisplayOnRetry(t *testing.T) {
	f := newOrderResellerSnapshotFixture(t)
	if err := f.db.Model(&f.sku).Updates(map[string]any{"sku_code": misequote.CodexAnchorCode, "price_amount": "80.00", "spec_values_json": `{"zh-CN":"250"}`}).Error; err != nil {
		t.Fatal(err)
	}
	q := misequote.Quote{ConnectionID: 3, ID: "synthetic-custom", SKU: misequote.CodexCustomSKU, CodexCredits: 750, CodexPricing: misequote.NewCodexPricing(), Title: "Codex custom", Currency: "USD", Total: "3100", CNYRate: "6.68", ExpiresAt: time.Now().Add(5 * time.Minute)}
	b := misequote.Binding{Quote: q, UserID: f.buyer.ID, ProductID: f.product.ID, SKUID: f.sku.ID, UpstreamSKUID: 99, Retail: "222.07"}
	if _, err := f.svc.CreateMiseOrder(b, ""); err == nil {
		t.Fatal("incorrect custom surcharge accepted")
	}
	b.Retail = "222.08"
	o, err := f.svc.CreateMiseOrder(b, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	item := o.Children[0].Items[0]
	if item.Quantity != 1 || item.TotalPrice.String() != "222.08" || item.UnitPrice.String() != "222.08" || item.CostPrice.String() != "207.08" || item.SKUSnapshotJSON["sku_code"] != misequote.CodexCustomSKU || fmt.Sprint(item.SKUSnapshotJSON[misequote.CodexCreditsInput]) != "750" {
		t.Fatalf("custom order was multiplied or lost its snapshot: %+v", item)
	}
	if got := fmt.Sprint(item.SKUSnapshotJSON["spec_values"]); !strings.Contains(got, "750") || strings.Contains(got, "250") {
		t.Fatalf("display uses anchor denomination: %s", got)
	}
	if len(item.ManualFormSubmissionJSON) != 0 {
		t.Fatal("customer credential input stored")
	}
	if err := f.db.Model(&f.sku).Update("price_amount", "999.00").Error; err != nil {
		t.Fatal(err)
	}
	b.Quote.CNYRate = "7"
	retry, err := f.svc.CreateMiseOrder(b, "127.0.0.1")
	if err != nil || retry.ID != o.ID || retry.TotalAmount.String() != "222.08" || retry.Children[0].Items[0].CostPrice.String() != "207.08" || f.queue.enqueued != 1 {
		t.Fatalf("retry changed accepted order: %+v %v", retry, err)
	}
	var count int64
	f.db.Model(&orderdomain.Order{}).Count(&count)
	if count != 2 {
		t.Fatalf("retry duplicated parent/child orders: %d", count)
	}
}
