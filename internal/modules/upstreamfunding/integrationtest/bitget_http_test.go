package integrationtest

import (
	"encoding/json"
	"net/http"
	"testing"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/stretchr/testify/require"
)

func TestBitgetConfirmationUsesSavedPreviewAtHTTPBoundary(t *testing.T) {
	f := newFundingHTTPFixture(t)
	policy := f.configure(t, false)
	const wallet = "0x2222222222222222222222222222222222222222"
	require.Zero(t, f.request(t, http.MethodPut, "", map[string]any{"revision": policy.Revision, "bitget_address": wallet}).Code)
	var clientID string
	var sends int
	http.DefaultTransport = fundingMockTransport(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "www.okx.com", r.URL.Host)
		var data any
		switch r.URL.Path {
		case "/api/v5/asset/currencies":
			data = []map[string]any{{"ccy": "USDT", "chain": "USDT-Polygon", "ctAddr": d.PolygonUSDT, "fee": "0.0036", "feeCcy": "USDT", "minWd": "1", "maxWd": "100", "wdTickSz": "6", "canWd": true}}
		case "/api/v5/asset/balances":
			data = []map[string]string{{"ccy": "USDT", "availBal": "100"}}
		case "/api/v5/asset/withdrawal":
			require.Equal(t, http.MethodPost, r.Method)
			var body map[string]string
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Equal(t, wallet, body["toAddr"])
			require.Equal(t, "10.3", body["amt"])
			require.Equal(t, "USDT-Polygon", body["chain"])
			sends++
			clientID = body["clientId"]
			data = []map[string]string{{"clientId": clientID, "wdId": "mock-wd"}}
		case "/api/v5/asset/withdrawal-history":
			require.NotEmpty(t, clientID)
			require.Equal(t, clientID, r.URL.Query().Get("clientId"))
			data = []map[string]string{{"clientId": clientID, "wdId": "mock-wd", "state": "2"}}
		default:
			t.Fatalf("unexpected mock route %s", r.URL.Path)
		}
		return replyJSON(map[string]any{"code": "0", "data": data})
	})
	id := "20000000-0000-4000-8000-000000000002"
	action := func(name string, body map[string]string) d.BitgetWithdrawal {
		t.Helper()
		body["id"] = id
		res := f.request(t, http.MethodPost, "/bitget/"+name, body)
		require.Zero(t, res.Code, res.Message)
		var row d.BitgetWithdrawal
		require.NoError(t, json.Unmarshal(res.Data, &row))
		return row
	}
	quote := action("preview", map[string]string{"amount": "10.30"})
	require.Equal(t, "10.3036", quote.Total)
	require.Equal(t, wallet, quote.Address)
	require.Zero(t, sends)
	confirm := map[string]string{"amount": "99", "address": supplierAddress}
	require.Equal(t, "sent", action("confirm", confirm).State)
	require.Equal(t, "sent", action("confirm", confirm).State)
	rotation := map[string]any{"revision": policy.Revision + 1, "key": "mock-new", "secret": "mock-new", "passphrase": "mock-new"}
	require.NotZero(t, f.request(t, http.MethodPut, "", rotation).Code)
	require.Equal(t, "completed", action("lookup", map[string]string{}).State)
	require.Equal(t, 1, sends)
	require.Zero(t, f.request(t, http.MethodPut, "", rotation).Code)
}
