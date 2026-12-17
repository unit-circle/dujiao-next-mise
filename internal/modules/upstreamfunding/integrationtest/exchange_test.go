package integrationtest

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestExchangeSeparatePreviewAndDeposit(t *testing.T) {
	f := newFundingHTTPFixture(t)
	p := f.configure(t, false)
	const dest = "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const wallet = "0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const ct = "0xcccccccccccccccccccccccccccccccccccccccc"
	tx := "0x" + strings.Repeat("d", 64)
	address, status := dest, "pending"
	var sent map[string]string
	sends := 0
	http.DefaultTransport = fundingMockTransport(func(r *http.Request) (*http.Response, error) {
		var data any
		code := "00000"
		if r.URL.Host == "api.bitget.com" {
			require.Equal(t, "GET", r.Method)
			require.Empty(t, r.Header.Get("OK-ACCESS-KEY"))
			if strings.HasPrefix(r.URL.Path, "/api/v3/account/") {
				mac := hmac.New(sha256.New, []byte("mock-b-secret"))
				mac.Write([]byte(r.Header.Get("ACCESS-TIMESTAMP") + "GET" + r.URL.RequestURI()))
				require.Equal(t, base64.StdEncoding.EncodeToString(mac.Sum(nil)), r.Header.Get("ACCESS-SIGN"))
				require.Equal(t, "mock-b-key", r.Header.Get("ACCESS-KEY"))
				require.Equal(t, "mock-b-pass", r.Header.Get("ACCESS-PASSPHRASE"))
			} else {
				require.Empty(t, r.Header.Get("ACCESS-KEY"))
			}
			switch r.URL.Path {
			case "/api/v3/account/funding-assets":
				data = []any{map[string]string{"coin": "USDT", "available": "123.45"}}
			case "/api/v2/spot/public/coins":
				data = []any{map[string]any{"coin": "USDT", "chains": []any{map[string]string{"chain": "Plasma", "needTag": "false", "contractAddress": ct, "withdrawable": "true", "rechargeable": "true", "withdrawFee": "0.012", "minDepositAmount": "0.1", "minWithdrawAmount": "5", "withdrawMinScale": "6", "withdrawStep": "0", "extraWithdrawFee": "0"}}}}
			case "/api/v3/account/deposit-address":
				require.Equal(t, "Plasma", r.URL.Query().Get("chain"))
				data = map[string]string{"coin": "USDT", "chain": "plasma", "address": address}
			case "/api/v3/account/deposit-records":
				data = []any{map[string]string{"recordId": tx, "coin": "usdt", "type": "deposit", "dest": "on_chain", "size": "8.000", "chain": "plasma", "toAddress": dest, "status": status, "createdTime": strconv.FormatInt(time.Now().UnixMilli(), 10)}}
			default:
				t.Fatalf("unexpected Bitget operation %s", r.URL.Path)
			}
		} else {
			require.Equal(t, "www.okx.com", r.URL.Host)
			require.Empty(t, r.Header.Get("ACCESS-KEY"))
			code = "0"
			switch r.URL.Path {
			case "/api/v5/asset/currencies":
				data = []any{map[string]any{"ccy": "USDT", "chain": "USDT-Plasma", "ctAddr": ct, "canWd": true, "minWd": "1", "maxWd": "50", "wdTickSz": "6", "fee": "0.01"}}
			case "/api/v5/asset/balances":
				data = []any{map[string]string{"ccy": "USDT", "availBal": "50"}}
			case "/api/v5/asset/withdrawal":
				sends++
				require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
				require.Equal(t, dest, sent["toAddr"])
				data = []any{map[string]string{"clientId": sent["clientId"], "wdId": "w1"}}
			case "/api/v5/asset/withdrawal-history":
				data = []any{map[string]string{"clientId": sent["clientId"], "wdId": "w1", "ccy": "USDT", "amt": "8", "to": dest, "chain": "USDT-Plasma", "state": "2", "txId": tx}}
			default:
				t.Fatalf("unexpected OKX call %s", r.URL.Path)
			}
		}
		return replyJSON(map[string]any{"code": code, "data": data})
	})
	call := func(method, path string, in any) json.RawMessage {
		res := f.request(t, method, path, in)
		require.Zero(t, res.Code, "%s %s", path, res.Message)
		return res.Data
	}
	call("PUT", "", map[string]any{"revision": p.Revision, "bitget_address": wallet, "exchange_address": dest})
	call("PUT", "/exchange/credentials", map[string]any{"revision": p.Revision + 1, "key": "mock-b-key", "secret": "mock-b-secret", "passphrase": "mock-b-pass"})
	policy, e := f.store.FundingPolicy(f.id)
	require.NoError(t, e)
	require.NotEmpty(t, policy.ExchangeSecrets)
	require.NotContains(t, policy.ExchangeSecrets, "mock-")
	require.NotContains(t, string(call("GET", "", nil)), policy.ExchangeSecrets)
	require.Contains(t, string(call("GET", "/exchange?asset=USDT&chain=Plasma", nil)), `"matches":true`)
	preview := map[string]any{"revision": policy.Revision, "asset": "USDT", "address": wallet, "chain": "Plasma", "amount": "6"}
	require.Contains(t, string(call("POST", "/exchange/preview", preview)), `"preview_only":true`)
	const another = "0xdddddddddddddddddddddddddddddddddddddddd"
	var entry d.EVMBinding
	require.NoError(t, json.Unmarshal(call("POST", "/books/bitget", map[string]any{"anysh": true, "label": "备注", "asset": "USDT", "chain": "Plasma", "contract": ct, "address": another, "acknowledged": true}), &entry))
	require.Equal(t, "备注", entry.Label)
	require.True(t, entry.Anysh)
	preview["binding"] = entry.ID
	require.NotZero(t, f.request(t, "POST", "/exchange/preview", preview).Code)
	preview["address"] = another
	require.Contains(t, string(call("POST", "/exchange/preview", preview)), another)
	call("DELETE", "/books/bitget/"+entry.ID, nil)
	require.NotZero(t, f.request(t, "POST", "/exchange/preview", preview).Code)
	delete(preview, "binding")
	preview["address"] = supplierAddress
	require.NotZero(t, f.request(t, "POST", "/exchange/preview", preview).Code)
	require.Zero(t, sends)
	bind := map[string]any{"asset": "USDT", "label": "exchange", "address": dest, "acknowledged": true, "networks": []any{map[string]string{"chain": "USDT-Plasma", "contract": ct}}}
	bind["anysh"] = true
	require.NotZero(t, f.request(t, "POST", "/evm/bindings", bind).Code)
	bind["address"] = another
	call("POST", "/evm/bindings", bind)
	var tagged struct{ Bindings []d.EVMBinding }
	require.NoError(t, json.Unmarshal(call("GET", "/evm", nil), &tagged))
	require.Len(t, tagged.Bindings, 1)
	require.True(t, tagged.Bindings[0].Anysh)
	require.Zero(t, sends)
	call("DELETE", "/evm/bindings/"+tagged.Bindings[0].ID, nil)
	delete(bind, "anysh")
	bind["address"] = dest
	call("POST", "/evm/bindings", bind)
	var view struct{ Bindings []d.EVMBinding }
	require.NoError(t, json.Unmarshal(call("GET", "/evm", nil), &view))
	require.Len(t, view.Bindings, 1)
	id := uuid.NewString()
	in := map[string]any{"id": id, "binding": view.Bindings[0].ID, "amount": "8"}
	call("POST", "/evm/preview", in)
	address = wallet
	require.NotZero(t, f.request(t, "POST", "/evm/confirm", in).Code)
	require.Zero(t, sends)
	address = dest
	call("POST", "/evm/confirm", in)
	call("POST", "/evm/confirm", in)
	require.Equal(t, 1, sends)
	require.Contains(t, string(call("POST", "/evm/lookup", in)), `"receipt_state":"pending"`)
	due, e := f.store.DueBitgetChecks(time.Now().Add(time.Hour), 5)
	require.NoError(t, e)
	require.Len(t, due, 1)
	status = "success"
	require.Contains(t, string(call("POST", "/evm/lookup", in)), `"receipt_state":"received"`)
	require.Equal(t, 1, sends)
}
