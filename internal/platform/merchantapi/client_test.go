package merchantapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	c, err := NewClient(Config{BaseURL: s.URL + "/api/v1", APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func TestCreateAndQuery(t *testing.T) {
	calls := 0
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "POST" || r.Header.Get("X-API-Key") != "test-key" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("bad request headers")
		}
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		switch calls {
		case 1:
			if r.URL.Path != "/api/v1/third-party/orders/direct" || r.Header.Get("Idempotency-Key") != "business-1" {
				t.Error("bad create route/key")
			}
			if string(body["orderType"]) != `"card_key"` {
				t.Error("bad orderType")
			}
			w.WriteHeader(201)
		case 2:
			if r.URL.Path != "/api/v1/third-party/orders/query" || string(body["order_no"]) != `"order-1"` {
				t.Error("bad query")
			}
		}
		fmt.Fprint(w, `{"code":0,"data":{"order_no":"order-1","status":"pending_verification","payment_confirmed":false,"subscription_verification_state":"needs_attention","payment_amount":"15.75"}}`)
	})
	o, err := c.CreateOrder(context.Background(), "business-1", CreateOrderRequest{OrderType: "card_key", CardKey: "cdk-test", Token: json.RawMessage(`{"sso":"test"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if o.Status != StatusPendingVerification || o.Terminal() || !o.NeedsAttention() || o.ShouldPoll() {
		t.Fatalf("incorrect verification classification: %+v", o)
	}
	o, err = c.QueryOrder(context.Background(), o.OrderNo)
	if err != nil {
		t.Fatal(err)
	}
	if o.PaymentAmount == nil || *o.PaymentAmount != "15.75" || o.PaymentConfirmed {
		t.Fatal("amount or payment status changed")
	}
}
func TestStates(t *testing.T) {
	for _, tc := range []struct {
		s              Status
		terminal, poll bool
	}{{StatusPending, false, true}, {StatusProcessing, false, true}, {StatusPendingVerification, false, true}, {StatusSuccess, true, false}, {StatusFailed, true, false}, {"future_status", false, false}} {
		o := Order{Status: tc.s}
		if o.Terminal() != tc.terminal || o.ShouldPoll() != tc.poll {
			t.Errorf("status %s", tc.s)
		}
	}
}
func TestErrors(t *testing.T) {
	for _, tc := range []struct {
		name, body   string
		status, code int
		api          bool
	}{{"conflict", `{"code":40904,"message":"SECRET","data":null}`, 409, 40904, true}, {"business", `{"code":40020,"message":"SECRET","data":null}`, 200, 40020, true}, {"missing_code", `{"data":{"order_no":"x"}}`, 200, 0, false}, {"null", `{"code":0,"data":null}`, 200, 0, false}, {"bad_json", `SECRET`, 200, 0, false}, {"http_error", `SECRET`, 503, 0, true}, {"missing_order", `{"code":0,"data":{}}`, 200, 0, false}} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) })
			_, err := c.QueryOrder(context.Background(), "order")
			if err == nil || strings.Contains(err.Error(), "SECRET") {
				t.Fatalf("unsafe/missing error: %v", err)
			}
			var api *APIError
			if errors.As(err, &api) != tc.api {
				t.Fatalf("error type %T", err)
			}
			if api != nil && (api.Code != tc.code || api.HTTPStatus != tc.status) {
				t.Fatal(api)
			}
		})
	}
}
func TestBatchAndValidation(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			OrderNo []string `json:"order_no"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		if len(in.OrderNo) != 3 || in.OrderNo[0] != in.OrderNo[2] {
			t.Error("batch changed")
		}
		fmt.Fprint(w, `{"code":0,"data":[{"order_no":"a","status":"failed"},{"order_no":"a","status":"failed"}]}`)
	})
	out, err := c.QueryOrders(context.Background(), []string{"a", "missing", "a"})
	if err != nil || len(out) != 2 {
		t.Fatalf("%v %v", out, err)
	}
	for _, ids := range [][]string{nil, make([]string, 101), {""}} {
		if _, err := c.QueryOrders(context.Background(), ids); err == nil {
			t.Fatal("invalid batch accepted")
		}
	}
	if _, err := c.CreateOrder(context.Background(), "", CreateOrderRequest{}); err == nil {
		t.Fatal("missing key accepted")
	}
}
func TestNoRedirectNoSensitiveFormatting(t *testing.T) {
	destinationHits := 0
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { destinationHits++ }))
	defer dst.Close()
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, dst.URL, 307) })
	if _, err := c.QueryOrder(context.Background(), "x"); err == nil {
		t.Fatal("redirect accepted")
	}
	if destinationHits != 0 {
		t.Fatal("credentials redirected")
	}
	r := CreateOrderRequest{CardNumber: "sensitive-number", CVV: "secret-cvv", Token: json.RawMessage(`{"secret":"token"}`)}
	for _, s := range []string{fmt.Sprintf("%v", r), fmt.Sprintf("%+v", r), fmt.Sprintf("%#v", r)} {
		if strings.Contains(s, "sensitive-number") || strings.Contains(s, "secret-cvv") {
			t.Fatal("sensitive formatting")
		}
	}
}
func TestCancellation(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) { t.Error("cancelled request dispatched") })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.QueryOrder(ctx, "order")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("%v", err)
	}
}
