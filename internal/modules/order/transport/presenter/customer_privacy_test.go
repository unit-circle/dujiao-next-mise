package presenter

import (
	"encoding/json"
	"strings"
	"testing"

	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

func TestMappedOrderKeepsCardsWithoutSupplierMetadata(t *testing.T) {
	const safe = "SYNTHETIC-CARD-0001\nSYNTHETIC-CARD-0002\nhttps://shop.example.test/redeem"
	const private = "\nGetCodex Plus\nhttps://getcodex.plus/workspace/orders?order=private\n#FA3722A1\ncost_price: 20.00"
	order := orderdomain.Order{
		OrderNo: "LOCAL-01",
		Items: []orderdomain.OrderItem{{
			TitleJSON:       jsonmap.JSON{"zh-CN": "普通商品", "en-US": "GetCodex Plus"},
			FulfillmentType: "upstream",
			SKUSnapshotJSON: jsonmap.JSON{"sku_code": "sku-local", "internal": jsonmap.JSON{"upstream_order_no": "private"}, "cost_price": "20.00"},
		}},
		Fulfillment: &fulfillmentdomain.Fulfillment{Type: "auto", Status: "delivered", Payload: safe + private, LogisticsJSON: jsonmap.JSON{"provider_order_id": "private", "supplier": "Misebako"}},
	}
	parent := &orderdomain.Order{OrderNo: "LOCAL", Children: []orderdomain.Order{order}}
	for _, value := range []any{NewOrderSummary(parent), NewOrderDetail(parent), NewOrderDetailTruncated(parent)} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		for _, marker := range []string{"GetCodex", "getcodex", "workspace/orders", "FA3722A1", "cost_price", "private", "provider_order_id", "Misebako", "upstream"} {
			if strings.Contains(string(raw), marker) {
				t.Errorf("exposed %q: %s", marker, raw)
			}
		}
		if !strings.Contains(string(raw), "sku-local") || !strings.Contains(string(raw), "LOCAL-01") {
			t.Fatal("lost local order context")
		}
	}
	if payload := PublicFulfillmentPayload(&order); payload != safe {
		t.Errorf("download changed cards: %q", payload)
	}
	if order.Fulfillment.Payload != safe+private || order.Items[0].SKUSnapshotJSON["cost_price"] != "20.00" {
		t.Fatal("mutated admin record")
	}
	if NewOrderDetailTruncated(parent).Children[0].Fulfillment.PayloadLineCount != 3 {
		t.Fatal("line count did not reflect the customer view")
	}
}
