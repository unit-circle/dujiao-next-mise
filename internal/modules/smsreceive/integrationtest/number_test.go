package integrationtest

import (
	"context"
	"encoding/json"
	"errors"
	app "github.com/dujiao-next/internal/modules/smsreceive/application"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	store "github.com/dujiao-next/internal/modules/smsreceive/infrastructure/gormstore"
	smshttp "github.com/dujiao-next/internal/modules/smsreceive/transport/http"
	walletapp "github.com/dujiao-next/internal/modules/wallet/application"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	walletstore "github.com/dujiao-next/internal/modules/wallet/infrastructure/gormstore"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type supplier struct {
	suggestion          *contract.Recommendation
	prices              []contract.NumberPrice
	checkErr, cancelErr error
	calls               atomic.Int32
	checks              atomic.Int32
	cancels             atomic.Int32
	purchase            func(contract.NumberPurchase) (*contract.NumberResult, error)
	status              string
	action              string
}

func (*supplier) Balance(context.Context) (string, error)                     { return "5.16", nil }
func (*supplier) Countries(context.Context) ([]contract.NumberCountry, error) { return nil, nil }
func (p *supplier) Prices(context.Context) ([]contract.NumberPrice, error) {
	if p.prices != nil {
		return p.prices, nil
	}
	return []contract.NumberPrice{{CountryID: 12, CountryName: "Philippines", CountryCode: "PH", PoolID: 7, CostUSD: "0.05"}, {CountryID: 12, CountryName: "Philippines", CountryCode: "PH", PoolID: 3, CostUSD: "0.20"}}, nil
}
func (p *supplier) Purchase(_ context.Context, in contract.NumberPurchase) (*contract.NumberResult, error) {
	p.calls.Add(1)
	if p.purchase != nil {
		return p.purchase(in)
	}
	return &contract.NumberResult{ID: "upstream-private", Phone: "+639000000000", CostUSD: "0.05", ExpiresAt: time.Date(2026, 12, 15, 12, 20, 0, 0, time.UTC)}, nil
}
func (p *supplier) Check(context.Context, string) (*contract.NumberStatus, error) {
	p.checks.Add(1)
	if p.checkErr != nil {
		return nil, p.checkErr
	}
	return &contract.NumberStatus{Status: p.status, SMSCode: "123456", FullSMS: "Synthetic message"}, nil
}
func (p *supplier) Cancel(context.Context, string) (string, error) {
	p.cancels.Add(1)
	if p.cancelErr != nil {
		return "", p.cancelErr
	}
	return p.action, nil
}

type fixture struct {
	s     *app.Service
	db    *gorm.DB
	store *store.Store
	w     *walletapp.Service
	p     *supplier
	now   time.Time
}

func amount(s string) money.Amount { return money.FromDecimal(decimal.RequireFromString(s)) }
func setup(t *testing.T, balance string) *fixture {
	t.Helper()
	db, e := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "numbers.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if e != nil {
		t.Fatal(e)
	}
	sql, _ := db.DB()
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { sql.Close() })
	models := append(domain.MigrationModels(), &walletdomain.Account{}, &walletdomain.Transaction{})
	if e = db.AutoMigrate(models...); e != nil {
		t.Fatal(e)
	}
	w := walletstore.New(db)
	f := &fixture{db: db, store: store.NewWithWallet(db, func(tx *gorm.DB) wallet.Repository { return walletstore.New(tx) }), w: walletapp.NewService(walletapp.Options{Repository: w, Transactions: w}), p: &supplier{status: "waiting", action: "refunded"}, now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)}
	f.s = f.service()
	yes := true
	if _, e = f.s.UpdatePricingSettings(contract.PricingSettingsInput{APIKey: "fixture-only-key", Enabled: &yes}); e != nil {
		t.Fatal(e)
	}
	if e = db.Create(&walletdomain.Account{UserID: 7, Balance: amount(balance), FrozenBalance: amount("0")}).Error; e != nil {
		t.Fatal(e)
	}
	return f
}
func (f *fixture) service() *app.Service {
	return app.NewService(app.Options{Store: f.store, Wallet: f.w, AppSecretKey: "fixture-secret", Now: func() time.Time { return f.now }, PricingProviderFactory: func(string) contract.PricingProvider { return f.p }, NumberProviderFactory: func(string) contract.NumberProvider { return f.p }})
}
func (f *fixture) balance(t *testing.T, want string) {
	t.Helper()
	a, e := f.w.GetAccount(7)
	if e != nil || a.Balance.String() != amount(want).String() {
		t.Fatalf("balance=%v want=%s error=%v", a, want, e)
	}
}
func (f *fixture) quote(t *testing.T) *domain.NumberQuote {
	t.Helper()
	q, e := f.s.QuoteNumber(context.Background(), 7, 12)
	if e != nil {
		t.Fatal(e)
	}
	return q
}
func (f *fixture) buy(t *testing.T) *domain.NumberOrder {
	t.Helper()
	o, e := f.s.BuyNumber(context.Background(), 7, f.quote(t).ID)
	if e != nil {
		t.Fatal(e)
	}
	return o
}
func TestQuoteReadOnlyOwnershipExpiryAndInsufficientFunds(t *testing.T) {
	f := setup(t, "0.33")
	q := f.quote(t)
	if q.PriceCNY != "0.34" || q.PoolID != 7 || f.p.calls.Load() != 0 {
		t.Fatal(q)
	}
	b, _ := json.Marshal(q)
	for _, secret := range []string{"cost_usd", "pool_id", "exchange_rate", "user_id"} {
		if strings.Contains(string(b), secret) {
			t.Fatal(string(b))
		}
	}
	if _, e := f.s.BuyNumber(context.Background(), 8, q.ID); !errors.Is(e, contract.ErrNotFound) {
		t.Fatal(e)
	}
	if _, e := f.s.BuyNumber(context.Background(), 7, q.ID); !errors.Is(e, wallet.ErrInsufficientBalance) {
		t.Fatal(e)
	}
	f.balance(t, "0.33")
	_, n, _ := f.store.NumberOrders(0, 1, 20)
	if n != 0 || f.p.calls.Load() != 0 {
		t.Fatal("failed debit allocated a number")
	}
	f.now = f.now.Add(time.Minute)
	if _, e := f.s.BuyNumber(context.Background(), 7, q.ID); !errors.Is(e, contract.ErrQuoteExpired) {
		t.Fatal(e)
	}
}
func TestConcurrentPurchaseAndRefundAreExactlyOnce(t *testing.T) {
	f := setup(t, "10")
	q := f.quote(t)
	var wg sync.WaitGroup
	errorsCh := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := f.s.BuyNumber(context.Background(), 7, q.ID); errorsCh <- e }()
	}
	wg.Wait()
	close(errorsCh)
	for e := range errorsCh {
		if e != nil {
			t.Fatal(e)
		}
	}
	f.balance(t, "9.66")
	if f.p.calls.Load() != 1 {
		t.Fatal("duplicate purchase", f.p.calls.Load())
	}
	o, _ := f.store.NumberOrderByQuote(q.ID, 7)
	if _, e := f.s.GetNumber(8, o.ID); !errors.Is(e, contract.ErrNotFound) {
		t.Fatal("ownership", e)
	}
	if _, e := f.s.RefreshNumber(context.Background(), 8, o.ID, true); !errors.Is(e, contract.ErrNotFound) {
		t.Fatal("cancel ownership", e)
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := f.s.RefreshNumber(context.Background(), 7, o.ID, true); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	f.balance(t, "10")
	rows, n, _ := f.w.ListTransactions(wallet.TransactionListFilter{UserID: 7, Page: 1, PageSize: 20})
	if n != 2 || len(rows) != 2 {
		t.Fatalf("transactions=%d", n)
	}
	if _, e := f.s.BuyNumber(context.Background(), 7, q.ID); e != nil {
		t.Fatal(e)
	}
	if f.p.calls.Load() != 1 {
		t.Fatal("quote replay purchased again")
	}
}
func TestSMSWinsCancellationAndArchivedDoesNotRefund(t *testing.T) {
	for _, state := range []string{"received", "archived"} {
		t.Run(state, func(t *testing.T) {
			f := setup(t, "10")
			o := f.buy(t)
			if state == "received" {
				f.p.status = "received"
			} else {
				f.p.action = "archived"
			}
			v, e := f.s.RefreshNumber(context.Background(), 7, o.ID, true)
			if e != nil {
				t.Fatal(e)
			}
			f.balance(t, "9.66")
			if state == "received" {
				if v.SMSCode != "123456" || f.p.cancels.Load() != 0 {
					t.Fatal("received SMS cancelled")
				}
			} else {
				if v.Status != "code_pending" {
					t.Fatal(v.Status)
				}
				f.p.status = "received"
				f.now = f.now.Add(11 * time.Second)
				v, e = f.s.RefreshNumber(context.Background(), 7, o.ID, false)
				if e != nil || v.Status != "received" {
					t.Fatal(v, e)
				}
			}
		})
	}
}
func TestTimeoutRetryUsesSameRequestAndDoesNotRefundUncertainty(t *testing.T) {
	f := setup(t, "10")
	var inputs []contract.NumberPurchase
	f.p.purchase = func(in contract.NumberPurchase) (*contract.NumberResult, error) {
		inputs = append(inputs, in)
		if len(inputs) == 1 {
			return nil, errors.New("synthetic timeout")
		}
		return &contract.NumberResult{ID: "replayed", Phone: "+639000000000", ExpiresAt: f.now.Add(time.Minute)}, nil
	}
	o := f.buy(t)
	if o.Status != "reconciling" {
		t.Fatal(o.Status)
	}
	f.balance(t, "9.66")
	f.now = f.now.Add(31 * time.Second)
	f.s = f.service()
	o, e := f.s.RefreshNumber(context.Background(), 7, o.ID, false)
	if e != nil || o.Status != "waiting" {
		t.Fatal(o, e)
	}
	if len(inputs) != 2 || inputs[0] != inputs[1] {
		t.Fatal("request changed on restart", inputs)
	}
	f.p.status = "refunded"
	f.now = f.now.Add(11 * time.Second)
	if _, e = f.s.RefreshNumber(context.Background(), 7, o.ID, false); e != nil {
		t.Fatal(e)
	}
	f.balance(t, "10")
}
func TestDefinitiveRejectionAndRetryWindow(t *testing.T) {
	t.Run("no stock", func(t *testing.T) {
		f := setup(t, "10")
		f.p.purchase = func(contract.NumberPurchase) (*contract.NumberResult, error) {
			return nil, &contract.RejectedPurchase{}
		}
		o := f.buy(t)
		if o.Status != "refunded" {
			t.Fatal(o.Status)
		}
		f.balance(t, "10")
	})
	t.Run("unknown past window", func(t *testing.T) {
		f := setup(t, "10")
		f.p.purchase = func(contract.NumberPurchase) (*contract.NumberResult, error) { return nil, errors.New("unknown") }
		o := f.buy(t)
		f.now = f.now.Add(24 * time.Hour)
		o, e := f.s.RefreshNumber(context.Background(), 7, o.ID, false)
		if e != nil || o.Status != "manual_review" || f.p.calls.Load() != 1 {
			t.Fatal(o, e)
		}
		f.balance(t, "9.66")
	})
	t.Run("ambiguous retry rejection", func(t *testing.T) {
		f := setup(t, "10")
		f.p.purchase = func(contract.NumberPurchase) (*contract.NumberResult, error) { return nil, errors.New("unknown") }
		o := f.buy(t)
		f.now = f.now.Add(31 * time.Second)
		f.p.purchase = func(contract.NumberPurchase) (*contract.NumberResult, error) {
			return nil, &contract.RejectedPurchase{}
		}
		o, _ = f.s.RefreshNumber(context.Background(), 7, o.ID, false)
		if o.Status != "reconciling" {
			t.Fatal(o.Status)
		}
		f.balance(t, "9.66")
		f.now = f.now.Add(31 * time.Second)
		f.p.purchase = func(contract.NumberPurchase) (*contract.NumberResult, error) {
			return nil, &contract.RejectedPurchase{Replay: true}
		}
		o, _ = f.s.RefreshNumber(context.Background(), 7, o.ID, false)
		if o.Status != "refunded" {
			t.Fatal(o.Status)
		}
		f.balance(t, "10")
	})
}
func TestSettingsCannotReplaceKeyDuringUnsettledOrderAndDisableStillReconciles(t *testing.T) {
	f := setup(t, "10")
	o := f.buy(t)
	if _, e := f.s.UpdatePricingSettings(contract.PricingSettingsInput{APIKey: "different-fixture-key"}); !errors.Is(e, contract.ErrBusy) {
		t.Fatal(e)
	}
	no := false
	if _, e := f.s.UpdatePricingSettings(contract.PricingSettingsInput{Enabled: &no}); e != nil {
		t.Fatal(e)
	}
	if _, e := f.s.QuoteNumber(context.Background(), 7, 12); !errors.Is(e, contract.ErrDisabled) {
		t.Fatal(e)
	}
	f.p.status = "refunded"
	f.now = f.now.Add(11 * time.Second)
	if e := f.s.ReconcileNumbers(context.Background(), 20); e != nil {
		t.Fatal(e)
	}
	o, _ = f.s.GetNumber(7, o.ID)
	if o.Status != "refunded" {
		t.Fatal(o.Status)
	}
	f.balance(t, "10")
}

func TestQuoteSnapshotsPricingAndRejectsAnotherActiveOrder(t *testing.T) {
	f := setup(t, "10")
	q := f.quote(t)
	if _, e := f.s.UpdatePricingSettings(contract.PricingSettingsInput{ExchangeRate: "7", MarkupCNY: "5"}); e != nil {
		t.Fatal(e)
	}
	f.now = f.now.Add(123456789 * time.Nanosecond)
	o, e := f.s.BuyNumber(context.Background(), 7, q.ID)
	if e != nil || o.PriceCNY != "0.34" || o.Status != "waiting" {
		t.Fatal(o, e)
	}
	f.balance(t, "9.66")
	second := f.quote(t)
	if second.PriceCNY != "5.35" {
		t.Fatal(second)
	}
	if _, e = f.s.BuyNumber(context.Background(), 7, second.ID); !errors.Is(e, contract.ErrBusy) {
		t.Fatal(e)
	}
	if f.p.calls.Load() != 1 {
		t.Fatal("second active purchase")
	}
}
func TestUnsentCancellationRefundsWithoutAllocating(t *testing.T) {
	f := setup(t, "10")
	q := f.quote(t)
	o := &domain.NumberOrder{ID: "00000000-0000-4000-8000-000000000003", UserID: 7, QuoteID: q.ID, PriceCNY: "0.34", Status: "creating", CreatedAt: f.now}
	e := f.store.WithinNumberTransaction(func(tx contract.NumberStore) error {
		if e := f.w.ChangeServiceBalance(tx, wallet.ServiceBalanceInput{UserID: 7, Reference: "sms:" + o.ID, Amount: amount("0.34")}); e != nil {
			return e
		}
		return tx.SaveNumberOrder(o)
	})
	if e != nil {
		t.Fatal(e)
	}
	o, e = f.s.RefreshNumber(context.Background(), 7, o.ID, true)
	if e != nil || o.Status != "refunded" || f.p.calls.Load() != 0 {
		t.Fatal(o, e)
	}
	f.balance(t, "10")
}

func TestNumberHTTPReadsRequireOwnershipAndNeverPurchase(t *testing.T) {
	f := setup(t, "10")
	o := f.buy(t)
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, path string
		uid        uint
		want       int
	}{
		{"owner", "/numbers/" + o.ID, 7, 0}, {"foreign", "/numbers/" + o.ID, 8, response.CodeNotFound}, {"anonymous", "/numbers", 0, response.CodeUnauthorized}, {"foreign list", "/numbers?user_id=7", 8, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			g := r.Group("/api/v1")
			if tc.uid != 0 {
				g.Use(func(c *gin.Context) { c.Set("user_id", tc.uid); c.Next() })
			}
			smshttp.NewHandler(f.s).RegisterUser(g)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/sms-receive"+tc.path, nil))
			var v struct {
				StatusCode int `json:"status_code"`
			}
			if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
				t.Fatal(e)
			}
			if v.StatusCode != tc.want {
				t.Fatal(w.Body.String())
			}
			if strings.Contains(w.Body.String(), "upstream-private") || strings.Contains(w.Body.String(), "cost_usd") {
				t.Fatal("upstream data exposed")
			}
			if tc.uid != 7 && strings.Contains(w.Body.String(), o.Phone) {
				t.Fatal("foreign number exposed")
			}
			if tc.uid == 7 && w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("SMS cached")
			}
		})
	}
	if f.p.calls.Load() != 1 || f.p.checks.Load() != 0 {
		t.Fatal("read had side effects")
	}
}
