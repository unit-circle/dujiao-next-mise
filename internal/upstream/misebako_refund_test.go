package upstream

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMiseSupplierRefundUsesBoundUUIDAndStableKeyWithoutDelivery(t *testing.T) {
	var keys []string
	a, refs := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-test-token" {
			t.Error("missing bearer")
		}
		if r.URL.Path != "/api/v1/orders/"+testOrderID && r.URL.Path != "/api/v1/orders/"+testOrderID+"/refund" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			if len(body) != 0 {
				t.Error("refund body must be empty")
			}
			keys = append(keys, r.Header.Get("Idempotency-Key"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": testOrderID, "status": "DELIVERED", "refundState": "REQUESTED", "fulfillmentMode": "REDEEM_CODE", "external": true, "refundUntil": "2030-01-02T03:04:05Z"})
	})
	id, _, _ := refs.EnsureSupplierRef(3, "order", testOrderID, testOrderID)
	got, err := a.GetSupplierRefund(context.Background(), id)
	if err != nil || got.OrderNo != testOrderID || got.OrderID != id || got.RefundUntil == nil || got.State != "REQUESTED" {
		t.Fatalf("metadata = %#v, %v", got, err)
	}
	for i := 0; i < 2; i++ {
		if _, err := a.RequestSupplierRefund(context.Background(), id, "case-1"); err != nil {
			t.Fatal(err)
		}
	}
	if len(keys) != 2 || keys[0] == "" || keys[0] != keys[1] || strings.Contains(keys[0], "case-1") {
		t.Fatalf("idempotency keys = %v", keys)
	}
}

func TestMiseSupplierRefundRejectsUnboundOrMalformedResponses(t *testing.T) {
	for _, body := range []string{
		`{"id":"` + testQuoteID + `","status":"REFUNDED","refundState":"APPROVED"}`,
		`{"id":"` + testOrderID + `","status":"REFUNDED"}`,
		`{"id":"` + testOrderID + `","status":"UNKNOWN","refundState":"APPROVED"}`,
		`{"id":"` + testOrderID + `","status":"DELIVERED","refundState":"NONE","refundUntil":"not-a-date"}`,
	} {
		a, refs := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, body) })
		id, _, _ := refs.EnsureSupplierRef(3, "order", testOrderID, testOrderID)
		if _, err := a.GetSupplierRefund(context.Background(), id); err == nil {
			t.Fatalf("accepted invalid response %s", body)
		}
		if _, err := a.GetSupplierRefund(context.Background(), id+1); err == nil {
			t.Fatal("accepted unknown local reference")
		}
	}
}

func TestMiseSupplierRefundDoesNotFollowRedirectOrRetry(t *testing.T) {
	forwarded := 0
	destination := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { forwarded++; t.Error("refund credential redirected") }))
	defer destination.Close()
	attempts := 0
	a, refs := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
		attempts++
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	})
	id, _, _ := refs.EnsureSupplierRef(3, "order", testOrderID, testOrderID)
	if _, err := a.RequestSupplierRefund(context.Background(), id, "case"); err == nil {
		t.Fatal("redirect accepted")
	}
	if attempts != 1 || forwarded != 0 {
		t.Fatalf("attempts=%d forwarded=%d", attempts, forwarded)
	}
	if _, err := a.RequestSupplierRefund(context.Background(), id, ""); err == nil {
		t.Fatal("empty key accepted")
	}
	if attempts != 1 {
		t.Fatal("empty key issued a request")
	}
}

func TestDirectReleaseNormalizesSupplierReason(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{{"SUPPLIER_ACCOUNT_INELIGIBLE", "ineligible"}, {"provider detail with personal information", "undelivered"}} {
		a, refs := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/api/v1/orders/"+testOrderID {
				t.Error("expected read-only verification")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": testOrderID, "quoteId": testQuoteID, "status": "RELEASED", "refundState": "NONE", "fulfillmentMode": "DIRECT", "skuId": "sku", "total": "1577", "quantity": 1, "currency": "USD", "reason": tc.raw})
		})
		id, _, _ := refs.EnsureSupplierRef(3, "order", testOrderID, testOrderID)
		d, e := a.GetSupplierRefund(context.Background(), id)
		if e != nil || d.ClosureReason != tc.want || d.TotalMinor != "1577" || d.QuoteID != testQuoteID || d.SKU != "sku" || d.Quantity != 1 || d.Currency != "USD" {
			t.Fatalf("bad projection %v %v", d, e)
		}
	}
}
