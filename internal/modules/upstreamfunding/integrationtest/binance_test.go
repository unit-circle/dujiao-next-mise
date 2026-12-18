package integrationtest

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/stretchr/testify/require"
)

func TestBinanceIndependentManualWithdrawal(t *testing.T) {
	t.Run("ordinary", func(t *testing.T) { testBinanceIndependentManualWithdrawal(t, false) })
	t.Run("anysh", func(t *testing.T) { testBinanceIndependentManualWithdrawal(t, true) })
}

func testBinanceIndependentManualWithdrawal(t *testing.T, tagged bool) {
	f := newFundingHTTPFixture(t)
	const addr = "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const ct = "0xcccccccccccccccccccccccccccccccccccccccc"
	fee, travel := "0.1", "NIL"
	free := "100"
	white, permit, timeout := false, true, false
	var posted string
	rejected := false
	network, txhash := "MATIC", "mocktx"
	if tagged {
		network, txhash = "BSC", "0x"+strings.Repeat("b", 64)
	}
	sends := 0
	http.DefaultTransport = fundingMockTransport(func(r *http.Request) (*http.Response, error) {
		if tagged && r.URL.Host == "bsc-dataseed.bnbchain.org" {
			return mockFinalizedToken(t, r, addr, ct, "0x38", 18, 9900000000000000000)
		}
		require.Equal(t, "api.binance.com", r.URL.Host)
		require.Equal(t, "mock-binance", r.Header.Get("X-MBX-APIKEY"))
		require.Empty(t, r.Header.Get("OK-ACCESS-KEY"))
		require.NoError(t, r.ParseForm())
		signature := r.Form.Get("signature")
		r.Form.Del("signature")
		mac := hmac.New(sha256.New, []byte("mock-spot-secret"))
		mac.Write([]byte(r.Form.Encode()))
		require.Equal(t, hex.EncodeToString(mac.Sum(nil)), signature)
		if r.Method != "GET" {
			require.Equal(t, "/sapi/v1/capital/withdraw/apply", r.URL.Path)
		}
		switch r.URL.Path {
		case "/sapi/v1/account/apiRestrictions":
			return replyJSON(map[string]bool{"ipRestrict": true, "enableReading": true, "enableWithdrawals": permit})
		case "/sapi/v1/localentity/questionnaire-requirements":
			return replyJSON(map[string]string{"questionnaireCountryCode": travel})
		case "/sapi/v1/capital/withdraw/address/list":
			return replyJSON([]any{map[string]any{"coin": "USDT", "network": network, "address": addr, "whiteStatus": white}})
		case "/sapi/v1/capital/config/getall":
			return replyJSON([]any{map[string]any{"coin": "USDT", "free": free, "withdrawAllEnable": true, "networkList": []any{map[string]any{
				"coin": "USDT", "network": network, "withdrawEnable": true, "withdrawTag": false, "withdrawFee": fee, "withdrawMin": "1", "withdrawMax": "200", "withdrawIntegerMultiple": "0.01", "contractAddress": ct}}}})
		case "/sapi/v1/capital/withdraw/apply":
			sends++
			require.Equal(t, "POST", r.Method)
			require.Empty(t, r.URL.RawQuery)
			require.Equal(t, "0", r.Form.Get("walletType"))
			require.Equal(t, "10", r.Form.Get("amount"))
			require.Equal(t, addr, r.Form.Get("address"))
			require.Equal(t, network, r.Form.Get("network"))
			posted = r.Form.Get("withdrawOrderId")
			if rejected {
				res, e := replyJSON(map[string]any{"code": -4026, "msg": "untrusted text"})
				res.StatusCode = 400
				return res, e
			}
			if timeout {
				return nil, errors.New("mock timeout")
			}
			return replyJSON(map[string]string{"id": "remote"})
		case "/sapi/v1/capital/withdraw/history":
			require.Equal(t, posted, r.Form.Get("withdrawOrderId"))
			if timeout {
				return replyJSON([]any{})
			}
			return replyJSON([]any{map[string]any{"id": "remote", "withdrawOrderId": posted, "address": addr, "network": network, "coin": "USDT", "amount": "9.90", "transactionFee": "0.10", "txId": txhash, "status": 6}})
		}
		t.Fatalf("unexpected route %s", r.URL.Path)
		return nil, nil
	})
	call := func(method, path string, in any) json.RawMessage {
		res := f.request(t, method, path, in)
		require.Zero(t, res.Code, "%s %s", path, res.Message)
		require.NotContains(t, string(res.Data), "mock-spot-secret")
		return res.Data
	}
	fail := func(path string, in any) { t.Helper(); require.NotZero(t, f.request(t, "POST", path, in).Code) }
	keys := map[string]any{"key": "mock-binance", "secret": "mock-spot-secret", "revision": 0}
	call("PUT", "/binance/credentials", keys)
	p, e := f.store.FundingPolicy(f.id)
	require.NoError(t, e)
	require.NotEmpty(t, p.BinanceSecrets)
	require.NotContains(t, p.BinanceSecrets, "mock-")
	require.NotContains(t, string(call("GET", "", nil)), p.BinanceSecrets)
	call("GET", "/books/binance/networks?asset=USDT", nil)
	book := map[string]any{"anysh": tagged, "address": addr, "label": "日常钱包", "chain": network, "asset": "USDT", "contract": ct, "acknowledged": true}
	fail("/books/binance", book)
	white = true
	var entry d.EVMBinding
	require.NoError(t, json.Unmarshal(call("POST", "/books/binance", book), &entry))
	require.Equal(t, "日常钱包", entry.Label)
	require.JSONEq(t, "[]", string(call("GET", "/books/bitget", nil)))
	require.NotZero(t, f.request(t, "DELETE", "/books/bitget/"+entry.ID, nil).Code)
	preview := map[string]string{"binding": entry.ID, "amount": "10"}
	for _, bad := range []string{"0", "100.01", "10.001"} {
		fail("/binance/preview", map[string]string{"binding": entry.ID, "amount": bad})
	}
	// A withdrawal of 10 includes the fee. Both preview and submission must
	// work with exactly 10 free, including when the destination is Anysh.
	free = "10"
	fee = "10"
	fail("/binance/preview", preview)
	fee = "0.1"
	var row d.BinanceOrder
	start := func() map[string]any {
		require.NoError(t, json.Unmarshal(call("POST", "/binance/preview", preview), &row))
		return map[string]any{"id": row.ID, "suffix": "aaaaaa", "acknowledged": true, "address": supplierAddress, "amount": "80"}
	}
	confirm := start()
	require.NoError(t, gormdb.DB.Model(&d.BinanceOrder{}).Where("id = ?", row.ID).Update("expires", time.Now().UTC().Add(-time.Minute)).Error)
	fail("/binance/confirm", confirm)
	confirm = start()
	fail("/binance/preview", preview)
	fail("/binance/confirm", map[string]any{"id": row.ID, "suffix": "wrong", "acknowledged": true})
	require.NoError(t, gormdb.DB.Model(&d.BinanceOrder{}).Where("id = ?", row.ID).Update("admin_id", 8).Error)
	fail("/binance/confirm", confirm)
	require.NoError(t, gormdb.DB.Model(&d.BinanceOrder{}).Where("id = ?", row.ID).Update("admin_id", 7).Error)
	permit = false
	fail("/binance/confirm", confirm)
	permit = true
	travel = "AE"
	fail("/binance/confirm", confirm)
	travel = "NIL"
	white = false
	fail("/binance/confirm", confirm)
	white = true
	free = "9.99"
	fail("/binance/confirm", confirm)
	free = "10"
	fee = "0.2"
	fail("/binance/confirm", confirm)
	fee = "0.1"
	call("POST", "/binance/cancel", confirm)
	fail("/binance/confirm", confirm)
	require.Zero(t, sends)
	for _, lost := range []bool{false, true} {
		timeout = lost
		confirm = start()
		if lost {
			fail("/binance/confirm", confirm)
			fail("/binance/lookup", confirm)
		} else {
			call("POST", "/binance/confirm", confirm)
		}
		require.Equal(t, row.ID, posted)
		due, err := f.store.DueBinanceChecks(time.Now().UTC().Add(time.Minute))
		require.NoError(t, err)
		require.Len(t, due, 1)
		fail("/binance/confirm", confirm)
		fail("/binance/cancel", confirm)
		fail("/binance/preview", preview)
		keys["revision"] = p.Revision
		require.NotZero(t, f.request(t, "PUT", "/binance/credentials", keys).Code)
		timeout = false
		checked := string(call("POST", "/binance/lookup", confirm))
		require.Contains(t, checked, "completed")
		require.Contains(t, checked, `"receipt_state":"exchange_only"`)
		require.Contains(t, checked, `"actual_fee":"0.1"`)
		require.Contains(t, checked, `"net":"9.9"`)
		if tagged && !lost {
			proof := string(call("POST", "/anysh/deposits/"+row.ID+"/check", nil))
			require.Contains(t, proof, `"evidence":"matched"`)
			require.Contains(t, proof, `"outcome":"noBaseline"`)
			require.Contains(t, proof, `"amount":"9.9"`)
		}
		due, err = f.store.DueBinanceChecks(time.Now().UTC().Add(time.Hour))
		require.NoError(t, err)
		require.Empty(t, due)
	}
	history, e := f.store.AnyshHistory(f.id)
	require.NoError(t, e)
	if tagged {
		require.Len(t, history, 2)
		for _, v := range history {
			require.Equal(t, "binance", v.Source)
			state, _, net, e := f.store.AnyshTransfer(v)
			require.NoError(t, e)
			require.Equal(t, "completed", state)
			require.Equal(t, "9.9", net)
			require.False(t, v.Overlap)
		}
	} else {
		require.Empty(t, history)
	}
	rejected = true
	confirm = start()
	res := f.request(t, "POST", "/binance/confirm", confirm)
	require.NotZero(t, res.Code)
	require.Contains(t, res.Message, "-4026")
	require.NotContains(t, res.Message, "untrusted")
	fail("/binance/confirm", confirm)
	call("POST", "/binance/cancel", start())
	require.Equal(t, 3, sends)
}
