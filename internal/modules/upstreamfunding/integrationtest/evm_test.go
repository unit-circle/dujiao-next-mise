package integrationtest

import (
	"encoding/json"
	"errors"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"testing"
	"time"
)

func TestEVMWithdrawalFlow(t *testing.T) {
	t.Run("ordinary", func(t *testing.T) { testEVMWithdrawalFlow(t, false) })
	t.Run("anysh", func(t *testing.T) { testEVMWithdrawalFlow(t, true) })
}

func testEVMWithdrawalFlow(t *testing.T, tagged bool) {
	f := newFundingHTTPFixture(t)
	f.configure(t, false)
	const addr = "0x2222222222222222222222222222222222222222"
	const contract = "0x3333333333333333333333333333333333333333"
	fee, balance, status, refusal := "0.001", "4", "2", ""
	var sends int
	var last map[string]string
	var broken, timeout bool
	http.DefaultTransport = fundingMockTransport(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "www.okx.com", r.URL.Host)
		require.NotEmpty(t, r.Header.Get("OK-ACCESS-SIGN"))
		asset := r.URL.Query().Get("ccy")
		var data any
		switch r.URL.Path {
		case "/api/v5/asset/currencies":
			ct := contract
			if asset == "ETH" {
				ct = ""
			}
			list := []any{}
			for _, n := range []string{"Base", "Arbitrum One", "TRC20", "Solana", "Polygon", "Unknown", "Optimism", "Linea", "Scroll"} {
				list = append(list, map[string]any{"ccy": asset, "chain": asset + "-" + n, "fee": fee, "ctAddr": ct, "minWd": "0.01", "maxWd": "100", "wdTickSz": "8", "canWd": n != "Optimism", "needTag": n == "Linea", "feeCcy": map[bool]string{true: "BTC", false: asset}[n == "Scroll"]})
			}
			data = list
		case "/api/v5/asset/balances":
			data = []any{map[string]string{"ccy": asset, "availBal": balance}}
		case "/api/v5/asset/withdrawal":
			require.Equal(t, "POST", r.Method)
			sends++
			require.NoError(t, json.NewDecoder(r.Body).Decode(&last))
			if timeout {
				return nil, errors.New("connection lost")
			}
			if refusal != "" {
				return replyJSON(map[string]any{"code": refusal, "data": []any{}})
			}
			data = []any{map[string]string{"wdId": "123", "clientId": last["clientId"]}}
		case "/api/v5/asset/withdrawal-history":
			require.Equal(t, last["clientId"], r.URL.Query().Get("clientId"))
			to := addr
			if broken {
				to = supplierAddress
			}
			data = []any{map[string]string{"clientId": last["clientId"], "state": status, "wdId": "123", "to": to, "ccy": last["ccy"], "amt": last["amt"], "chain": last["chain"]}}
		default:
			t.Fatalf("unexpected route %s", r.URL)
		}
		return replyJSON(map[string]any{"code": "0", "data": data})
	})
	request := func(method, path string, body any, success bool) json.RawMessage {
		res := f.request(t, method, "/evm"+path, body)
		require.Equal(t, success, res.Code == 0, "%s %s: %s", method, path, res.Message)
		return res.Data
	}
	view := func() []d.EVMBinding {
		var v struct{ Bindings []d.EVMBinding }
		require.NoError(t, json.Unmarshal(request("GET", "", nil, true), &v))
		return v.Bindings
	}
	request("GET", "/networks?asset=ETH%26ccy%3DBTC", nil, false)
	for _, asset := range []string{"ETH", "USDC", "USDT"} {
		var nets struct{ Networks []d.EVMNetwork }
		require.NoError(t, json.Unmarshal(request("GET", "/networks?asset="+asset, nil, true), &nets))
		require.GreaterOrEqual(t, len(nets.Networks), 2)
		require.Equal(t, asset+"-Arbitrum One", nets.Networks[0].Chain)
		require.Equal(t, asset+"-Base", nets.Networks[1].Chain)
		require.LessOrEqual(t, len(nets.Networks), 3)
		binding := map[string]any{"anysh": tagged, "label": "Wallet", "address": addr, "asset": asset, "networks": nets.Networks[:2]}
		request("POST", "/bindings", binding, false)
		binding["acknowledged"] = true
		binding["address"] = "0x5aAeb6053F3E94C9b9A09f33669435E7Ef1BeAEd"
		request("POST", "/bindings", binding, false)
		binding["address"] = addr
		request("POST", "/bindings", binding, true)
		request("POST", "/bindings", binding, false)
		binding["networks"] = []map[string]string{{"chain": asset + "-Solana", "contract": contract}}
		request("POST", "/bindings", binding, false)
	}
	require.Len(t, view(), 6)
	var dest d.EVMBinding
	for _, v := range view() {
		if v.Chain == "ETH-Base" {
			dest = v
		}
	}
	require.NotEmpty(t, dest.ID)
	var id string
	preview := func(amount string, ok bool) {
		id = uuid.NewString()
		request("POST", "/preview", map[string]string{"id": id, "binding": dest.ID, "amount": amount}, ok)
	}
	act := func(path string, success bool) d.BitgetWithdrawal {
		data := request("POST", "/"+path, map[string]string{"id": id, "amount": "100", "address": supplierAddress, "asset": "USDT", "chain": "USDT-Polygon"}, success)
		var row d.BitgetWithdrawal
		if success {
			require.NoError(t, json.Unmarshal(data, &row))
		}
		return row
	}
	for _, a := range []string{"-1", "4", "0.001", "1.000000001", "1e-2", "0", "123"} {
		preview(a, false)
	}
	preview("1.23456789", true)
	require.NotZero(t, f.request(t, "POST", "/bitget/confirm", map[string]string{"id": id}).Code)
	require.Contains(t, string(f.request(t, "GET", "/bitget", nil).Data), `"evm_active":true`)
	fee = "0.002"
	require.Equal(t, "quote_changed", act("confirm", true).Issue)
	act("cancel", true)
	require.Zero(t, sends)
	preview("1.23456789", true)
	balance = "1"
	act("confirm", false)
	require.Zero(t, sends)
	balance = "4"
	row := act("confirm", true)
	require.Equal(t, "sent", row.State)
	require.Equal(t, "1.23656789", row.Total)
	require.Equal(t, "ETH", last["ccy"])
	require.Equal(t, addr, last["toAddr"])
	require.Equal(t, "1.23456789", last["amt"])
	require.Equal(t, "ETH-Base", last["chain"])
	act("confirm", true)
	require.Equal(t, 1, sends)
	broken = true
	act("lookup", false)
	broken = false
	require.Equal(t, "exchange_only", act("lookup", true).ReceiptState)
	history, e := f.store.AnyshHistory(f.id)
	require.NoError(t, e)
	if tagged {
		require.Len(t, history, 1)
		require.Equal(t, "okx", history[0].Source)
		state, _, net, e := f.store.AnyshTransfer(history[0])
		require.NoError(t, e)
		require.Equal(t, "completed", state)
		require.Equal(t, row.Net, net)
		require.Empty(t, history[0].Baseline)
	} else {
		require.Empty(t, history)
	}
	due, err := f.store.DueBitgetChecks(time.Now().Add(time.Hour), 10)
	require.NoError(t, err)
	require.Empty(t, due)
	preview("1", true)
	request("DELETE", "/bindings/"+dest.ID, nil, true)
	act("confirm", false)
	act("cancel", true)
	require.Equal(t, 1, sends)
	for _, v := range view() {
		if v.Chain == "USDC-Base" {
			dest = v
		}
	}
	preview("1", true)
	refusal = "58207"
	require.Equal(t, "wd:58207", act("confirm", true).Issue)
	act("cancel", true)
	refusal = ""
	timeout = true
	preview("1", true)
	require.Equal(t, "submitting", act("confirm", true).State)
	act("confirm", true)
	act("cancel", false)
	require.Equal(t, 3, sends)
	require.Equal(t, "USDC", last["ccy"])
	status = "-1"
	require.Equal(t, "failed", act("lookup", true).State)
	timeout = false
	status = "2"
	for _, v := range view() {
		if v.Chain == "USDT-Arbitrum One" {
			dest = v
		}
	}
	preview("0.3", true)
	require.Equal(t, "sent", act("confirm", true).State)
	require.Equal(t, "USDT-Arbitrum One", last["chain"])
	require.Equal(t, "exchange_only", act("lookup", true).ReceiptState)
	require.Equal(t, 4, sends)
}
