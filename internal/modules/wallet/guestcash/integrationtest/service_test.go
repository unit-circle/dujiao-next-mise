package integrationtest

import (
	"errors"
	"fmt"
	"github.com/dujiao-next/internal/constants"
	walletapp "github.com/dujiao-next/internal/modules/wallet/application"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	app "github.com/dujiao-next/internal/modules/wallet/guestcash/application"
	contract "github.com/dujiao-next/internal/modules/wallet/guestcash/contract"
	domain "github.com/dujiao-next/internal/modules/wallet/guestcash/domain"
	store "github.com/dujiao-next/internal/modules/wallet/guestcash/infrastructure/gormstore"
	walletstore "github.com/dujiao-next/internal/modules/wallet/infrastructure/gormstore"
	funding "github.com/dujiao-next/internal/modules/wallet/withdrawal/application"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var nextID atomic.Uint64
var now = time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

func amount(v string) money.Amount { return money.FromDecimal(decimal.RequireFromString(v)) }
func fixture(t *testing.T) (*gorm.DB, *app.Service, *walletapp.Service) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:guest_cash_%d?mode=memory&cache=shared", nextID.Add(1))), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { sql.Close() })
	if err = db.AutoMigrate(&domain.Credit{}, &walletdomain.Account{}, &walletdomain.Transaction{}); err != nil {
		t.Fatal(err)
	}
	wallet := walletapp.NewService(walletapp.Options{Repository: walletstore.New(db), Transactions: walletstore.New(db)})
	return db, app.New(wallet), wallet
}
func evidence(id uint) contract.Evidence {
	return contract.Evidence{PaymentID: id, OrderID: id, GuestEmail: "Buyer@Example.test", Status: constants.PaymentStatusSuccess, ExceptionCode: constants.PaymentExceptionUnderpaidSucceeded, OrderCurrency: "CNY", PaymentCurrency: "CNY", PaymentAmount: amount("10.50"), FeeAmount: amount("0.50"), CoveredAmount: amount("10"), RequiredAmount: amount("15"), FeePolicy: constants.PaymentFeePolicyCustomerSurcharge, ProviderRef: fmt.Sprintf("synthetic-%d", id), PaidAt: now}
}
func record(t *testing.T, db *gorm.DB, svc *app.Service, input contract.Evidence) {
	t.Helper()
	if err := db.Transaction(func(tx *gorm.DB) error {
		inserted, err := svc.Record(store.New(tx), input, now)
		if err == nil && !inserted {
			return errors.New("not inserted")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
func scope(uid uint) contract.Scope { return contract.Scope{UserID: uid, Email: "buyer@example.test"} }
func claim(db *gorm.DB, svc *app.Service, scope contract.Scope, ids ...uint) (contract.ClaimResult, error) {
	var result contract.ClaimResult
	err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		result, err = svc.Claim(store.New(tx), walletstore.UseTransaction(tx), scope, ids, now)
		return err
	})
	return result, err
}

func TestGuestCashVerifiedNetAmountIsClaimedExactlyOnce(t *testing.T) {
	db, svc, _ := fixture(t)
	input := evidence(1)
	record(t, db, svc, input)
	if err := db.Transaction(func(tx *gorm.DB) error {
		inserted, err := svc.Record(store.New(tx), input, now.Add(time.Hour))
		if inserted {
			t.Fatal("duplicate inserted")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	input.RequiredAmount = amount("20")
	if err := db.Transaction(func(tx *gorm.DB) error { _, err := svc.Record(store.New(tx), input, now); return err }); !errors.Is(err, contract.ErrConflict) {
		t.Fatal(err)
	}
	summary, err := svc.PendingSummary(store.New(db), scope(7))
	if err != nil || summary.Amount.StringFixed(2) != "10.00" || summary.Entries != 1 {
		t.Fatalf("summary=%+v err=%v", summary, err)
	}
	r, err := claim(db, svc, scope(7), 1)
	if err != nil || r.Amount.StringFixed(2) != "10.00" || r.Entries != 1 {
		t.Fatalf("claim=%+v err=%v", r, err)
	}
	r, err = claim(db, svc, scope(7), 1)
	if err != nil || !r.Amount.Decimal.IsZero() || r.Entries != 0 {
		t.Fatal("claim replay moved money")
	}
	var account walletdomain.Account
	db.Where("user_id = ?", 7).First(&account)
	var rows []walletdomain.Transaction
	db.Where("user_id = ?", 7).Find(&rows)
	if account.Balance.StringFixed(2) != "10.00" || len(rows) != 1 || rows[0].Reference != "payment:1:underpaid_credit" {
		t.Fatal("wallet mismatch")
	}
	cash, err := funding.ProvenCash(&account, rows, nil, "CNY")
	if err != nil || cash.StringFixed(2) != "10.00" {
		t.Fatalf("verified source not recognized: %v %s", err, cash)
	}
}

func TestGuestCashScopeAndLockedOrderSet(t *testing.T) {
	db, svc, _ := fixture(t)
	record(t, db, svc, evidence(1))
	other := evidence(2)
	other.TenantID = 8
	record(t, db, svc, other)
	for _, tc := range []struct {
		scope contract.Scope
		ids   []uint
	}{{contract.Scope{UserID: 7, Email: "other@example.test"}, []uint{1}}, {contract.Scope{UserID: 7, TenantID: 8, Email: "buyer@example.test"}, []uint{1}}, {scope(7), nil}, {scope(7), []uint{99}}} {
		r, err := claim(db, svc, tc.scope, tc.ids...)
		if err != nil || !r.Amount.Decimal.IsZero() {
			t.Fatalf("wrong scope claimed money: %+v %v", r, err)
		}
	}
	r, err := claim(db, svc, scope(7), 1)
	if err != nil || r.Entries != 1 {
		t.Fatal(err)
	}
	var remaining int64
	db.Model(&domain.Credit{}).Where("status = ?", domain.Pending).Count(&remaining)
	if remaining != 1 {
		t.Fatal("other tenant credit consumed")
	}
}

func TestGuestCashRejectsUnprovenOrWrongCurrencyAmounts(t *testing.T) {
	cases := []struct {
		name   string
		change func(*contract.Evidence)
	}{
		{"paid-order-total", func(e *contract.Evidence) { e.RequiredAmount = amount("10") }},
		{"wrong-net", func(e *contract.Evidence) { e.CoveredAmount = amount("10.50") }},
		{"unknown-fee-policy", func(e *contract.Evidence) { e.FeePolicy = "" }},
		{"wrong-currency", func(e *contract.Evidence) { e.PaymentCurrency = "USD" }},
		{"legacy-fx", func(e *contract.Evidence) { e.HasExchangeSnapshot = true }},
		{"registered", func(e *contract.Evidence) { e.OrderUserID = 1 }},
		{"team", func(e *contract.Evidence) { e.TeamID = 1 }},
		{"not-success", func(e *contract.Evidence) { e.Status = "pending" }},
		{"not-underpaid", func(e *contract.Evidence) { e.ExceptionCode = "" }},
		{"no-provider-proof", func(e *contract.Evidence) { e.ProviderRef = "" }},
		{"no-paid-at", func(e *contract.Evidence) { e.PaidAt = time.Time{} }},
		{"fractional-cent", func(e *contract.Evidence) {
			e.PaymentAmount = money.Amount{Decimal: decimal.RequireFromString("10.501")}
		}},
		{"wrong-fee-policy", func(e *contract.Evidence) { e.FeePolicy = constants.PaymentFeePolicyNone }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, svc, _ := fixture(t)
			e := evidence(1)
			tc.change(&e)
			err := db.Transaction(func(tx *gorm.DB) error { _, err := svc.Record(store.New(tx), e, now); return err })
			if err == nil {
				t.Fatal("unproven credit accepted")
			}
			var count int64
			db.Model(&domain.Credit{}).Count(&count)
			if count != 0 {
				t.Fatal("invalid evidence wrote credit")
			}
		})
	}
}

type failingClaimStore struct{ contract.Repository }

func (failingClaimStore) MarkClaimed(uint, uint, uint, time.Time) error {
	return errors.New("synthetic settlement failure")
}
func TestGuestCashClaimFailureRollsBackWalletAndCredit(t *testing.T) {
	db, svc, _ := fixture(t)
	record(t, db, svc, evidence(1))
	err := db.Transaction(func(tx *gorm.DB) error {
		_, err := svc.Claim(failingClaimStore{store.New(tx)}, walletstore.UseTransaction(tx), scope(7), []uint{1}, now)
		return err
	})
	if err == nil {
		t.Fatal("expected failure")
	}
	var count int64
	db.Model(&walletdomain.Transaction{}).Count(&count)
	if count != 0 {
		t.Fatal("wallet credit survived rollback")
	}
	var row domain.Credit
	db.First(&row)
	if row.Status != domain.Pending || row.ClaimedUserID != 0 {
		t.Fatal("source was consumed")
	}
	r, err := claim(db, svc, scope(7), 1)
	if err != nil || r.Amount.StringFixed(2) != "10.00" {
		t.Fatal(err)
	}
}

func TestGuestCashConcurrentClaimsCannotDoubleCredit(t *testing.T) {
	db, svc, _ := fixture(t)
	record(t, db, svc, evidence(1))
	var wg sync.WaitGroup
	errorsOut := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(uid uint) { defer wg.Done(); _, err := claim(db, svc, scope(uid), 1); errorsOut <- err }(uint(7 + i))
	}
	wg.Wait()
	close(errorsOut)
	for err := range errorsOut {
		if err != nil {
			t.Fatal(err)
		}
	}
	var rows []walletdomain.Transaction
	db.Find(&rows)
	if len(rows) != 1 || rows[0].Amount.StringFixed(2) != "10.00" {
		t.Fatal("concurrent claims duplicated funds")
	}
}

func TestGuestCashReferenceCollisionCannotCreditWrongOwner(t *testing.T) {
	db, svc, wallet := fixture(t)
	record(t, db, svc, evidence(1))
	id := uint(1)
	if err := db.Transaction(func(tx *gorm.DB) error {
		_, _, err := wallet.CreditInTransaction(walletstore.UseTransaction(tx), walletcontract.CreditInput{UserID: 99, Amount: amount("10"), Currency: "CNY", Type: constants.WalletTxnTypeOrderUnderpaidCredit, Reference: "payment:1:underpaid_credit", OrderID: &id})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := claim(db, svc, scope(7), 1); !errors.Is(err, contract.ErrConflict) {
		t.Fatalf("collision not rejected: %v", err)
	}
	var count int64
	db.Model(&walletdomain.Account{}).Where("user_id = ?", 7).Count(&count)
	if count != 0 {
		t.Fatal("wrong owner wallet created")
	}
}

func TestGuestCashRecordUsesCallerTransaction(t *testing.T) {
	db, svc, _ := fixture(t)
	sentinel := errors.New("synthetic callback failure")
	err := db.Transaction(func(tx *gorm.DB) error {
		_, err := svc.Record(store.New(tx), evidence(1), now)
		if err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	var count int64
	db.Model(&domain.Credit{}).Count(&count)
	if count != 0 {
		t.Fatal("credit escaped failed payment transaction")
	}
}
