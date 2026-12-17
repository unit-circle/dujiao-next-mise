package integrationtest

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/stretchr/testify/require"
)

func TestBinanceSupplierFunding(t *testing.T) {
	for _, scenario := range []string{"credited", "timeout", "unlisted", "changed", "fee", "whitelist", "wrongContract", "step", "balance", "expired", "rejected"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFundingHTTPFixture(t)
			p := f.configure(t, false)
			for _, v := range "23456789a" {
				p.ExtraAddresses = append(p.ExtraAddresses, "0x"+strings.Repeat(string(v), 40))
			}
			require.NoError(t, f.store.SaveFundingPolicy(p))
			addr := p.ExtraAddresses[8]
			recipient, fee, contract, step, free := addr, "0.1", d.PolygonUSDT, "0.01", "100"
			status := "PENDING"
			switch scenario {
			case "unlisted":
				recipient = "0x" + strings.Repeat("b", 40)
			case "wrongContract":
				contract = supplierAddress
			case "step":
				step = "1"
			case "balance":
				free = "10.02"
			}
			var posted string
			sent, previews := 0, 0
			http.DefaultTransport = fundingMockTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "api.binance.com" {
					require.Empty(t, r.Header.Get("X-MBX-APIKEY"))
					switch r.URL.Host + r.URL.Path {
					case "getcodex.plus/api/v1/topups":
						if r.Method == "POST" {
							previews++
							return replyJSON(map[string]string{"id": "supplier-row", "checkoutUrl": "https://gmpay.getcodex.plus/cashier/mock-trade"})
						}
						return replyJSON(map[string]any{"items": []any{map[string]string{"id": "supplier-row", "status": status}}})
					case "gmpay.getcodex.plus/pay/check-status/mock-trade":
						return replyJSON(map[string]any{"status_code": 200, "data": map[string]int{"status": 1}})
					case "gmpay.getcodex.plus/pay/checkout-counter-resp/mock-trade":
						return replyJSON(map[string]any{"status_code": 200, "data": map[string]any{
							"trade_id": "mock-trade", "currency": "USD", "amount": 10, "actual_amount": "10.02", "network": "polygon", "token": "USDT", "receive_address": recipient, "status": 1, "expiration_time": time.Now().Add(time.Hour).UnixMilli()}})
					}
					t.Fatalf("unexpected request %s %s", r.URL.Host, r.URL.Path)
				}
				require.Equal(t, "mock-binance", r.Header.Get("X-MBX-APIKEY"))
				require.NoError(t, r.ParseForm())
				switch r.URL.Path {
				case "/sapi/v1/account/apiRestrictions":
					return replyJSON(map[string]bool{"ipRestrict": true, "enableReading": true, "enableWithdrawals": true})
				case "/sapi/v1/localentity/questionnaire-requirements":
					return replyJSON(map[string]string{"questionnaireCountryCode": "NIL"})
				case "/sapi/v1/capital/withdraw/address/list":
					return replyJSON([]any{map[string]any{"coin": "USDT", "network": "MATIC", "address": addr, "whiteStatus": scenario != "whitelist"}})
				case "/sapi/v1/capital/config/getall":
					return replyJSON([]any{map[string]any{"coin": "USDT", "free": free, "withdrawAllEnable": true, "networkList": []any{map[string]any{
						"coin": "USDT", "network": "MATIC", "withdrawEnable": true, "withdrawTag": false, "withdrawFee": fee, "withdrawMin": "1", "withdrawMax": "200", "withdrawIntegerMultiple": step, "contractAddress": contract}}}})
				case "/sapi/v1/capital/withdraw/apply":
					sent++
					require.Equal(t, "POST", r.Method)
					require.Equal(t, "10.12", r.Form.Get("amount"))
					require.Equal(t, addr, r.Form.Get("address"))
					require.Equal(t, "MATIC", r.Form.Get("network"))
					require.Equal(t, "USDT", r.Form.Get("coin"))
					posted = r.Form.Get("withdrawOrderId")
					if scenario == "timeout" {
						return nil, errors.New("response lost")
					}
					return replyJSON(map[string]string{"id": "bn-123"})
				case "/sapi/v1/capital/withdraw/history":
					require.Equal(t, posted, r.Form.Get("withdrawOrderId"))
					state := 6
					if scenario == "rejected" {
						state = 3
					}
					return replyJSON([]any{map[string]any{"id": "bn-123", "withdrawOrderId": posted, "address": addr, "network": "MATIC", "coin": "USDT", "amount": "10.02", "transactionFee": "0.1", "txId": "tx-test", "status": state}})
				}
				t.Fatalf("unexpected route %s", r.URL.Path)
				return nil, nil
			})
			keys := map[string]any{"key": "mock-binance", "secret": "mock-secret", "revision": p.Revision + 1}
			res := f.request(t, "PUT", "/binance/credentials", keys)
			require.Zero(t, res.Code, res.Message)
			post := func(action string, body any) envelope { return f.request(t, "POST", "/binance/supplier/"+action, body) }
			order := func() d.FundingOrder { row, err := f.store.ActiveFunding(f.id); require.NoError(t, err); return row }
			res = post("preview", map[string]string{"usd": "10", "address": supplierAddress, "chain": "BSC"})
			require.Zero(t, res.Code, res.Message)
			row := order()
			require.Equal(t, "binance", row.Source)
			require.Equal(t, recipient, row.Address)
			require.Zero(t, sent)
			ref := map[string]string{"id": row.ID}
			if expected := map[string]string{"unlisted": "supplier_unlisted", "whitelist": "bn_whitelist", "wrongContract": "evm_network", "step": "bn_amount", "balance": "bn_amount"}[scenario]; expected != "" {
				require.Equal(t, "blocked", row.State)
				require.Equal(t, expected, row.Issue)
				require.Zero(t, post("cancel", ref).Code)
				require.Empty(t, order().ID)
				return
			}
			require.Equal(t, "ready", row.State, row.Issue)
			require.Equal(t, "10.12", row.Total)
			require.NotZero(t, post("preview", map[string]string{"usd": "10"}).Code)
			require.NotZero(t, f.request(t, "POST", "/preview", map[string]string{"id": "c0000000-0000-4000-8000-000000000000", "usd": "10"}).Code)
			require.Equal(t, 1, previews)
			confirm := map[string]any{"id": row.ID, "acknowledged": true, "suffix": "111111"}
			require.NotZero(t, post("confirm", confirm).Code)
			confirm["suffix"] = "AAAAAA"
			confirm["acknowledged"] = false
			require.NotZero(t, post("confirm", confirm).Code)
			require.Zero(t, sent)
			confirm["acknowledged"] = true
			switch scenario {
			case "changed":
				recipient = supplierAddress
			case "fee":
				fee = "0.2"
			case "expired":
				status = "EXPIRED"
			}
			res = post("confirm", confirm)
			if scenario == "changed" || scenario == "fee" || scenario == "expired" {
				require.Equal(t, "blocked", order().State)
				require.Zero(t, sent)
				return
			}
			if scenario == "timeout" {
				require.NotZero(t, res.Code)
				require.Equal(t, "submitting", order().State)
			} else {
				require.Zero(t, res.Code, res.Message)
			}
			require.Equal(t, row.ID, posted)
			require.NotZero(t, post("confirm", confirm).Code)
			require.NotZero(t, post("cancel", ref).Code)
			keys["revision"] = p.Revision + 2
			keys["secret"] = "updated-secret"
			require.NotZero(t, f.request(t, "PUT", "/binance/credentials", keys).Code)
			require.Zero(t, post("lookup", ref).Code)
			if scenario == "rejected" {
				require.Empty(t, order().ID)
			} else {
				require.Equal(t, "sent", order().State)
				require.Equal(t, "tx-test", order().TxID)
				status = "CREDITED"
				require.Zero(t, post("lookup", ref).Code)
				require.Empty(t, order().ID)
				history, err := f.store.FundingHistory(f.id)
				require.NoError(t, err)
				require.Equal(t, "credited", history[0].State)
			}
			require.Equal(t, 1, sent)
		})
	}
}
