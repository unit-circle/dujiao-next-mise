package integrationtest

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/stretchr/testify/require"
)

func TestBitgetPayout(t *testing.T) {
	for _, mode := range []string{"anysh", "success", "timeout", "denied", "unrecognized", "changed", "cancel", "removed", "wrong-record"} {
		t.Run(mode, func(t *testing.T) {
			f := newFundingHTTPFixture(t)
			p := f.configure(t, false)
			const base = "/exchange/payout"
			const dest = "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			const ct = "0xcccccccccccccccccccccccccccccccccccccccc"
			const key = "mock-out-key"
			const secret = "mock-out-secret"
			const pass = "mock-out-passphrase"
			fee := "0.07"
			n := 0
			var id string
			http.DefaultTransport = fundingMockTransport(func(r *http.Request) (*http.Response, error) {
				if mode == "anysh" {
					switch r.URL.Host {
					case "card.anysh.cc":
						require.Equal(t, "GET", r.Method)
						require.Equal(t, "/api/v1/external/wallet", r.URL.Path)
						return replyJSON(map[string]string{"balance": fmt.Sprint(10 + n*10), "currency": "USD"})
					case "rpc.plasma.to":
						return mockFinalizedToken(t, r, dest, ct, "0x2611", 6, 10000000)
					}
				}
				require.Equal(t, "api.bitget.com", r.URL.Host)
				var data any
				var body []byte
				if r.Body != nil {
					body, _ = io.ReadAll(r.Body)
				}
				if strings.HasPrefix(r.URL.Path, "/api/v3/") {
					mac := hmac.New(sha256.New, []byte(secret))
					mac.Write([]byte(r.Header.Get("ACCESS-TIMESTAMP") + r.Method + r.URL.RequestURI() + string(body)))
					require.Equal(t, base64.StdEncoding.EncodeToString(mac.Sum(nil)), r.Header.Get("ACCESS-SIGN"))
					require.Equal(t, key, r.Header.Get("ACCESS-KEY"))
					require.Equal(t, pass, r.Header.Get("ACCESS-PASSPHRASE"))
				}
				switch r.URL.Path {
				case "/api/v2/spot/public/coins":
					data = []any{map[string]any{"coin": "USDT", "chains": []any{map[string]string{"chain": "Plasma", "needTag": "false", "withdrawable": "true", "contractAddress": ct, "withdrawFee": fee, "minWithdrawAmount": "5", "withdrawMinScale": "6", "withdrawStep": "0", "extraWithdrawFee": "0"}}}}
				case "/api/v3/account/funding-assets":
					data = []any{map[string]string{"coin": "USDT", "available": "20"}}
				case "/api/v3/account/withdrawal":
					require.Equal(t, "POST", r.Method)
					n++
					var in map[string]string
					require.NoError(t, json.Unmarshal(body, &in))
					require.Equal(t, map[string]string{"address": dest, "size": "10", "coin": "USDT", "clientOid": id, "transferType": "on_chain", "accountType": "funding", "chain": "Plasma"}, in)
					switch mode {
					case "timeout":
						return nil, io.ErrUnexpectedEOF
					case "denied":
						return replyJSON(map[string]any{"code": "25620"})
					case "unrecognized":
						return replyJSON(map[string]any{"code": "40725"})
					}
					data = map[string]string{"orderId": "123", "clientOid": id}
				case "/api/v3/account/withdrawal-records":
					require.Equal(t, "GET", r.Method)
					data = []any{}
					if r.URL.Query().Get("clientOid") != "" {
						require.Equal(t, id, r.URL.Query().Get("clientOid"))
						to := dest
						if mode == "wrong-record" {
							to = supplierAddress
						}
						data = []any{map[string]string{"type": "withdraw", "dest": "on_chain", "toAddress": to, "orderId": "123", "clientOid": id, "size": "10", "coin": "usdt", "chain": "plasma", "recordId": "0x" + strings.Repeat("b", 64), "fee": "0.07", "status": "success"}}
					}
				default:
					t.Fatal("unexpected operation")
				}
				return replyJSON(map[string]any{"code": "00000", "data": data})
			})
			call := func(method, path string, body any) json.RawMessage {
				res := f.request(t, method, path, body)
				require.Zero(t, res.Code, "%s: %s", path, res.Message)
				return res.Data
			}
			if mode == "anysh" {
				call("PUT", "/anysh/credentials", map[string]any{"key": "demoID", "secret": "test-only-secret", "revision": p.Revision})
				p.Revision++
			}
			keys := map[string]any{"revision": p.Revision, "key": key, "secret": secret, "passphrase": pass}
			call("PUT", base+"/credentials", keys)
			policy, err := f.store.FundingPolicy(f.id)
			require.NoError(t, err)
			require.Equal(t, p.ExchangeSecrets, policy.ExchangeSecrets)
			require.NotEmpty(t, policy.PayoutSecrets)
			require.NotContains(t, policy.PayoutSecrets, secret)
			require.NotContains(t, string(call("GET", "", nil)), policy.PayoutSecrets)
			var b d.EVMBinding
			require.NoError(t, json.Unmarshal(call("POST", "/books/bitget", map[string]any{"asset": "USDT", "chain": "Plasma", "label": "wallet", "anysh": mode == "anysh", "address": dest, "contract": ct, "acknowledged": true}), &b))
			input := map[string]any{"revision": policy.Revision, "binding": b.ID, "address": dest, "chain": "Plasma", "asset": "USDT", "amount": "100"}
			require.NotZero(t, f.request(t, "POST", base+"/preview", input).Code)
			input["amount"] = "10"
			var row d.BitgetPayout
			require.NoError(t, json.Unmarshal(call("POST", base+"/preview", input), &row))
			require.Equal(t, "ready", row.State)
			id = row.ID
			require.Len(t, id, 32)
			confirm := map[string]any{"id": id, "acknowledged": true, "suffix": "123456"}
			require.NotZero(t, f.request(t, "POST", base+"/confirm", confirm).Code)
			require.Zero(t, n)
			confirm["suffix"] = "aaaaaa"
			switch mode {
			case "cancel":
				call("POST", base+"/cancel", confirm)
			case "removed":
				call("DELETE", "/books/bitget/"+b.ID, nil)
			case "changed":
				fee = "0.08"
			}
			result := f.request(t, "POST", base+"/confirm", confirm)
			if mode == "cancel" || mode == "changed" || mode == "removed" {
				require.NotZero(t, result.Code)
				require.Zero(t, n)
				return
			}
			require.Equal(t, 1, n)
			require.NotZero(t, f.request(t, "POST", base+"/confirm", confirm).Code)
			if mode == "denied" {
				require.NotZero(t, result.Code)
				require.Contains(t, string(call("GET", base, nil)), `"state":"rejected"`)
				return
			}
			if mode == "timeout" || mode == "unrecognized" {
				require.NotZero(t, result.Code)
			} else {
				require.Zero(t, result.Code)
			}
			require.NotZero(t, f.request(t, "POST", base+"/preview", input).Code)
			if mode == "wrong-record" {
				require.NotZero(t, f.request(t, "POST", base+"/lookup", confirm).Code)
				require.Contains(t, string(call("GET", base, nil)), `"state":"sent"`)
			} else {
				require.Contains(t, string(call("POST", base+"/lookup", confirm)), `"state":"completed"`)
				require.Contains(t, string(call("GET", base, nil)), `"actual_fee":"0.07"`)
			}
			if mode == "anysh" {
				for j := 0; j < 2; j++ {
					call("POST", "/anysh/deposits/"+id+"/check", nil)
				}
			}
			raw := call("GET", "/anysh/deposits", nil)
			var history []d.AnyshDeposit
			require.NoError(t, json.Unmarshal(raw, &history))
			if mode == "anysh" {
				require.Len(t, history, 1)
				require.Equal(t, "likely", history[0].Outcome, string(raw))
				require.Equal(t, "matched", history[0].Evidence)
				require.Equal(t, "10", history[0].Baseline)
				require.Equal(t, "20", history[0].Balance)
				require.Equal(t, "10", history[0].Change)
				require.NotContains(t, string(raw), "demoID")
				require.NotContains(t, string(raw), "test-only-secret")
			} else {
				require.Empty(t, history)
			}
			require.Equal(t, 1, n)
		})
	}
}

func mockFinalizedToken(t *testing.T, r *http.Request, dest, ct, chainID string, scale int, units uint64) (*http.Response, error) {
	t.Helper()
	require.Empty(t, r.Header.Get("X-MBX-APIKEY"))
	require.Empty(t, r.Header.Get("ACCESS-KEY"))
	var q struct{ Method string }
	require.NoError(t, json.NewDecoder(r.Body).Decode(&q))
	var res any
	hash, block := "0x"+strings.Repeat("b", 64), "0x"+strings.Repeat("e", 64)
	switch q.Method {
	case "eth_chainId":
		res = chainID
	case "eth_getTransactionReceipt":
		res = map[string]any{"transactionHash": hash, "blockHash": block, "blockNumber": "0x12", "status": "0x1", "logs": []any{map[string]any{"blockHash": block, "transactionHash": hash, "logIndex": "0x0", "address": ct, "topics": []string{"0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef", hash, "0x" + strings.Repeat("0", 24) + dest[2:]}, "data": fmt.Sprintf("0x%064x", units)}}}
	case "eth_getBlockByNumber":
		res = map[string]string{"hash": block, "number": "0x12", "timestamp": fmt.Sprintf("0x%x", time.Now().Unix())}
	case "eth_call":
		res = fmt.Sprintf("0x%064x", scale)
	default:
		t.Fatal("unexpected RPC")
	}
	return replyJSON(map[string]any{"jsonrpc": "2.0", "id": 1, "result": res})
}
