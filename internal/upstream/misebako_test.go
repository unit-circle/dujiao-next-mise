package upstream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	siteconnectiondomain "github.com/dujiao-next/internal/modules/siteconnection/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/misequote"
)

type fakeMiseRefs struct {
	mu   sync.Mutex
	rows []struct {
		connection, id   uint
		kind, key, value string
	}
}

func (r *fakeMiseRefs) EnsureSupplierRef(c uint, k, key, v string) (uint, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, x := range r.rows {
		if x.connection == c && x.kind == k && x.key == key {
			return x.id, x.value, nil
		}
	}
	id := uint(len(r.rows) + 1)
	r.rows = append(r.rows, struct {
		connection, id   uint
		kind, key, value string
	}{c, id, k, key, v})
	return id, v, nil
}
func (r *fakeMiseRefs) SupplierRefByID(c uint, k string, id uint) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, x := range r.rows {
		if x.connection == c && x.kind == k && x.id == id {
			return x.value, nil
		}
	}
	return "", nil
}
func (r *fakeMiseRefs) SupplierRefByKey(c uint, k, key string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, x := range r.rows {
		if x.connection == c && x.kind == k && x.key == key {
			return x.value, nil
		}
	}
	return "", nil
}
func newMiseTest(t *testing.T, handler http.HandlerFunc) (*MisebakoAdapter, *fakeMiseRefs) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	refs := &fakeMiseRefs{}
	a, err := NewMisebakoAdapter(&siteconnectiondomain.Connection{ID: 3, BaseURL: server.URL, ApiSecret: "synthetic-test-token"}, t.TempDir(), refs)
	if err != nil {
		t.Fatal(err)
	}
	a.client.Transport = server.Client().Transport
	return a, refs
}

const testQuoteID = "11111111-1111-4111-8111-111111111111"
const testOrderID = "22222222-2222-4222-8222-222222222222"

func TestMisePurchaseRetryKeepsQuoteAndIdempotencyAfterResponseLoss(t *testing.T) {
	quotes, attempts := 0, 0
	var firstBody, firstKey string
	a, refs := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-test-token" {
			t.Error("missing authorization")
		}
		switch r.URL.Path {
		case "/api/v1/catalog":
			fmt.Fprint(w, `{"currency":"USD","items":[{"id":"test-code","pricingMode":"FIXED","fulfillmentMode":"REDEEM_CODE","unitMinor":"1250","capabilities":{"quoteEndpoint":"/quotes","minQuantity":1,"maxQuantity":100}}]}`)
		case "/api/v1/quotes":
			quotes++
			_ = json.NewEncoder(w).Encode(miseQuote{ID: testQuoteID, SKUID: "test-code", Quantity: 2, UnitMinor: "1250", Total: "2500", Currency: "USD", ExpiresAt: time.Now().Add(time.Minute)})
		case "/api/v1/orders":
			attempts++
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				t.Error("bad body")
			}
			b, _ := json.Marshal(body)
			if attempts == 1 {
				firstBody = string(b)
				firstKey = r.Header.Get("Idempotency-Key")
				w.WriteHeader(500)
				fmt.Fprint(w, `{"code":"temporary_error"}`)
				return
			}
			if string(b) != firstBody || r.Header.Get("Idempotency-Key") != firstKey {
				t.Error("retry changed purchase identity")
			}
			_ = json.NewEncoder(w).Encode(miseOrder{ID: testOrderID, QuoteID: testQuoteID, SKUID: "test-code", Quantity: 2, Total: "2500", Currency: "USD", Status: "PENDING"})
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(404)
		}
	})
	id, _, _ := refs.EnsureSupplierRef(3, "sku", "test-code", "test-code")
	req := CreateUpstreamOrderReq{SKUID: id, Quantity: 2, DownstreamOrderNo: "LOCAL-01"}
	if _, err := a.CreateOrder(context.Background(), req); err == nil {
		t.Fatal("lost response must fail")
	}
	// Simulate a fresh adapter after the worker process restarts.
	b := *a
	result, err := b.CreateOrder(context.Background(), req)
	if err != nil || !result.OK {
		t.Fatalf("retry failed: %+v %v", result, err)
	}
	if quotes != 1 || attempts != 2 || len(firstKey) != 71 {
		t.Fatalf("quotes=%d attempts=%d key length=%d", quotes, attempts, len(firstKey))
	}
	if result.Amount != "25.00" || result.Currency != "USD" {
		t.Fatal("incorrect minor units")
	}
}

func TestMiseRejectsForeignOrUnboundDirectQuote(t *testing.T) {
	calls := 0
	a, refs := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(500) })
	id, _, _ := refs.EnsureSupplierRef(3, "sku", "test-direct", "test-direct")
	_, _, _ = refs.EnsureSupplierRef(3, "bound_quote", testQuoteID, "OTHER-01")
	r, err := a.CreateOrder(context.Background(), CreateUpstreamOrderReq{SKUID: id, Quantity: 1, DownstreamOrderNo: "LOCAL-01", ManualFormData: jsonmap.JSON{"mise_quote_id": testQuoteID}})
	if err != nil || r.OK || calls != 0 {
		t.Fatalf("unauthorized quote reached supplier: %+v %v %d", r, err, calls)
	}
}

func TestMisePriceMismatchDoesNotPurchase(t *testing.T) {
	purchases := 0
	a, refs := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/catalog":
			fmt.Fprint(w, `{"currency":"USD","items":[{"id":"test-code","pricingMode":"FIXED","unitMinor":"100","capabilities":{"quoteEndpoint":"/quotes","minQuantity":1,"maxQuantity":100}}]}`)
		case "/api/v1/quotes":
			_ = json.NewEncoder(w).Encode(miseQuote{ID: testQuoteID, SKUID: "test-code", Quantity: 1, UnitMinor: "200", Total: "200", Currency: "USD", ExpiresAt: time.Now().Add(time.Minute)})
		default:
			purchases++
		}
	})
	id, _, _ := refs.EnsureSupplierRef(3, "sku", "test-code", "test-code")
	if _, err := a.CreateOrder(context.Background(), CreateUpstreamOrderReq{SKUID: id, Quantity: 1, DownstreamOrderNo: "LOCAL"}); err == nil || purchases != 0 {
		t.Fatal("price mismatch was accepted")
	}
}

func TestMisePendingCancellationIsNotConfirmed(t *testing.T) {
	a, refs := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"id":%q,"status":"WAITING","cancelRequested":true}`, testOrderID)
	})
	id, _, _ := refs.EnsureSupplierRef(3, "order", testOrderID, testOrderID)
	if a.CancelOrder(context.Background(), id) == nil {
		t.Fatal("request acknowledgement mistaken for final cancellation")
	}
}

func TestMiseRedirectDoesNotForwardAuthorization(t *testing.T) {
	leaks := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaks++ }))
	defer other.Close()
	a, _ := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, 302) })
	if _, err := a.Ping(context.Background()); err == nil || leaks != 0 {
		t.Fatal("redirect was followed")
	}
}

func TestMiseDirectQuoteUsesFixedRateAndPreservesHistoricalSnapshots(t *testing.T) {
	for _, tc := range []struct{ name, savedRate, wantCost string }{
		{"new quote", "", "66.80"},
		{"historical quote", "7", "70.00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expires := time.Now().Add(5 * time.Minute).UTC().Truncate(time.Second)
			a, refs := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/price-requests/"+testOrderID {
					t.Error("fixed/saved quote must not call an FX endpoint", r.URL.Path)
					w.WriteHeader(503)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "quoted", "quote": miseQuote{ID: testQuoteID, SKUID: "test-direct", Quantity: 1, Total: "1000", Currency: "USD", ExpiresAt: expires}})
			})
			if tc.savedRate != "" {
				saved := misequote.Quote{ConnectionID: 3, ID: testQuoteID, SKU: "test-direct", Currency: "USD", Total: "1000", CNYRate: tc.savedRate, ExpiresAt: expires}
				raw, _ := json.Marshal(saved)
				if _, _, err := refs.EnsureSupplierRef(3, "direct_quote_snapshot", testQuoteID, string(raw)); err != nil {
					t.Fatal(err)
				}
			}
			for attempt := 0; attempt < 3; attempt++ {
				// A fresh adapter instance reuses durable snapshots after a restart.
				fresh := *a
				q, err := fresh.ReadDirectQuote(context.Background(), testOrderID)
				if err != nil {
					t.Fatal(err)
				}
				cost, err := q.CostCNY()
				if err != nil || cost.StringFixed(2) != tc.wantCost || !q.ExpiresAt.Equal(expires) {
					t.Fatalf("quote conversion or expiry changed: cost=%s quote=%+v err=%v", cost, q, err)
				}
			}
		})
	}
}

func TestMiseCatalogConvertsCostToCNYWithoutImportingDirectOffers(t *testing.T) {
	a, _ := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/catalog":
			fmt.Fprint(w, `{"currency":"USD","items":[{"id":"test-code","pricingMode":"FIXED","unitMinor":"1250","capabilities":{"quoteEndpoint":"/quotes"}},{"id":"test-direct","pricingMode":"FIXED","unitMinor":"1250","capabilities":{"quoteEndpoint":"/price-requests"}}]}`)
		default:
			t.Error("unexpected endpoint", r.URL.Path)
		}
	})
	products, err := a.ListProducts(context.Background(), ListProductsOpts{})
	if err != nil || len(products.Items) != 1 || products.Items[0].Currency != "CNY" || products.Items[0].PriceAmount != "83.50" {
		t.Fatalf("wrong import cost: %+v %v", products, err)
	}
}

func TestMiseInputUpdateKeepsExistingOrderAndRejectsWrongField(t *testing.T) {
	updates := 0
	status := "WAITING"
	a, _ := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/orders/"+testOrderID && r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(MiseDirectDelivery{ID: testOrderID, QuoteID: testQuoteID, Status: status, FulfillmentMode: "DIRECT", NeedsInput: &MiseInputUpdate{FieldKey: "session"}})
			return
		}
		if r.URL.Path == "/api/v1/orders/"+testOrderID+"/credentials" && r.Method == http.MethodPost {
			updates++
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["fieldKey"] != "session" || body["value"] != "synthetic-replacement" {
				t.Error("wrong input update")
			}
			_ = json.NewEncoder(w).Encode(MiseDirectDelivery{ID: testOrderID, QuoteID: testQuoteID})
			return
		}
		t.Error("update must never create a quote or a new order", r.URL.Path)
		w.WriteHeader(404)
	})
	if _, err := a.UpdateDirectInput(context.Background(), testOrderID, testQuoteID, "other", "synthetic-replacement"); err == nil || updates != 0 {
		t.Fatal("unrequested input was accepted")
	}
	if _, err := a.UpdateDirectInput(context.Background(), testOrderID, testQuoteID, "session", "synthetic-replacement"); err != nil || updates != 1 {
		t.Fatal("same-order update failed", err)
	}
	status = "DELIVERED"
	if _, err := a.UpdateDirectInput(context.Background(), testOrderID, testQuoteID, "session", "synthetic-replacement"); err == nil || updates != 1 {
		t.Fatal("completed order accepted input")
	}
}
