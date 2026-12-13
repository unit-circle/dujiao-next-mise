package integrationtest

import (
	"errors"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	gw "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gateway"
	"github.com/stretchr/testify/require"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOriginalWithdrawalLookup(t *testing.T) {
	const id = "abcdef123456"
	for _, tc := range []struct {
		name, body    string
		status        int
		found, failed bool
	}{
		{"found", `{"code":"0","data":[{"clientId":"abcdef123456","wdId":"829","state":"2"}]}`, 200, true, false},
		{"empty", `{"code":"0","data":[]}`, 200, false, false},
		{"different", `{"code":"0","data":[{"clientId":"wrong","wdId":"829","state":"2"}]}`, 200, false, true},
		{"denied", `{"code":"50120","msg":"sensitive"}`, 401, false, true},
		{"broken", `{"code":"0","data":null}`, 200, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			g := gw.New(&http.Client{Transport: fundingMockTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != "GET" || r.URL.RequestURI() != "/api/v5/asset/withdrawal-history?clientId="+id {
					t.Fatal(r.Method, r.URL)
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}, "")
			receipt, err := g.WithdrawalReceipt(t.Context(), id)
			if (err != nil) != tc.failed || (receipt != nil) != tc.found || calls != 1 {
				t.Fatal(receipt, err, calls)
			}
			if receipt != nil && receipt.WdID != "829" {
				t.Fatal(receipt)
			}
		})
	}
}
func TestWithdrawalRejectionEvidence(t *testing.T) {
	f := newFundingHTTPFixture(t)
	p := f.configure(t, false)
	row := d.FundingOrder{ID: "ac900000000000000000000000000008", Slot: &f.id, ConnectionID: f.id, Revision: p.Revision, USD: "85.00", Net: "85", Fee: "0.05", Address: supplierAddress, Chain: "USDT-Polygon", State: "ready", TradeID: "trade", SupplierID: "supplier-row", Expires: time.Now().Add(time.Hour)}
	require.NoError(t, f.store.ReserveFunding(&row))
	writes := 0
	before := http.DefaultTransport
	http.DefaultTransport = fundingMockTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/pay/check-status/trade":
			return replyJSON(map[string]any{"status_code": 200, "data": map[string]int{"status": 1}})
		case "/pay/checkout-counter-resp/trade":
			return replyJSON(map[string]any{"status_code": 200, "data": map[string]any{"trade_id": "trade", "currency": "USD", "amount": 85, "actual_amount": 85, "network": "polygon", "token": "USDT", "receive_address": supplierAddress, "status": 1, "expiration_time": row.Expires.UnixMilli()}})
		case "/api/v5/asset/currencies":
			return replyJSON(map[string]any{"code": "0", "data": []map[string]any{{"ccy": "USDT", "chain": "USDT-Polygon", "ctAddr": gw.PolygonUSDT, "fee": "0.05", "wdTickSz": "6", "minWd": "0.01", "maxWd": "10000", "canWd": true}}})
		case "/api/v5/asset/withdrawal":
			require.Equal(t, http.MethodPost, r.Method)
			writes++
			return replyJSON(map[string]any{"code": "58207", "msg": "PRIVATE", "data": []any{}})
		default:
			return before.RoundTrip(r)
		}
	})
	result := f.request(t, http.MethodPost, "/confirm", map[string]string{"id": row.ID})
	require.Zero(t, result.Code, result.Message)
	require.Equal(t, 1, writes)
	saved, err := f.store.OrderForConnection(f.id, row.ID)
	require.NoError(t, err)
	require.Equal(t, "blocked", saved.State)
	require.Equal(t, "wd:58207", saved.Issue)
	_, err = f.store.OrderForConnection(f.id+1, row.ID)
	require.Error(t, err)
	if gw.ConfirmedRejection(&gw.BalanceError{Code: "58207", Status: 503}) || gw.ConfirmedRejection(&gw.BalanceError{Code: "50004", Status: 200}) {
		t.Fatal("uncertain request treated as rejected")
	}
	if gw.WithdrawalIssue(errors.New("PRIVATE")) != "wd:response" {
		t.Fatal("unsanitized error")
	}
}
