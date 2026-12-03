package upstream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/misequote"
	"github.com/shopspring/decimal"
)

func TestMiseCustomCodexIsOneItemAndOrdersOnlyTheAcceptedQuote(t *testing.T) {
	starts, reads, orders := 0, 0, 0
	var orderKey string
	a, refs := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/price-requests":
			starts++
			var body struct {
				SKU      string            `json:"skuId"`
				Quantity int               `json:"quantity"`
				Inputs   map[string]string `json:"inputs"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Quantity != 1 || body.SKU != misequote.CodexCustomSKU || body.Inputs[misequote.CodexCreditsInput] != "750" {
				t.Fatalf("credits became order quantity: %+v %v", body, err)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": testOrderID, "expiresAt": time.Now().Add(5 * time.Minute)})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/price-requests/"+testOrderID:
			reads++
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "quoted", "quote": miseQuote{ID: testQuoteID, SKUID: misequote.CodexCustomSKU, Quantity: 1, UnitMinor: "3100", Total: "3100", Currency: "USD", ExpiresAt: time.Now().Add(5 * time.Minute)}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/orders":
			orders++
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body) != 1 || body["quoteId"] != testQuoteID {
				t.Fatalf("unexpected order body: %+v", body)
			}
			if orders == 1 {
				orderKey = r.Header.Get("Idempotency-Key")
			}
			if orderKey == "" || r.Header.Get("Idempotency-Key") != orderKey {
				t.Fatal("custom order retry changed identity")
			}
			_ = json.NewEncoder(w).Encode(miseOrder{ID: testOrderID, QuoteID: testQuoteID, SKUID: misequote.CodexCustomSKU, Quantity: 1, Total: "3100", Currency: "USD", Status: "PENDING"})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()
	requestID, _, err := a.CreateDirectQuoteRequest(ctx, misequote.CodexCustomSKU, map[string]string{"session": "synthetic-account-value", misequote.CodexCreditsInput: "750"})
	if err != nil {
		t.Fatal(err)
	}
	q, err := a.ReadDirectQuote(ctx, requestID)
	if err != nil {
		t.Fatal(err)
	}
	cost, err := q.CostCNY()
	if err != nil || cost.StringFixed(2) != "207.08" {
		t.Fatalf("whole quote total multiplied by credits: %s %v", cost, err)
	}
	if q.CodexCredits != 750 || !q.CodexPricing.Valid() {
		t.Fatal("supplier quote lost the custom quantity or pricing snapshot")
	}
	a.costCNYRate = decimal.NewFromInt(9)
	restarted := *a
	same, err := restarted.ReadDirectQuote(ctx, requestID)
	if err != nil || same.CNYRate != "6.68" || !same.CodexPricing.Valid() || same.CodexCredits != 750 {
		t.Fatalf("configuration change repriced custom quote: %+v %v", same, err)
	}
	retail, custom, err := same.CodexCustomPrice()
	if err != nil || !custom || retail.StringFixed(2) != "222.08" {
		t.Fatalf("wrong accepted retail: %s %v", retail, err)
	}
	id, _, _ := refs.EnsureSupplierRef(3, "sku", misequote.CodexCustomSKU, misequote.CodexCustomSKU)
	_, _, _ = refs.EnsureSupplierRef(3, "bound_quote", testQuoteID, "LOCAL-01")
	req := CreateUpstreamOrderReq{SKUID: id, Quantity: 1, DownstreamOrderNo: "LOCAL-01", ManualFormData: jsonmap.JSON{"mise_quote_id": testQuoteID}}
	for i := 0; i < 2; i++ {
		result, err := a.CreateOrder(ctx, req)
		if err != nil || !result.OK || result.Amount != "31.00" {
			t.Fatalf("custom order failed: %+v %v", result, err)
		}
	}
	if starts != 1 || reads != 2 || orders != 2 {
		t.Fatalf("unexpected repeated quote: %d/%d/%d", starts, reads, orders)
	}
	for _, row := range refs.rows {
		if strings.Contains(row.value, "synthetic-account-value") {
			t.Fatal("credential persisted")
		}
	}
}

func TestMiseCustomCreditsCannotBypassCanonicalSKUsOrChangeAfterPurchase(t *testing.T) {
	a, _ := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("invalid credit request reached upstream: %s", r.URL.Path)
		w.WriteHeader(500)
	})
	for _, credits := range []string{"", "251", "250001", "250", "500", "1000", "2000", "2500"} {
		if _, _, err := a.CreateDirectQuoteRequest(context.Background(), misequote.CodexCustomSKU, map[string]string{misequote.CodexCreditsInput: credits}); err == nil {
			t.Fatalf("invalid/canonical credits %s accepted", credits)
		}
	}
	if _, err := a.UpdateDirectInput(context.Background(), testOrderID, testQuoteID, misequote.CodexCreditsInput, "1500"); err == nil {
		t.Fatal("accepted paid credit count could be changed")
	}
}

func TestMiseCatalogKeepsCustomCodexOutOfFixedPriceImport(t *testing.T) {
	a, _ := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/catalog" {
			t.Errorf("unexpected request: %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		fmt.Fprint(w, `{"currency":"USD","items":[{"id":"codex-credits-custom-direct","product":{"id":"codex-credits","name":"Codex"},"pricingMode":"INPUT","fulfillmentMode":"DIRECT","unitMinor":null,"capabilities":{"quoteEndpoint":"/price-requests","minQuantity":1,"maxQuantity":1},"quoteFields":[{"key":"codex_credits_quantity","type":"integer_step","min":250,"max":250000,"step":250}]}]}`)
	})
	fields, err := a.DirectOfferFields(context.Background(), misequote.CodexCustomSKU)
	if err != nil || !strings.Contains(string(fields), "integer_step") {
		t.Fatalf("custom form unavailable: %s %v", fields, err)
	}
	products, err := a.products(context.Background())
	if err != nil || len(products) != 0 {
		t.Fatalf("custom offer imported as a fixed cart item: %+v %v", products, err)
	}
}
