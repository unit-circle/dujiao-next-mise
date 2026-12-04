package integrationtest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	walletapp "github.com/dujiao-next/internal/modules/wallet/application"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	walletstore "github.com/dujiao-next/internal/modules/wallet/infrastructure/gormstore"
	app "github.com/dujiao-next/internal/modules/wallet/withdrawal/application"
	contract "github.com/dujiao-next/internal/modules/wallet/withdrawal/contract"
	domain "github.com/dujiao-next/internal/modules/wallet/withdrawal/domain"
	store "github.com/dujiao-next/internal/modules/wallet/withdrawal/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"image"
	"image/png"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var fixtureID atomic.Uint64

func amt(s string) money.Amount { return money.FromDecimal(decimal.RequireFromString(s)) }

type policy struct{ p contract.Policy }

func (p *policy) ReadWithdrawalPolicy(context.Context) (contract.Policy, error) { return p.p, nil }

type contacts struct{}

func (contacts) WalletContact(_ context.Context, id uint) (contract.Contact, error) {
	return contract.Contact{Email: fmt.Sprintf("user%d@example.test", id), Locale: "en-US", Verified: true, Active: true}, nil
}

type mailer struct {
	mu                sync.Mutex
	codes             map[uint]string
	codesSent, alerts int
	fail              bool
	db                *gorm.DB
}

func (m *mailer) SendWalletWithdrawalCode(_ context.Context, uid uint, email, code, locale string) error {
	var n int64
	if err := m.db.Model(&domain.Withdrawal{}).Count(&n).Error; err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.codes[uid] = code
	m.codesSent++
	if m.fail {
		return errors.New("synthetic unavailable")
	}
	return nil
}
func (m *mailer) SendWalletLowBalance(_ context.Context, uid uint, email, balance, threshold, currency, locale string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.alerts++
	if m.fail {
		return errors.New("synthetic unavailable")
	}
	return nil
}

type fixture struct {
	db     *gorm.DB
	svc    *app.Service
	wallet *walletapp.Service
	repo   *walletstore.Store
	policy *policy
	mail   *mailer
	now    time.Time
}

func setup(t *testing.T) *fixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:withdraw-%d?mode=memory&cache=shared", fixtureID.Add(1))), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	if err = db.AutoMigrate(&walletdomain.Account{}, &walletdomain.Transaction{}, &domain.Withdrawal{}, &domain.Receipt{}, &domain.UserState{}); err != nil {
		t.Fatal(err)
	}
	f := &fixture{db: db, repo: walletstore.New(db), policy: &policy{p: app.DefaultPolicy()}, now: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)}
	f.policy.p.Enabled = true
	f.policy.p.RulesConfirmed = true
	f.mail = &mailer{codes: map[uint]string{}, db: db}
	f.wallet = walletapp.NewService(walletapp.Options{Repository: f.repo, Transactions: f.repo})
	f.svc = app.New(app.Options{Store: store.New(db, nil), Policies: f.policy, Contacts: contacts{}, Messenger: f.mail, Secret: []byte("withdrawal-synthetic-test-secret-32-bytes"), Now: func() time.Time { return f.now }})
	return f
}
func (f *fixture) credit(t *testing.T, uid uint, amount, kind, key string) {
	t.Helper()
	err := f.repo.WithinTransaction(func(tx walletcontract.Transaction) error {
		_, _, err := f.wallet.CreditInTransaction(tx, walletcontract.CreditInput{UserID: uid, Amount: amt(amount), Type: kind, Reference: key, Currency: "CNY"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
func (f *fixture) apply(t *testing.T, key, amount string) *domain.Withdrawal {
	t.Helper()
	r, err := f.svc.Apply(context.Background(), 1, contract.ApplyInput{RequestID: key, Amount: amount, Channel: "alipay_account", Recipient: "fixture@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func (f *fixture) confirm(t *testing.T, r *domain.Withdrawal) {
	t.Helper()
	if err := f.svc.SendCode(context.Background(), 1, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Confirm(context.Background(), 1, r.ID, f.mail.codes[1]); err != nil {
		t.Fatal(err)
	}
}
func (f *fixture) assertBalance(t *testing.T, available, frozen string) {
	t.Helper()
	a, err := f.wallet.GetAccount(1)
	if err != nil || a.Balance.String() != available || a.FrozenBalance.String() != frozen {
		t.Fatalf("available=%v frozen=%v err=%v", a.Balance, a.FrozenBalance, err)
	}
}

func TestWithdrawalDefaultsAndPolicyFailClosed(t *testing.T) {
	f := setup(t)
	f.credit(t, 1, "100", "recharge", "deposit")
	f.policy.p.Enabled = false
	_, err := f.svc.Apply(context.Background(), 1, contract.ApplyInput{})
	if !errors.Is(err, contract.ErrDisabled) {
		t.Fatal(err)
	}
	for _, mutate := range []func(*contract.Policy){func(p *contract.Policy) { p.RulesConfirmed = false }, func(p *contract.Policy) { p.MinimumAmount = "" }, func(p *contract.Policy) { p.FeePercent = "" }, func(p *contract.Policy) { p.AllowedSources = []string{"gift_card"} }, func(p *contract.Policy) { p.SourceReviewMode = "manual" }} {
		p := app.DefaultPolicy()
		p.Enabled = true
		p.RulesConfirmed = true
		mutate(&p)
		if app.ValidatePolicy(p) == nil {
			t.Fatalf("accepted invalid policy: %+v", p)
		}
	}
}
func TestWithdrawalConfirmationFreezeCancelAndFeeSnapshot(t *testing.T) {
	f := setup(t)
	f.credit(t, 1, "100", "recharge", "deposit")
	r := f.apply(t, "request-key-00001", "20")
	if r.Fee.String() != "0.20" || r.Payout.String() != "19.80" {
		t.Fatalf("fee=%s payout=%s", r.Fee, r.Payout)
	}
	f.assertBalance(t, "100.00", "0.00")
	same := f.apply(t, "request-key-00001", "20")
	if same.ID != r.ID {
		t.Fatal("duplicate request")
	}
	_, err := f.svc.Apply(context.Background(), 1, contract.ApplyInput{RequestID: r.RequestID, Amount: "30", Channel: "alipay_account", Recipient: r.Recipient})
	if !errors.Is(err, contract.ErrConflict) {
		t.Fatal(err)
	}
	f.confirm(t, r)
	f.assertBalance(t, "80.00", "20.00")
	if _, err = f.svc.Confirm(context.Background(), 1, r.ID, "unused"); err != nil {
		t.Fatal(err)
	}
	f.assertBalance(t, "80.00", "20.00")
	if _, err = f.svc.Cancel(context.Background(), 2, r.ID); !errors.Is(err, contract.ErrNotFound) {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err = f.svc.Cancel(context.Background(), 1, r.ID); err != nil {
			t.Fatal(err)
		}
	}
	f.assertBalance(t, "100.00", "0.00")
	summary, err := f.svc.Summary(context.Background(), 1)
	if err != nil || summary.Withdrawable.String() != "100.00" {
		t.Fatalf("summary=%+v err=%v", summary, err)
	}
}
func TestWithdrawalEmailAttemptsAndPolicyChangeCannotFreeze(t *testing.T) {
	f := setup(t)
	f.credit(t, 1, "100", "recharge", "deposit")
	r := f.apply(t, "request-key-00001", "20")
	if _, err := f.svc.Confirm(context.Background(), 1, r.ID, "123456"); !errors.Is(err, contract.ErrCode) {
		t.Fatal(err)
	}
	if err := f.svc.SendCode(context.Background(), 1, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SendCode(context.Background(), 1, r.ID); !errors.Is(err, contract.ErrRate) {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err := f.svc.Confirm(context.Background(), 1, r.ID, "wrong!"); !errors.Is(err, contract.ErrCode) {
			t.Fatal(err)
		}
	}
	if _, err := f.svc.Confirm(context.Background(), 1, r.ID, f.mail.codes[1]); !errors.Is(err, contract.ErrCode) {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	if err := f.svc.SendCode(context.Background(), 1, r.ID); err != nil {
		t.Fatal(err)
	}
	f.policy.p.FeePercent = "2.00"
	if _, err := f.svc.Confirm(context.Background(), 1, r.ID, f.mail.codes[1]); !errors.Is(err, contract.ErrConflict) {
		t.Fatal(err)
	}
	f.assertBalance(t, "100.00", "0.00")
}
func TestWithdrawalAdminLockRejectAndOneTimeSettlement(t *testing.T) {
	f := setup(t)
	f.credit(t, 1, "100", "recharge", "deposit")
	r := f.apply(t, "request-key-00001", "20")
	f.confirm(t, r)
	if _, err := f.svc.Review(context.Background(), 9, r.ID, contract.ReviewInput{Action: "lock"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Cancel(context.Background(), 1, r.ID); !errors.Is(err, contract.ErrConflict) {
		t.Fatal(err)
	}
	if _, err := f.svc.Review(context.Background(), 10, r.ID, contract.ReviewInput{Action: "paid", SourceReviewed: true, PayoutReference: "receipt-001"}); !errors.Is(err, contract.ErrConflict) {
		t.Fatal(err)
	}
	paid := contract.ReviewInput{Action: "paid", SourceReviewed: true, PayoutReference: "receipt-001"}
	for i := 0; i < 3; i++ {
		if _, err := f.svc.Review(context.Background(), 9, r.ID, paid); err != nil {
			t.Fatal(err)
		}
	}
	f.assertBalance(t, "80.00", "0.00")
	var count int64
	f.db.Model(&walletdomain.Transaction{}).Where("type = ?", "withdraw_paid").Count(&count)
	if count != 1 {
		t.Fatal("duplicate settlement")
	}
	summary, err := f.svc.Summary(context.Background(), 1)
	if err != nil || summary.Withdrawable.String() != "80.00" {
		t.Fatalf("%+v %v", summary, err)
	}
	f.now = f.now.Add(time.Minute)
	r = f.apply(t, "request-key-00002", "20")
	f.confirm(t, r)
	if _, err = f.svc.Review(context.Background(), 9, r.ID, contract.ReviewInput{Action: "reject", Note: "synthetic rejection"}); err != nil {
		t.Fatal(err)
	}
	f.assertBalance(t, "80.00", "0.00")
}
func TestConcurrentWithdrawalCannotOverspendAndOrdersCannotSpendFrozen(t *testing.T) {
	f := setup(t)
	f.credit(t, 1, "100", "recharge", "deposit")
	a := f.apply(t, "request-key-00001", "80")
	b := f.apply(t, "request-key-00002", "80")
	if err := f.svc.SendCode(context.Background(), 1, a.ID); err != nil {
		t.Fatal(err)
	}
	ca := f.mail.codes[1]
	f.now = f.now.Add(time.Minute)
	if err := f.svc.SendCode(context.Background(), 1, b.ID); err != nil {
		t.Fatal(err)
	}
	cb := f.mail.codes[1]
	var wg sync.WaitGroup
	var successes atomic.Int64
	for _, v := range []struct {
		id   uint
		code string
	}{{a.ID, ca}, {b.ID, cb}} {
		wg.Add(1)
		go func(id uint, code string) {
			defer wg.Done()
			_, err := f.svc.Confirm(context.Background(), 1, id, code)
			if err == nil {
				successes.Add(1)
			} else if !errors.Is(err, contract.ErrFunds) {
				t.Errorf("unexpected confirm error %v", err)
			}
		}(v.id, v.code)
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatalf("successes %d", successes.Load())
	}
	f.assertBalance(t, "20.00", "80.00")
	err := f.repo.WithinTransaction(func(tx walletcontract.Transaction) error {
		paid, e := f.wallet.ApplyOrderBalance(tx, walletcontract.OrderBalanceInput{OrderID: 9, UserID: 1, TotalAmount: amt("100"), UseBalance: true, Currency: "CNY"})
		if paid.String() != "20.00" {
			t.Errorf("spent frozen funds: %s", paid)
		}
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	f.assertBalance(t, "0.00", "80.00")
}
func TestReceiptIsPrivateValidatedAndOwnerBound(t *testing.T) {
	f := setup(t)
	if _, err := f.svc.UploadReceipt(context.Background(), 1, []byte("<svg onload='alert(1)'/>")); !errors.Is(err, contract.ErrInvalid) {
		t.Fatal(err)
	}
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 8)))
	r, err := f.svc.UploadReceipt(context.Background(), 1, b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.svc.UserReceipt(context.Background(), 2, r.ID); !errors.Is(err, contract.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err = f.svc.AdminReceipt(context.Background(), 0, r.ID); !errors.Is(err, contract.ErrNotFound) {
		t.Fatal(err)
	}
	own, err := f.svc.UserReceipt(context.Background(), 1, r.ID)
	if err != nil || own.MIME != "image/png" {
		t.Fatal(err)
	}
}
func TestLowBalanceOptInCooldownAndRechargeRearm(t *testing.T) {
	f := setup(t)
	f.credit(t, 1, "10", "recharge", "deposit")
	ctx := context.Background()
	if err := f.svc.CheckLowBalance(ctx, 1); err != nil || f.mail.alerts != 0 {
		t.Fatal("default alert enabled")
	}
	if _, err := f.svc.SetAlertPreference(ctx, 1, true, "20"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := f.svc.CheckLowBalance(ctx, 1); err != nil {
			t.Fatal(err)
		}
	}
	if f.mail.alerts != 1 {
		t.Fatal("alert storm")
	}
	f.svc.SetAlertPreference(ctx, 1, false, "20")
	f.svc.SetAlertPreference(ctx, 1, true, "30")
	f.svc.CheckLowBalance(ctx, 1)
	if f.mail.alerts != 1 {
		t.Fatal("toggle bypass")
	}
	f.credit(t, 1, "40", "recharge", "deposit2")
	f.svc.CheckLowBalance(ctx, 1)
	if _, _, err := f.wallet.AdminAdjustBalance(walletcontract.AdjustBalanceInput{UserID: 1, OperatorAdminID: 1, Delta: amt("-45"), Currency: "CNY"}); err != nil {
		t.Fatal(err)
	}
	f.svc.CheckLowBalance(ctx, 1)
	if f.mail.alerts != 1 {
		t.Fatal("cooldown bypass")
	}
	f.now = f.now.Add(24 * time.Hour)
	if err := f.svc.CheckLowBalance(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if f.mail.alerts != 2 {
		t.Fatal("recharge did not rearm")
	}
}
