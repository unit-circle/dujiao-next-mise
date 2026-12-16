package upstreamfunding

import (
	"context"
	"encoding/json"
	"errors"
	gw "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gateway"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/crypto"
	site "github.com/dujiao-next/internal/modules/siteconnection/application"
	conn "github.com/dujiao-next/internal/modules/siteconnection/domain"
	connections "github.com/dujiao-next/internal/modules/siteconnection/infrastructure/gormstore"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	fund "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gormstore"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const testAddress = "0x1111111111111111111111111111111111111111"

type mockRoundTrip func(*http.Request) (*http.Response, error)

func (f mockRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type fixture struct {
	s                                           *Service
	id                                          uint
	balance, available, receiver, upstreamState string
	loseResponse                                bool
	paid                                        atomic.Int32
	key, clientID                               string
	calls                                       int
}

func setup(t *testing.T) *fixture {
	t.Helper()
	db, e := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if e != nil {
		t.Fatal(e)
	}
	sql, _ := db.DB()
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { sql.Close() })
	if e = db.AutoMigrate(&conn.Connection{}, &d.FundingPolicy{}, &d.FundingOrder{}, &d.BitgetWithdrawal{}); e != nil {
		t.Fatal(e)
	}
	cfg := &config.Config{}
	cfg.App.SecretKey = "mock-local-test-key"
	repo := connections.New(db)
	sc := site.NewService(repo, cfg.App.SecretKey, "")
	token, _ := crypto.Encrypt(crypto.DeriveKey(cfg.App.SecretKey), "fake-supplier")
	c := conn.Connection{Protocol: "misebako", BaseURL: gw.SupplierOrigin, ApiSecret: token, Status: "active"}
	if e = repo.Create(&c); e != nil {
		t.Fatal(e)
	}
	f := &fixture{id: c.ID, balance: "1500", available: "100", receiver: testAddress, upstreamState: "PENDING"}
	f.s = &Service{c: &container.Container{Config: cfg, SiteConnectionService: sc}, db: fund.New(db), client: &http.Client{Transport: mockRoundTrip(func(r *http.Request) (*http.Response, error) {
		var data any
		path := r.URL.Path
		switch r.URL.Host {
		case "www.okx.com":
			if r.Header.Get("OK-ACCESS-SIGN") == "" || r.Header.Get("Authorization") != "" {
				t.Error("invalid exchange authentication")
			}
			var rows any
			switch path {
			case "/api/v5/asset/balances":
				rows = []any{map[string]string{"ccy": "USDT", "availBal": f.available}}
			case "/api/v5/asset/currencies":
				rows = []any{map[string]any{"ccy": "USDT", "chain": "USDT-Polygon", "ctAddr": gw.PolygonUSDT, "fee": "0.05", "wdTickSz": "6", "minWd": "0.01", "maxWd": "10000", "canWd": true}}
			case "/api/v5/asset/withdrawal":
				f.paid.Add(1)
				var body map[string]string
				json.NewDecoder(r.Body).Decode(&body)
				f.clientID = body["clientId"]
				if body["amt"] != "85" || body["toAddr"] != f.receiver || body["ccy"] != "USDT" || body["chain"] != "USDT-Polygon" {
					t.Errorf("wrong withdrawal: %v", body)
				}
				if f.loseResponse {
					return nil, errors.New("mock interrupted response")
				}
				rows = []any{map[string]string{"wdId": "w1", "clientId": f.clientID}}
			case "/api/v5/asset/withdrawal-history":
				rows = []any{map[string]string{"wdId": "w1", "state": "2", "clientId": f.clientID}}
			default:
				t.Fatalf("unexpected exchange path %s", path)
			}
			data = map[string]any{"code": "0", "data": rows}
		case "getcodex.plus":
			if r.Header.Get("Authorization") != "Bearer fake-supplier" {
				t.Error("supplier auth")
			}
			switch path {
			case "/api/v1/wallet":
				data = map[string]string{"currency": "USD", "available": f.balance}
			case "/api/v1/topups":
				if r.Method == "POST" {
					f.calls++
					var body map[string]string
					json.NewDecoder(r.Body).Decode(&body)
					if body["amountMinor"] != "8500" || body["provider"] != "gmpay" {
						t.Fatal(body)
					}
					key := r.Header.Get("Idempotency-Key")
					if key == "" || (f.key != "" && f.key != key) {
						t.Error("unstable key")
					}
					f.key = key
					data = map[string]string{"id": "supplier-row", "checkoutUrl": gw.CashierOrigin + "/cashier/mock-trade"}
				} else {
					data = map[string]any{"items": []any{map[string]string{"id": "supplier-row", "status": f.upstreamState}}}
				}
			default:
				t.Fatal(path)
			}
		case "gmpay.getcodex.plus":
			if r.Header.Get("Authorization") != "" || r.Header.Get("OK-ACCESS-KEY") != "" {
				t.Error("credential leak")
			}
			if path == "/pay/check-status/mock-trade" {
				data = map[string]any{"status_code": 200, "data": map[string]int{"status": 1}}
			} else {
				data = map[string]any{"status_code": 200, "data": map[string]any{"trade_id": "mock-trade", "currency": "USD", "amount": 85, "actual_amount": 85, "network": "polygon", "token": "USDT", "receive_address": f.receiver, "status": 1, "expiration_time": time.Now().Add(time.Hour).UnixMilli()}}
			}
		default:
			t.Fatal("unexpected host")
		}
		raw, e := json.Marshal(data)
		if e != nil {
			t.Fatal(e)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw))), Header: make(http.Header)}, nil
	})}}
	return f
}
func (f *fixture) config(t *testing.T, auto bool) d.FundingPolicy {
	t.Helper()
	input := settings{Credentials: gw.Credentials{Key: "mock-key", Secret: "mock-secret", Passphrase: "mock-pass"}, Address: testAddress, Enabled: auto, Threshold: "20", Target: "100", AutoLimit: "90"}
	if e := f.s.configure(t.Context(), f.id, input); e != nil {
		t.Fatal(e)
	}
	p, e := f.s.db.FundingPolicy(f.id)
	if e != nil || strings.Contains(p.Secrets, "mock-") {
		t.Fatal("credentials not encrypted")
	}
	return p
}
func (f *fixture) row(t *testing.T) d.FundingOrder {
	t.Helper()
	o, e := f.s.db.ActiveFunding(f.id)
	if e != nil {
		t.Fatal(e)
	}
	return o
}

func TestSupplierUsesNewInvoiceOnConsecutiveOrders(t *testing.T) {
	f := setup(t)
	p := f.config(t, true)
	ctx := t.Context()
	second := "0x2222222222222222222222222222222222222222"
	extra := []string{second}
	if err := f.s.configure(ctx, f.id, settings{Revision: p.Revision, ExtraAddresses: &extra, Enabled: true, Threshold: "20", Target: "100", AutoLimit: "90"}); err != nil {
		t.Fatal(err)
	}
	p, err := f.s.db.FundingPolicy(f.id)
	if err != nil {
		t.Fatal(err)
	}
	tick := func() {
		if err := f.s.tick(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	tick()
	first := f.row(t)
	tick()
	f.upstreamState = "CREDITED"
	tick()
	if f.paid.Load() != 1 || f.row(t).ID != "" {
		t.Fatal("first topup not settled")
	}
	f.key = ""
	f.receiver = second
	f.upstreamState = "PENDING"
	original := f.s.client.Transport
	f.s.client.Transport = mockRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "gmpay.getcodex.plus" {
			if !strings.HasSuffix(r.URL.Path, "/second-trade") {
				t.Fatal("prior trade reused")
			}
			r.URL.Path = strings.ReplaceAll(r.URL.Path, "second-trade", "mock-trade")
		}
		resp, err := original.RoundTrip(r)
		if err != nil {
			return nil, err
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		resp.Body = io.NopCloser(strings.NewReader(strings.ReplaceAll(string(raw), "mock-trade", "second-trade")))
		return resp, err
	})
	tick()
	next := f.row(t)
	if next.ID == first.ID || next.Address != second || next.TradeID == first.TradeID || next.State != "ready" {
		t.Fatal("second invoice not independent")
	}
	tick()
	if f.paid.Load() != 2 || f.row(t).State != "sent" {
		t.Fatal("second topup missing")
	}
}

func TestSupplierRotation(t *testing.T) {
	const second = "0x2222222222222222222222222222222222222222"
	const last = "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, scenario := range []string{"manual", "automatic", "changed", "unknown", "changed_after_hold", "changed_during_balance", "unavailable", "expired", "foreign_trade"} {
		t.Run(scenario, func(t *testing.T) {
			f := setup(t)
			auto := scenario != "manual"
			p := f.config(t, auto)
			ctx := t.Context()
			extras := []string{second}
			for _, digit := range []string{"3", "4", "5", "6", "7", "8", "9", "a"} {
				extras = append(extras, "0x"+strings.Repeat(digit, 40))
			}
			save := func() {
				input := settings{Revision: p.Revision, ExtraAddresses: &extras, Enabled: auto, Threshold: "20", Target: "100", AutoLimit: "90"}
				if err := f.s.configure(ctx, f.id, input); err != nil {
					t.Fatal(err)
				}
				var err error
				p, err = f.s.db.FundingPolicy(f.id)
				if err != nil || len(p.ExtraAddresses) != 9 || p.Address != testAddress {
					t.Fatal("pool not persisted", err)
				}
			}
			held := scenario == "unknown" || scenario == "changed_after_hold"
			if !held {
				save()
			}
			f.receiver = last
			g, err := f.s.gateway(f.id, p)
			if err != nil {
				t.Fatal(err)
			}
			if auto {
				err = f.s.tick(ctx, p)
			} else {
				_, err = f.s.start(ctx, p, g, decimal.NewFromInt(85), false, "12345678901234567890123456789012")
			}
			if err != nil {
				t.Fatal(err)
			}
			row := f.row(t)
			if row.Address != last || f.paid.Load() != 0 {
				t.Fatal("preview did not preserve invoice address")
			}
			if held {
				if row.State != "blocked" || row.Issue != "supplier_unlisted" {
					t.Fatal(row.State, row.Issue)
				}
				if err = f.s.recheckRecipient(ctx, p, g, row); err == nil {
					t.Fatal("unapproved recheck")
				}
				save()
				if scenario == "changed_after_hold" {
					f.receiver = second
				}
				if err = f.s.recheckRecipient(ctx, p, g, row); err != nil {
					t.Fatal(err)
				}
				if err = f.s.tick(ctx, p); err != nil || f.calls != 1 || f.paid.Load() != 0 {
					t.Fatal("review triggered payment or new trade", err)
				}
				row = f.row(t)
				if scenario == "changed_after_hold" {
					if row.Issue != "supplier_changed" || row.State != "blocked" {
						t.Fatal(row.State, row.Issue)
					}
					return
				}
				if !row.ReviewRequired {
					t.Fatal("missing manual review")
				}
			}
			if row.State != "ready" {
				t.Fatal(row.State, row.Issue)
			}
			if scenario == "changed" {
				f.receiver = second
			}
			if scenario == "expired" {
				row.Expires = time.Now().Add(-time.Minute)
			}
			original := f.s.client.Transport
			f.s.client.Transport = mockRoundTrip(func(r *http.Request) (*http.Response, error) {
				if scenario == "changed_during_balance" && r.URL.Path == "/api/v5/asset/balances" {
					f.receiver = second
				}
				if r.URL.Host == "gmpay.getcodex.plus" && r.Method != "GET" {
					t.Fatal("mutating the cashier during confirmation")
				}
				if strings.HasPrefix(r.URL.Path, "/pay/checkout-counter-resp/") {
					if scenario == "unavailable" {
						return nil, errors.New("cashier unavailable")
					}
					if scenario == "foreign_trade" {
						return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status_code":200,"data":{"trade_id":"foreign"}}`))}, nil
					}
				}
				return original.RoundTrip(r)
			})
			if scenario == "automatic" {
				err = f.s.tick(ctx, p)
			} else {
				err = f.s.pay(ctx, p, g, row)
			}
			switch scenario {
			case "changed", "changed_during_balance", "expired":
				if err != nil || f.row(t).State != "blocked" || f.paid.Load() != 0 {
					t.Fatal("changed or expired order sent", err)
				}
			case "unavailable", "foreign_trade":
				if err == nil || f.paid.Load() != 0 {
					t.Fatal("missing or invalid invoice was accepted")
				}
			default:
				if err != nil || f.paid.Load() != 1 || f.row(t).State != "sent" || f.row(t).Address != last {
					t.Fatal("did not send to current address", err)
				}
			}
		})
	}
}

func TestBackgroundWalletBatchOnlyReadsWithdrawal(t *testing.T) {
	f := setup(t)
	f.config(t, false)
	row := d.BitgetWithdrawal{ID: "oldrow", ClientID: "Woldrow", State: "sent", WithdrawalID: "w1", ConnectionID: f.id, Slot: &f.id}
	if err := f.s.db.ReserveBitget(&row); err != nil {
		t.Fatal(err)
	}
	f.clientID = row.ClientID
	requests := 0
	original := f.s.client.Transport
	f.s.client.Transport = mockRoundTrip(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.Method != "GET" || r.URL.Host != "www.okx.com" || r.URL.RequestURI() != "/api/v5/asset/withdrawal-history?clientId=Woldrow" {
			t.Fatal("unexpected automated operation", r.Method, r.URL)
		}
		return original.RoundTrip(r)
	})
	worker := NewWorker(f.s)
	worker.checkWalletBatch(t.Context())
	worker.checkWalletBatch(t.Context())
	result, err := f.s.db.BitgetByID(f.id, row.ID)
	if err != nil || requests != 1 || result.State != "completed" || result.ReceiptState != "unconfigured" || result.ReceivedAt != nil || result.Slot != nil || f.paid.Load() != 0 {
		t.Fatal(result, requests, err)
	}
}
func TestFundingTracksTermsIssueBeforeAnyWithdrawal(t *testing.T) {
	for _, stage := range []string{"preview", "recheck"} {
		t.Run(stage, func(t *testing.T) {
			f := setup(t)
			p := f.config(t, true)
			original := f.s.client.Transport
			if stage == "recheck" {
				if err := f.s.tick(t.Context(), p); err != nil || f.row(t).State != "ready" {
					t.Fatal("expected an unsubmitted preview", err)
				}
			}
			f.s.client.Transport = mockRoundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/api/v5/asset/currencies" {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":"50120","msg":"private","data":[]}`))}, nil
				}
				return original.RoundTrip(r)
			})
			err := f.s.tick(t.Context(), p)
			row := f.row(t)
			if row.Issue != "terms:api:50120" || f.paid.Load() != 0 || row.WithdrawalID != "" {
				t.Fatal("expected only a sanitized diagnostic", row.Issue)
			}
			if stage == "preview" {
				if err != nil || row.State != "blocked" {
					t.Fatal("unsafe preview", row.State, err)
				}
				return
			}
			if err == nil || row.State != "ready" {
				t.Fatal("recheck should preserve preview", row.State, err)
			}
			f.s.client.Transport = original
			if err := f.s.tick(t.Context(), p); err != nil || f.paid.Load() != 1 || f.row(t).Issue != "" {
				t.Fatal("unexpected result after successful mock recheck", err)
			}
			if err := f.s.db.ReadyIssue(row.ID, "terms:timeout"); err != nil || f.row(t).Issue != "" {
				t.Fatal("stale terms response affected a submitted order", err)
			}
		})
	}
}

func TestAutoFundingRecoversWithoutSecondWithdrawal(t *testing.T) {
	f := setup(t)
	p := f.config(t, true)
	f.balance = "2000"
	if e := f.s.tick(t.Context(), p); e != nil || f.calls != 0 {
		t.Fatal("at threshold")
	}
	f.balance = "1500"
	if e := f.s.tick(t.Context(), p); e != nil {
		t.Fatal(e)
	}
	if f.row(t).USD != "85.00" {
		t.Fatal("wrong deficit")
	}
	f.loseResponse = true
	if e := f.s.tick(t.Context(), p); e == nil {
		t.Fatal("expected ambiguous response")
	}
	if f.row(t).State != "submitting" {
		t.Fatal("missing claim")
	}
	if e := f.s.tick(t.Context(), p); e != nil {
		t.Fatal(e)
	}
	if f.row(t).State != "sent" || f.paid.Load() != 1 {
		t.Fatal("withdrawal replayed")
	}
	f.upstreamState = "WINDOW_CLOSED"
	if e := f.s.tick(t.Context(), p); e != nil || f.row(t).State != "sent" {
		t.Fatal("window closure released slot")
	}
	f.upstreamState = "CREDITED"
	if e := f.s.tick(t.Context(), p); e != nil || f.row(t).ID != "" {
		t.Fatal("missing credit")
	}
}
func TestManualFundingChecksBeforePay(t *testing.T) {
	for _, test := range []string{"short", "address", "double", "disabled"} {
		t.Run(test, func(t *testing.T) {
			f := setup(t)
			p := f.config(t, false)
			ctx := context.Background()
			if e := f.s.tick(ctx, p); e != nil || f.calls != 0 {
				t.Fatal("disabled automatic funding")
			}
			g, e := f.s.gateway(f.id, p)
			if e != nil {
				t.Fatal(e)
			}
			if f.s.balances(ctx, g)["supplier"].Value != "15.00" {
				t.Fatal("wrong unit")
			}
			_, e = f.s.start(ctx, p, g, decimal.NewFromInt(85), false, "12345678901234567890123456789012")
			if e != nil {
				t.Fatal(e)
			}
			row := f.row(t)
			if row.State != "ready" || f.paid.Load() != 0 {
				t.Fatal("preview must not withdraw")
			}
			switch test {
			case "short":
				f.available = "85.03"
			case "address":
				f.receiver = "0x2222222222222222222222222222222222222222"
			case "disabled":
				p.Enabled = false
				p.Revision++
				row.Automatic = true
			}
			if e = f.s.pay(ctx, p, g, row); e != nil {
				t.Fatal(e)
			}
			if test == "double" {
				if e = f.s.pay(ctx, p, g, row); e == nil || f.paid.Load() != 1 {
					t.Fatal("duplicate confirmation")
				}
				return
			}
			if f.row(t).State != "blocked" || f.paid.Load() != 0 {
				t.Fatal("unsafe withdrawal")
			}
			if test == "short" && f.row(t).Issue != "short:0.02" {
				t.Fatal("shortage excludes fee")
			}
		})
	}
}

func TestManualSupplierChainAndRecheck(t *testing.T) {
	f := setup(t)
	p := f.config(t, false)
	ctx := t.Context()
	transport := f.s.client.Transport
	const ct = "0x55d398326f99059ff775485246999027b3197955"
	selected := false
	f.s.client.Transport = mockRoundTrip(func(r *http.Request) (*http.Response, error) {
		var reply string
		switch r.URL.Path {
		case "/payments/gmpay/v1/config":
			reply = `{"status_code":200,"data":{"supported_assets":[{"network":"binance","tokens":["USDT"],"token_details":{"USDT":{"contract_address":"` + ct + `"}}}]}}`
		case "/api/v5/asset/currencies":
			reply = `{"code":"0","data":[{"ccy":"USDT","chain":"USDT-BSC","ctAddr":"` + ct + `","canWd":true,"fee":"0.02","minWd":"1","maxWd":"100","wdTickSz":"6"}]}`
		case "/pay/checkout-counter-resp/mock-trade":
			if selected {
				return transport.RoundTrip(r)
			} // cashier changed back to Polygon
			reply = `{"status_code":200,"data":{"trade_id":"mock-trade","status":4}}`
		case "/pay/switch-network":
			var in map[string]string
			if json.NewDecoder(r.Body).Decode(&in) != nil || in["network"] != "binance" || in["token"] != "USDT" || in["trade_id"] != "mock-trade" {
				t.Fatal("bad switch")
			}
			selected = true
			reply = `{"status_code":200,"data":{"trade_id":"mock-trade","status":1,"currency":"USD","amount":85,"actual_amount":85,"network":"binance","token":"USDT","receive_address":"` + testAddress + `","expiration_time":4102444800000}}`
		default:
			return transport.RoundTrip(r)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply)), Header: make(http.Header)}, nil
	})
	g, e := f.s.gateway(f.id, p)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.startOnChain(ctx, p, g, decimal.NewFromInt(85), false, "bad", "USDT-Plasma"); e == nil || f.calls != 0 {
		t.Fatal("unsupported chain accepted")
	}
	row, e := f.s.startOnChain(ctx, p, g, decimal.NewFromInt(85), false, "manual", "USDT-BSC")
	if e != nil || row.State != "ready" || row.Chain != "USDT-BSC" || row.Fee != "0.02" || !selected {
		t.Fatalf("bad route %v %v", row, e)
	}
	if e = f.s.pay(ctx, p, g, row); e != nil || f.row(t).State != "blocked" || f.paid.Load() != 0 {
		t.Fatal("cashier network changed but was not blocked")
	}
}
