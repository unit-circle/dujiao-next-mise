package application_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	app "github.com/dujiao-next/internal/modules/upstreamfunding/application"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	gw "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gateway"
	store "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gormstore"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

const testAddress = "0x1111111111111111111111111111111111111111"
const walletAddr = "0x2222222222222222222222222222222222222222"
const walletKey = "1234567812344abc9000000000000000"

type walletFixture struct {
	service   *app.BitgetService
	db        *store.Store
	client    *http.Client
	available string
	paid      atomic.Int32
}

type walletTransport func(*http.Request) (*http.Response, error)

func (f walletTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func bitgetFixture(t *testing.T) (*walletFixture, d.FundingPolicy, gw.Client) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "wallet.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { sql.Close() })
	if err = db.AutoMigrate(&d.FundingPolicy{}, &d.FundingOrder{}, &d.BitgetWithdrawal{}); err != nil {
		t.Fatal(err)
	}
	f := &walletFixture{db: store.New(db), client: &http.Client{}, available: "100"}
	f.service = app.NewBitgetService(f.db)
	p := d.FundingPolicy{ConnectionID: 1, BitgetAddress: walletAddr, Address: testAddress, Secrets: "mock"}
	if err = f.db.SaveFundingPolicy(p); err != nil {
		t.Fatal(err)
	}
	p, err = f.db.FundingPolicy(p.ConnectionID)
	if err != nil {
		t.Fatal(err)
	}
	g := gw.New(f.client, "")
	g.Keys.Key, g.Active = "test", true
	f.client.Transport = walletTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "www.okx.com" {
			t.Errorf("wallet sent request to %s", r.URL.Host)
			return nil, errors.New("unexpected host")
		}
		switch r.URL.Path {
		case "/api/v5/asset/balances":
			return walletJSON(`{"code":"0","data":[{"ccy":"USDT","availBal":"` + f.available + `"}]}`), nil
		case "/api/v5/asset/currencies":
			return walletJSON(`{"code":"0","data":[{"ccy":"USDT","chain":"USDT-Polygon","ctAddr":"` + gw.PolygonUSDT + `","fee":"0.05","wdTickSz":"6","minWd":"0.01","maxWd":"10000","canWd":true}]}`), nil
		case "/api/v5/asset/withdrawal":
		default:
			t.Errorf("unexpected wallet call: %v", r.URL)
			return nil, errors.New("unexpected request")
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["dest"] != "4" || body["ccy"] != "USDT" || body["amt"] != "8.5" || body["chain"] != "USDT-Polygon" || body["toAddr"] != walletAddr ||
			!strings.HasPrefix(body["clientId"], "W") || len(body["clientId"]) > 32 || r.Method != http.MethodPost {
			t.Errorf("unexpected withdrawal: %#v", body)
		}
		f.paid.Add(1)
		return walletJSON(`{"code":"0","data":[{"wdId":"okx1","clientId":"` + body["clientId"] + `"}]}`), nil
	})
	return f, p, g
}

func (f *walletFixture) supplierOrder(t *testing.T) d.FundingOrder {
	t.Helper()
	row, err := f.db.ActiveFunding(1)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func walletJSON(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}
}

func TestBitgetManualWithdrawal(t *testing.T) {
	f, p, g := bitgetFixture(t)
	ctx := t.Context()
	quote, err := f.service.Preview(ctx, p, g, walletKey, "8.5000")
	if err != nil || quote.State != "ready" || quote.Total != "8.55" || quote.Address != walletAddr || f.paid.Load() != 0 {
		t.Fatal(quote, err)
	}
	again, err := f.service.Preview(ctx, p, g, walletKey, "8.5")
	if err != nil || again.ID != quote.ID || !again.Expires.Equal(quote.Expires) {
		t.Fatal(again, err)
	}
	if _, err = f.service.Preview(ctx, p, g, walletKey, "9.5"); err == nil {
		t.Fatal("reused preview ID with another amount")
	}
	if _, err = f.service.Confirm(ctx, d.FundingPolicy{ConnectionID: p.ConnectionID + 1}, g, walletKey); err == nil {
		t.Fatal("another connection accessed a wallet withdrawal")
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Go(func() {
			_, err := f.service.Confirm(ctx, p, g, walletKey)
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	view, err := f.service.View(p.ConnectionID)
	if err != nil || len(view.Orders) != 1 || view.Active == nil || view.Active.State != "sent" || view.Active.WithdrawalID != "okx1" || f.paid.Load() != 1 {
		t.Fatal(view, err)
	}
	original := f.client.Transport
	f.client.Transport = walletTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/v5/asset/withdrawal-history" {
			if r.URL.Query().Get("clientId") != quote.ClientID {
				t.Fatal("looked up another request")
			}
			return walletJSON(`{"code":"0","data":[{"clientId":"` + quote.ClientID + `","wdId":"okx1","state":"2"}]}`), nil
		}
		return original.RoundTrip(r)
	})
	row, err := f.service.Lookup(ctx, p, g, walletKey)
	if err != nil || row.State != "completed" || row.Slot != nil || f.paid.Load() != 1 {
		t.Fatal(row, err)
	}
	view, err = f.service.View(p.ConnectionID)
	if err != nil || view.Active != nil || len(view.Orders) != 1 || f.supplierOrder(t).ID != "" {
		t.Fatal(view, err)
	}
}

func TestBitgetRejectedAndUncertain(t *testing.T) {
	for _, mode := range []string{"rejected", "timeout", "bad-receipt"} {
		t.Run(mode, func(t *testing.T) {
			f, p, g := bitgetFixture(t)
			ctx := t.Context()
			original := f.client.Transport
			f.client.Transport = walletTransport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/api/v5/asset/withdrawal":
					f.paid.Add(1)
					switch mode {
					case "rejected":
						return walletJSON(`{"code":"58207","msg":"private","data":[]}`), nil
					case "timeout":
						return nil, io.ErrUnexpectedEOF
					default:
						return walletJSON(`{"code":"0","data":[{"wdId":"okx1","clientId":"wrong"}]}`), nil
					}
				case "/api/v5/asset/withdrawal-history":
					return walletJSON(`{"code":"0","data":[]}`), nil
				}
				return original.RoundTrip(r)
			})
			_, err := f.service.Preview(ctx, p, g, walletKey, "8.5")
			if err != nil {
				t.Fatal(err)
			}
			row, err := f.service.Confirm(ctx, p, g, walletKey)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "rejected" {
				if row.State != "blocked" || row.Issue != "wd:58207" {
					t.Fatal(row)
				}
				row, err = f.service.Cancel(p.ConnectionID, walletKey)
				if err != nil || row.Slot != nil {
					t.Fatal(row, err)
				}
				return
			}
			if row.State != "submitting" || row.Issue == "" || row.Slot == nil {
				t.Fatal(row)
			}
			if _, err = f.service.Cancel(p.ConnectionID, walletKey); err == nil {
				t.Fatal("released an ambiguous transfer")
			}
			_, err = f.service.Confirm(ctx, p, g, walletKey)
			if err != nil {
				t.Fatal(err)
			}
			row, err = f.service.Lookup(ctx, p, g, walletKey)
			if err != nil || row.State != "submitting" || f.paid.Load() != 1 {
				t.Fatal(row, err)
			}
		})
	}
}

func TestBitgetQuoteChecks(t *testing.T) {
	for _, mode := range []string{"balance", "fee", "settings", "expire", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			f, p, g := bitgetFixture(t)
			ctx := t.Context()
			if mode == "expire" {
				expired := d.BitgetWithdrawal{ID: walletKey, ClientID: "Wexpired", ConnectionID: p.ConnectionID, Slot: &p.ConnectionID, State: "ready", Expires: time.Now().Add(-time.Second)}
				if err := f.db.ReserveBitget(&expired); err != nil {
					t.Fatal(err)
				}
				view, err := f.service.View(p.ConnectionID)
				if err != nil || view.Active != nil || view.Orders[0].State != "expired" {
					t.Fatal(view, err)
				}
				return
			}
			_, err := f.service.Preview(ctx, p, g, walletKey, "8.5")
			if err != nil {
				t.Fatal(err)
			}
			expected := "short:0.04"
			switch mode {
			case "balance":
				f.available = "8.51"
			case "fee":
				expected = "quote_changed"
				original := f.client.Transport
				f.client.Transport = walletTransport(func(r *http.Request) (*http.Response, error) {
					if r.URL.Path == "/api/v5/asset/currencies" {
						return walletJSON(`{"code":"0","data":[{"ccy":"USDT","chain":"USDT-Polygon","ctAddr":"` + gw.PolygonUSDT + `","fee":"0.1","wdTickSz":"6","minWd":"0.01","maxWd":"10000","canWd":true}]}`), nil
					}
					return original.RoundTrip(r)
				})
			case "settings":
				expected = "settings_changed"
				changed := p
				changed.BitgetAddress = testAddress
				if err := f.db.SaveFundingPolicy(changed); err != nil {
					t.Fatal(err)
				}
				// Keep p stale, as happens if the settings change during preflight.
			case "disabled":
				expected = "settings_changed"
				g.Active = false
			}
			row, err := f.service.Confirm(ctx, p, g, walletKey)
			if err != nil || row.State != "blocked" || row.Issue != expected || f.paid.Load() != 0 {
				t.Fatal(row, err)
			}
		})
	}
}

func TestBitgetNeedsOwnAddressAndUsesOwnSlot(t *testing.T) {
	f, p, g := bitgetFixture(t)
	ctx := t.Context()
	original := p
	for _, addr := range []string{"", "0x0000000000000000000000000000000000000000", "invalid"} {
		p.BitgetAddress = addr
		if _, err := f.service.Preview(ctx, p, g, walletKey, "8.5"); err == nil || err.Error() != "wallet_address" {
			t.Fatalf("invalid wallet address %q accepted (%v)", addr, err)
		}
	}
	p = original
	f.available = "8.5"
	if _, err := f.service.Preview(ctx, p, g, walletKey, "8.5"); err == nil || err.Error() != "bitget_insufficient" {
		t.Fatal("preview omitted the fee", err)
	}
	f.available = "100"
	// The two APIs may be called with the same caller-supplied UUID. Their
	// database slots and their references on the exchange must remain distinct.
	supplier := d.FundingOrder{ID: walletKey, ConnectionID: p.ConnectionID, Slot: &p.ConnectionID, State: "submitting", Address: testAddress}
	if err := f.db.ReserveFunding(&supplier); err != nil {
		t.Fatal(err)
	}
	quote, err := f.service.Preview(ctx, p, g, walletKey, "8.5")
	if err != nil || quote.Address != walletAddr || quote.ClientID == supplier.ID || f.supplierOrder(t).State != "submitting" {
		t.Fatal(quote, err)
	}
	if _, err = f.service.Cancel(p.ConnectionID, walletKey); err != nil || f.supplierOrder(t).State != "submitting" {
		t.Fatal("cancelling wallet affected supplier", err)
	}
}
