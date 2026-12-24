package integrationtest

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/crypto"
	app "github.com/dujiao-next/internal/modules/upstreamfunding/application"
	"github.com/dujiao-next/internal/platform/cardapi"
	"github.com/stretchr/testify/require"
)

func TestAnyshTopupExactInvoiceAndRecovery(t *testing.T) {
	for _, scenario := range []string{"success", "adopt", "fee_change", "amount_change", "address_change", "expired", "precision", "balance", "create_timeout", "withdraw_timeout", "cancel", "permission", "write_permission", "wrong_credit_tx", "payment_confirmed", "concurrent_preview"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFundingHTTPFixture(t)
			p := f.configure(t, false)
			var e error
			p.BinanceSecrets, e = crypto.Encrypt(crypto.DeriveKey("mock-local-test-key"), `{"key":"test-binance","secret":"test-binance-secret"}`)
			require.NoError(t, e)
			p.AnyshSecrets, e = crypto.Encrypt(crypto.DeriveKey("mock-local-test-key"), `{"key":"test-anysh","secret":"test-anysh-secret"}`)
			require.NoError(t, e)
			require.NoError(t, f.store.SaveFundingPolicy(p))
			address := "0x" + strings.Repeat("2", 40)
			expected := "101.230045"
			fee, step, free := "0.1", "0.000001", "200"
			txid := "0x" + strings.Repeat("a", 64)
			invoice := cardapi.DepositOrder{ID: "12345678-1234-4234-8234-123456789abc", OrderNo: "DEP-test", Requested: "100.00", Expected: &expected, Address: &address, Network: "BEP20", Status: "AWAITING_PAYMENT", Expires: time.Now().UTC().Add(time.Hour), ServerTime: time.Now().UTC()}
			creates, withdrawals := 0, 0
			creationKey, creationBody, withdrawID := "", "", ""
			if scenario == "precision" {
				step = "0.01"
			}
			if scenario == "balance" {
				free = "101.3"
			}
			http.DefaultTransport = fundingMockTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "card.anysh.cc" {
					require.Equal(t, "test-anysh", r.Header.Get("X-API-Key"))
					require.Empty(t, r.Header.Get("X-MBX-APIKEY"))
					body, err := io.ReadAll(r.Body)
					require.NoError(t, err)
					require.Equal(t, cardapi.Sign("test-anysh-secret", r.Method, r.URL, r.Header.Get("X-API-Timestamp"), r.Header.Get("X-API-Nonce"), body), r.Header.Get("X-API-Signature"))
					invoice.ServerTime = time.Now().UTC()
					switch r.Method + " " + r.URL.Path {
					case "GET /api/v1/external/deposits/config":
						if scenario == "permission" {
							res, err := replyJSON(map[string]any{"error": map[string]string{"code": "FORBIDDEN"}})
							res.StatusCode = 403
							return res, err
						}
						cfg := map[string]any{"minimum_amount_usdt": "10.00", "networks": []any{map[string]string{"network": "BEP20", "asset": "USDT"}}}
						if scenario == "adopt" {
							cfg["current_order"] = invoice
						}
						return replyJSON(cfg)
					case "POST /api/v1/external/deposits/orders":
						creates++
						require.JSONEq(t, `{"amount_usd":"100.00","network":"BEP20"}`, string(body))
						if creates == 1 {
							creationKey = r.Header.Get("Idempotency-Key")
							creationBody = string(body)
						} else {
							require.Equal(t, creationKey, r.Header.Get("Idempotency-Key"))
							require.Equal(t, creationBody, string(body))
						}
						if scenario == "create_timeout" && creates == 1 {
							return nil, errors.New("simulated lost creation response")
						}
						if scenario == "write_permission" {
							res, err := replyJSON(map[string]any{"error": map[string]string{"code": "FORBIDDEN"}})
							res.StatusCode = 403
							return res, err
						}
						res, err := replyJSON(invoice)
						res.StatusCode = 201
						return res, err
					case "GET /api/v1/external/deposits/orders/" + invoice.ID:
						return replyJSON(invoice)
					case "POST /api/v1/external/deposits/orders/" + invoice.ID + "/cancel":
						require.NotEmpty(t, r.Header.Get("Idempotency-Key"))
						require.Empty(t, body)
						invoice.Status = "CANCELLED"
						return replyJSON(invoice)
					}
				}
				if r.URL.Host == "api.binance.com" {
					require.Empty(t, r.Header.Get("X-API-Key"))
					require.Equal(t, "test-binance", r.Header.Get("X-MBX-APIKEY"))
					require.NoError(t, r.ParseForm())
					switch r.URL.Path {
					case "/sapi/v1/account/apiRestrictions":
						return replyJSON(map[string]bool{"ipRestrict": true, "enableReading": true, "enableWithdrawals": true})
					case "/sapi/v1/localentity/questionnaire-requirements":
						return replyJSON(map[string]string{"questionnaireCountryCode": "NIL"})
					case "/sapi/v1/capital/withdraw/address/list":
						return replyJSON([]any{map[string]any{"coin": "USDT", "network": "BSC", "address": address, "whiteStatus": true}})
					case "/sapi/v1/capital/config/getall":
						return replyJSON([]any{map[string]any{"coin": "USDT", "free": free, "withdrawAllEnable": true, "networkList": []any{map[string]any{"coin": "USDT", "network": "BSC", "withdrawEnable": true, "withdrawTag": false, "withdrawFee": fee, "withdrawMin": "1", "withdrawMax": "1000", "withdrawIntegerMultiple": step, "contractAddress": "0x55d398326f99059ff775485246999027b3197955"}}}})
					case "/sapi/v1/capital/withdraw/apply":
						withdrawals++
						require.Equal(t, 1, withdrawals, "must not duplicate withdrawal")
						require.Equal(t, "POST", r.Method)
						require.Equal(t, "101.330045", r.Form.Get("amount"))
						require.Equal(t, address, r.Form.Get("address"))
						require.Equal(t, "BSC", r.Form.Get("network"))
						withdrawID = r.Form.Get("withdrawOrderId")
						require.NotEmpty(t, withdrawID)
						if scenario == "withdraw_timeout" {
							return nil, errors.New("simulated lost withdrawal response")
						}
						return replyJSON(map[string]string{"id": "bn-operation"})
					case "/sapi/v1/capital/withdraw/history":
						require.Equal(t, withdrawID, r.Form.Get("withdrawOrderId"))
						return replyJSON([]any{map[string]any{"id": "bn-operation", "withdrawOrderId": withdrawID, "address": address, "network": "BSC", "coin": "USDT", "txId": txid, "amount": "101.230045", "transactionFee": "0.1", "status": 6}})
					}
				}
				t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
				return nil, errors.New("unexpected")
			})
			post := func(action string, body any) envelope { return f.request(t, "POST", "/binance/anysh/"+action, body) }
			created := post("create", map[string]string{"amount": "100.00", "network": "BEP20"})
			if scenario == "permission" {
				require.NotZero(t, created.Code)
				require.Zero(t, creates)
				return
			}
			if scenario == "write_permission" {
				require.NotZero(t, created.Code)
				active, err := f.store.ActiveAnyshTopup(f.id)
				require.NoError(t, err)
				require.Empty(t, active.ID)
				policy, err := f.store.FundingPolicy(f.id)
				require.NoError(t, err)
				policy.AnyshSecrets = "replacement-test-key"
				require.NoError(t, f.store.SaveFundingPolicy(policy))
				return
			}
			if scenario == "create_timeout" {
				require.NotZero(t, created.Code)
				created = post("create", map[string]string{"amount": "777.00", "network": "BEP20"})
				require.Equal(t, 2, creates)
			}
			require.Zero(t, created.Code, created.Message)
			var view app.AnyshTopupView
			require.NoError(t, json.Unmarshal(created.Data, &view))
			require.Equal(t, "101.230045", *view.Invoice.Expected)
			if scenario == "adopt" {
				require.Zero(t, creates)
			}
			// Repeated create reuses local state and never replaces the upstream order.
			n := creates
			require.Zero(t, post("create", map[string]string{"amount": "100.00", "network": "BEP20"}).Code)
			require.Equal(t, n, creates)
			if scenario == "cancel" {
				require.Zero(t, post("cancel", map[string]string{"id": view.ID}).Code)
				active, err := f.store.ActiveAnyshTopup(f.id)
				require.NoError(t, err)
				require.Empty(t, active.ID)
				require.Zero(t, withdrawals)
				return
			}
			if scenario == "expired" {
				invoice.Expires = time.Now().UTC().Add(time.Minute)
			}
			if scenario == "amount_change" {
				x := "101.230046"
				invoice.Expected = &x
			}
			if scenario == "address_change" {
				x := "0x" + strings.Repeat("3", 40)
				invoice.Address = &x
			}
			preview := post("preview", map[string]string{"id": view.ID})
			switch scenario {
			case "expired", "amount_change", "address_change", "precision", "balance":
				require.NotZero(t, preview.Code)
				require.Zero(t, withdrawals)
				return
			}
			require.Zero(t, preview.Code, preview.Message)
			require.NoError(t, json.Unmarshal(preview.Data, &view))
			require.Equal(t, "101.330045", view.Total)
			if scenario == "concurrent_preview" {
				one, err := f.store.AnyshTopup(f.id, view.ID)
				require.NoError(t, err)
				two := one
				policy, err := f.store.FundingPolicy(f.id)
				require.NoError(t, err)
				version := one.Version
				one.State = "submitting"
				require.NoError(t, f.store.SaveAnyshTopup(policy, &one, version, true))
				require.Error(t, f.store.SaveAnyshTopup(policy, &two, version, true))
				require.Zero(t, withdrawals)
				return
			}
			if scenario == "fee_change" {
				fee = "0.2"
			}
			confirm := post("confirm", map[string]any{"id": view.ID, "suffix": "222222", "acknowledged": true})
			if scenario == "fee_change" {
				require.NotZero(t, confirm.Code)
				require.Zero(t, withdrawals)
				return
			}
			if scenario == "withdraw_timeout" {
				require.NotZero(t, confirm.Code)
			} else {
				require.Zero(t, confirm.Code, confirm.Message)
			}
			require.Equal(t, 1, withdrawals)
			require.NotZero(t, post("confirm", map[string]any{"id": view.ID, "suffix": "222222", "acknowledged": true}).Code)
			require.NotZero(t, post("cancel", map[string]string{"id": view.ID}).Code)
			invoice.Status = "PAYMENT_CONFIRMED"
			checked := post("check", map[string]string{"id": view.ID})
			require.Zero(t, checked.Code, checked.Message)
			require.NoError(t, json.Unmarshal(checked.Data, &view))
			require.Equal(t, "confirming", view.State)
			if scenario == "payment_confirmed" {
				require.NotEqual(t, "credited", view.State)
				return
			}
			invoice.Status = "CREDITED"
			credited := "100.00"
			invoice.Credited = &credited
			invoice.Received = &expected
			invoice.TxID = &txid
			if scenario == "wrong_credit_tx" {
				x := "0x" + strings.Repeat("b", 64)
				invoice.TxID = &x
			}
			checked = post("check", map[string]string{"id": view.ID})
			require.Zero(t, checked.Code, checked.Message)
			require.NoError(t, json.Unmarshal(checked.Data, &view))
			if scenario == "wrong_credit_tx" {
				require.Equal(t, "review", view.State)
			} else {
				require.Equal(t, "credited", view.State)
			}
			require.Equal(t, 1, withdrawals)
		})
	}
}
