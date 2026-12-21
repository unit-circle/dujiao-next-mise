package cardapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func testClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	c, err := NewClient(Config{BaseURL: s.URL + "/api/v1/external", APIKey: "test-key", Secret: "test-secret"})
	if err != nil {
		t.Fatal(err)
	}
	c.now = func() time.Time { return time.Unix(1789987200, 0) }
	c.nonce = func() (string, error) { return "0123456789abcdef", nil }
	return c
}
func TestSignCanonical(t *testing.T) {
	u, _ := url.Parse("https://example.test/api/v1/external/cards?z=3&a=z&a=a&a=a&space=a%20b")
	body := []byte(`{"amount":"10.00"}`)
	d := sha256.Sum256(body)
	canonical := "POST\n/api/v1/external/cards?a=a&a=a&a=z&space=a+b&z=3\n1789987200\n0123456789abcdef\n" + hex.EncodeToString(d[:])
	m := hmac.New(sha256.New, []byte("test-secret"))
	m.Write([]byte(canonical))
	want := hex.EncodeToString(m.Sum(nil))
	if got := Sign("test-secret", "post", u, "1789987200", "0123456789abcdef", body); got != want {
		t.Fatalf("signature mismatch %s", got)
	}
}
func TestReadEndpointsAndSigning(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if len(body) != 0 || r.Header.Get("Idempotency-Key") != "" || r.Header.Get("X-API-Key") != "test-key" {
			t.Error("bad GET headers/body")
		}
		if got, want := r.Header.Get("X-API-Signature"), Sign("test-secret", r.Method, r.URL, r.Header.Get("X-API-Timestamp"), r.Header.Get("X-API-Nonce"), body); got != want {
			t.Error("signature differs from transmitted request")
		}
		switch r.URL.Path {
		case "/api/v1/external/wallet":
			fmt.Fprint(w, `{"currency":"USD","balance":"9007199254740993.01"}`)
		case "/api/v1/external/products":
			fmt.Fprint(w, `{"items":[{"id":"prod","minimum_open_amount":"5.00","minimum_recharge_amount":"1.00","supported_countries":["US"],"available":true}]}`)
		case "/api/v1/external/cards":
			if r.URL.RawQuery != "page=2&page_size=20" {
				t.Error(r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"items":[{"card_id":"vc_1","card_number":"sensitive","cvv":"private","balance":"2.30"}],"page":2,"page_size":20,"total":1}`)
		case "/api/v1/external/cards/vc_1":
			fmt.Fprint(w, `{"card":{"card_id":"vc_1","card_number":"sensitive","cvv":"private","balance":"2.30","actions":{"recharge":true}},"operations":[],"transactions":[]}`)
		case "/api/v1/external/operations/op_1":
			fmt.Fprint(w, `{"id":"op_1","status":"PARTIAL_SUCCESS","amount":"10.00","fee_amount":"0.20"}`)
		default:
			t.Error(r.URL.Path)
		}
	})
	ctx := context.Background()
	w, err := c.GetWallet(ctx)
	if err != nil || w.Balance != "9007199254740993.01" {
		t.Fatalf("wallet: %v %v", w, err)
	}
	p, err := c.ListProducts(ctx)
	if err != nil || len(p.Items) != 1 || p.Items[0].MinimumOpenAmount != "5.00" {
		t.Fatalf("products: %v", err)
	}
	cards, err := c.ListCards(ctx, 2, 20)
	if err != nil || cards.Total != 1 {
		t.Fatal(err)
	}
	detail, err := c.GetCard(ctx, "vc_1")
	if err != nil || !detail.Card.Actions["recharge"] {
		t.Fatal(err)
	}
	op, err := c.GetOperation(ctx, "op_1")
	if err != nil || !op.Status.Terminal() || op.Status == StatusSuccess {
		t.Fatal("partial success lost")
	}
	for _, v := range []any{cards, detail, detail.Card} {
		for _, format := range []string{"%v", "%+v", "%#v"} {
			text := fmt.Sprintf(format, v)
			if strings.Contains(text, "sensitive") || strings.Contains(text, "private") {
				t.Fatal("card secret in formatting")
			}
		}
	}
}
func TestAsyncPosts(t *testing.T) {
	var previousBody string
	calls := 0
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.Header.Get("Idempotency-Key") != "business-1" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("bad POST")
		}
		if r.Header.Get("X-API-Signature") != Sign("test-secret", r.Method, r.URL, r.Header.Get("X-API-Timestamp"), r.Header.Get("X-API-Nonce"), body) {
			t.Error("bad body signing")
		}
		var in map[string]json.RawMessage
		json.Unmarshal(body, &in)
		if r.URL.Path == "/api/v1/external/cards" {
			if string(in["initial_amount"]) != `"5.00"` {
				t.Error("amount not string")
			}
			if previousBody != "" && previousBody != string(body) {
				t.Error("retry body changed")
			}
			previousBody = string(body)
		} else if string(in["amount"]) != `"10.00"` {
			t.Error("amount changed")
		}
		w.WriteHeader(202)
		fmt.Fprint(w, `{"operation_id":"op_1","operation_ids":["op_1","op_2"],"status":"PENDING","initial_funding":{"pending_amount":"10.00"},"pricing":{"total_debit":"10.60"}}`)
	})
	ctx := context.Background()
	in := IssueCardsRequest{RequestNo: "order-20260929", ProductID: "product-1", CardCount: 2, InitialAmount: "5.00"}
	for i := 0; i < 2; i++ {
		out, err := c.IssueCards(ctx, "business-1", in)
		if err != nil || out.Status.Terminal() || len(out.OperationIDs) != 2 {
			t.Fatalf("%v %v", out, err)
		}
	}
	out, err := c.RechargeCard(ctx, "vc_1", "business-1", RechargeRequest{RequestNo: "recharge-1", Amount: "10.00"})
	if err != nil || out.Status != StatusPending || calls != 3 {
		t.Fatalf("%v %v %d", out, err, calls)
	}
}
func TestErrorsAndMalformedResponses(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		api    bool
	}{{422, `{"error":{"code":"CARD_ISSUE_REQUEST_NO_INVALID","message":"SECRET","details":{"card_number":"SECRET"}},"request_id":"req_1"}`, true}, {200, `{"error":{"code":"FAIL","message":"SECRET"}}`, true}, {503, `SECRET`, true}, {200, `SECRET`, false}, {200, `null`, false}, {200, `{"balance":1.5}`, false}} {
		t.Run(fmt.Sprint(tc.status, tc.body), func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) })
			_, err := c.GetWallet(context.Background())
			if err == nil || strings.Contains(err.Error(), "SECRET") {
				t.Fatalf("unsafe/missing error %v", err)
			}
			var api *APIError
			if errors.As(err, &api) != tc.api {
				t.Fatalf("wrong error type %T", err)
			}
			if api != nil && tc.status == 422 && (api.Code != "CARD_ISSUE_REQUEST_NO_INVALID" || api.RequestID != "req_1") {
				t.Fatal("lost error fields")
			}
		})
	}
}
func TestValidationAndStatus(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) { t.Error("invalid request sent") })
	ctx := context.Background()
	for _, amount := range []string{"0", "0.00", "-1", "1e2", "NaN", "1.2.3", " 1.0"} {
		if _, err := c.RechargeCard(ctx, "vc_1", "key", RechargeRequest{RequestNo: "request-1", Amount: amount}); err == nil {
			t.Errorf("accepted %q", amount)
		}
	}
	for _, id := range []string{"", "..", "a/b", "a?b", "a#b"} {
		if _, err := c.GetCard(ctx, id); err == nil {
			t.Error("invalid ID accepted")
		}
	}
	if _, err := c.ListCards(ctx, 0, 101); err == nil {
		t.Fatal("pagination accepted")
	}
	if _, err := c.IssueCards(ctx, "key", IssueCardsRequest{RequestNo: "12345678", ProductID: "p", InitialAmount: "1.00"}); err == nil {
		t.Fatal("invalid request_no")
	}
	if _, err := c.RechargeCard(ctx, "vc_1", "", RechargeRequest{RequestNo: "request-1", Amount: "1.00"}); err == nil {
		t.Fatal("missing key")
	}
	for _, s := range []OperationStatus{StatusCreated, StatusPending, "NEW_UNKNOWN"} {
		if s.Terminal() {
			t.Error(s)
		}
	}
	for _, s := range []OperationStatus{StatusSuccess, StatusFailed, StatusPartialSuccess, StatusRefunded} {
		if !s.Terminal() {
			t.Error(s)
		}
	}
}
func TestNonceAndCancellation(t *testing.T) {
	a, err := randomNonce()
	if err != nil {
		t.Fatal(err)
	}
	b, err := randomNonce()
	if err != nil || a == b || len(a) != 48 {
		t.Fatal("nonce failure")
	}
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) { t.Error("cancelled request sent") })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = c.GetWallet(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestRedirectBlocked(t *testing.T) {
	hits := 0
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer dst.Close()
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, dst.URL, 307) })
	if _, err := c.GetWallet(context.Background()); err == nil || hits != 0 {
		t.Fatal("redirect followed")
	}
}
