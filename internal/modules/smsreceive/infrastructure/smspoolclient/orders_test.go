package smspoolclient

import (
	"context"
	"errors"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPurchaseWireContractAndDefinitiveFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body   string
		status       int
		ok, rejected bool
	}{
		{"success", `{"success":1,"orders":[{"success":1,"order_id":"order-1","number":639000000000,"cost":"0.05","expiration":1797340000}],"failed":[]}`, 200, true, false},
		{"partial success has order", `{"success":0,"orders":[{"success":1,"order_id":"order-1","number":"639000000000","cost":"0.05","expiration":1797340000}],"failed":[{"type":"OUT_OF_STOCK"}]}`, 200, true, false},
		{"no stock", `{"success":0,"type":"OUT_OF_STOCK"}`, 422, false, true},
		{"price changed", `{"success":0,"orders":[],"failed":[{"type":"PRICE_NOT_FOUND"}]}`, 200, false, true},
		{"auth not settlement", `{"success":0,"type":"INVALID_KEY"}`, 401, false, false},
		{"in progress", `{"success":0,"type":"IDEMPOTENCY_IN_PROGRESS"}`, 409, false, false},
		{"no orders but unknown", `{"success":0,"orders":[],"failed":[]}`, 200, false, false},
		{"malformed", `<html>proxy error</html>`, 502, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/purchase/sms" || r.Header.Get("Authorization") != "Bearer fixture-key" || r.Header.Get("Idempotency-Key") != "00000000-0000-4000-8000-000000000000" {
					t.Error("request headers/path")
				}
				r.ParseForm()
				for key, want := range map[string]string{"service": "671", "country": "12", "pool": "7", "max_price": "0.05", "quantity": "1", "response": "v2", "create_token": "0", "activation_type": "SMS", "pricing_option": "0"} {
					if r.Form.Get(key) != want {
						t.Errorf("%s=%s", key, r.Form.Get(key))
					}
				}
				if r.Form.Get("key") != "" {
					t.Error("credential in body")
				}
				w.Header().Set("Idempotent-Replay", "true")
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}))
			defer server.Close()
			c := New("fixture-key")
			c.baseURL = server.URL
			v, e := c.Purchase(context.Background(), contract.NumberPurchase{CountryID: 12, PoolID: 7, MaxPriceUSD: "0.05", Key: "00000000-0000-4000-8000-000000000000"})
			var rejected *contract.RejectedPurchase
			if (e == nil) != tc.ok || errors.As(e, &rejected) != tc.rejected {
				t.Fatalf("result=%v error=%v", v, e)
			}
			if rejected != nil && !rejected.Replay {
				t.Error("replay proof lost")
			}
			if v != nil && v.Phone != "+639000000000" {
				t.Fatal(v)
			}
			if e != nil && strings.Contains(e.Error(), "fixture-key") {
				t.Fatal("secret leak")
			}
		})
	}
}
func TestCheckAndCancelNeverInferRefundFromSuccessAlone(t *testing.T) {
	for _, tc := range []struct{ body, want string }{{`{"success":1,"action":"refunded"}`, "refunded"}, {`{"success":1,"action":"archived"}`, "archived"}, {`{"success":1}`, ""}, {`{"success":0}`, ""}} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/sms/cancel" && r.URL.Path != "/sms/check" {
				t.Error("wrong path")
			}
			w.Write([]byte(tc.body))
		}))
		c := New("fixture")
		c.baseURL = server.URL
		v, e := c.Cancel(context.Background(), "private-order")
		server.Close()
		if v != tc.want || (e == nil) != (tc.want != "") {
			t.Fatalf("%s => %s %v", tc.body, v, e)
		}
	}
	for _, tc := range []struct{ body, want string }{{`{"status":1}`, "waiting"}, {`{"status":6}`, "refunded"}, {`{"status":3,"sms":"123456","full_sms":"fixture"}`, "received"}, {`{"status":2}`, ""}, {`{"status":5}`, ""}, {`{"status":3}`, ""}} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(tc.body)) }))
		c := New("fixture")
		c.baseURL = server.URL
		v, e := c.Check(context.Background(), "private-order")
		server.Close()
		if tc.want == "" {
			if e == nil {
				t.Fatal("unproven status accepted")
			}
		} else if e != nil || v.Status != tc.want {
			t.Fatal(v, e)
		}
	}
}
