package application

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/modules/smsreceive/infrastructure/gormstore"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type testOrders struct{ orders map[uint]*contract.PaidOrder }

func (o *testOrders) ReadPaidOrder(_ context.Context, id uint) (*contract.PaidOrder, error) {
	v := o.orders[id]
	if v == nil {
		return nil, nil
	}
	c := *v
	return &c, nil
}

type fakeProvider struct {
	me       func(context.Context) (*contract.ProviderAccount, error)
	create   func(context.Context, string) (*contract.ProviderLease, error)
	get      func(context.Context, string) (*contract.ProviderLease, error)
	change   func(context.Context, string, string, contract.ControlRequest) (*contract.ProviderLease, error)
	release  func(context.Context, string, string, contract.ControlRequest) (*contract.ProviderLease, error)
	creates  atomic.Int32
	gets     atomic.Int32
	controls atomic.Int32
}

func (p *fakeProvider) Me(ctx context.Context) (*contract.ProviderAccount, error) {
	if p.me != nil {
		return p.me(ctx)
	}
	return &contract.ProviderAccount{AvailableUses: ptr(1000000), RemainingUses: ptr(1000000), ReservedUses: ptr(0)}, nil
}
func (p *fakeProvider) Create(ctx context.Context, k string) (*contract.ProviderLease, error) {
	p.creates.Add(1)
	if p.create != nil {
		return p.create(ctx, k)
	}
	return waiting("job-" + k), nil
}
func (p *fakeProvider) Get(ctx context.Context, id string) (*contract.ProviderLease, error) {
	p.gets.Add(1)
	if p.get != nil {
		return p.get(ctx, id)
	}
	return waiting(id), nil
}
func (p *fakeProvider) Change(ctx context.Context, id, key string, c contract.ControlRequest) (*contract.ProviderLease, error) {
	p.controls.Add(1)
	if p.change != nil {
		return p.change(ctx, id, key, c)
	}
	return waiting(id), nil
}
func (p *fakeProvider) Release(ctx context.Context, id, key string, c contract.ControlRequest) (*contract.ProviderLease, error) {
	p.controls.Add(1)
	if p.release != nil {
		return p.release(ctx, id, key, c)
	}
	r := waiting(id)
	r.Pending = true
	return r, nil
}
func ptr[T any](v T) *T { return &v }
func waiting(job string) *contract.ProviderLease {
	return &contract.ProviderLease{JobID: job, Status: "waiting", PhoneNumber: "15550000001", PhoneReady: true, QuotaCharged: ptr(false), CanChange: ptr(true), CanRelease: ptr(true), LeaseGeneration: ptr(int64(1)), ExecutionGeneration: ptr(int64(1))}
}

type fixture struct {
	s      *Service
	store  *gormstore.Store
	db     *gorm.DB
	p      *fakeProvider
	orders *testOrders
	now    time.Time
}

func setup(t *testing.T) *fixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "sms.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err = db.AutoMigrate(domain.MigrationModels()...); err != nil {
		t.Fatal(err)
	}
	f := &fixture{db: db, store: gormstore.New(db), p: &fakeProvider{}, orders: &testOrders{orders: map[uint]*contract.PaidOrder{}}, now: time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC)}
	f.s = f.service()
	if _, err = f.s.UpdateSettings(contract.SettingsInput{Enabled: true, APIKey: "test-only-provider-key", CostPerUse: "1.00"}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.SyncCapacity(context.Background()); err != nil {
		t.Fatal(err)
	}
	return f
}
func (f *fixture) service() *Service {
	return NewService(Options{Store: f.store, ProviderFactory: func(string) contract.Provider { return f.p }, AppSecretKey: "test-only-encryption-key", Orders: f.orders, Now: func() time.Time { return f.now }})
}
func (f *fixture) order(t *testing.T, id, user uint, uses int, mode string) {
	t.Helper()
	f.orders.orders[id] = &contract.PaidOrder{ID: id, OrderNo: "SMS-TEST", UserID: user, Paid: true, Items: []contract.PaidItem{{ProductID: 101, SKUID: 202, Quantity: 1, Uses: uses, Mode: mode}}}
	if _, err := f.s.SaveOffer(domain.Offer{ProductID: 101, SKUID: 202, Uses: uses, Mode: mode, Enabled: true}); err != nil {
		t.Fatal(err)
	}
}
func (f *fixture) grant(t *testing.T, user uint, uses int) {
	t.Helper()
	cards, err := f.s.GenerateCards(contract.GenerateCardsInput{Name: "test", Uses: uses, Quantity: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.Redeem(context.Background(), user, cards[0].Code); err != nil {
		t.Fatal(err)
	}
}
func mustStart(t *testing.T, f *fixture, user uint, key string) *contract.LeaseView {
	t.Helper()
	v, err := f.s.Start(context.Background(), user, key)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func assertBalance(t *testing.T, f *fixture, user uint, available, reserved, charged int) {
	t.Helper()
	v, err := f.s.Me(user)
	if err != nil {
		t.Fatal(err)
	}
	if v.AvailableUses != available || v.ReservedUses != reserved || v.ChargedUses != charged {
		t.Fatalf("balance=%+v, want available/reserved/charged=%d/%d/%d", v, available, reserved, charged)
	}
}

func TestPaidDeliveryUsesImmutableSnapshotAndIsConcurrentIdempotent(t *testing.T) {
	f := setup(t)
	f.order(t, 11, 7, 2, "direct")
	if _, err := f.s.SaveOffer(domain.Offer{ProductID: 101, SKUID: 202, Uses: 99, Mode: "card", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := f.s.DeliverPaidOrder(context.Background(), 11); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	assertBalance(t, f, 7, 2, 0, 0)
	if f.p.creates.Load() != 0 {
		t.Fatal("payment allocated an expiring number")
	}
}

func TestCardRedemptionOnceAndSecretsNotListed(t *testing.T) {
	f := setup(t)
	f.order(t, 12, 7, 3, "card")
	d, err := f.s.DeliverPaidOrder(context.Background(), 12)
	if err != nil || len(d.Codes) != 1 {
		t.Fatalf("delivery=%+v err=%v", d, err)
	}
	repeat, err := f.s.DeliverPaidOrder(context.Background(), 12)
	if err != nil || repeat.Codes[0] != d.Codes[0] {
		t.Fatal("delivery did not preserve card")
	}
	rows, _, err := f.s.ListCards(contract.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(rows)
	if strings.Contains(string(raw), d.Codes[0]) {
		t.Fatal("card list leaked full redemption secret")
	}
	stored, err := f.store.CardsByOrder(12, false)
	if err != nil {
		t.Fatal(err)
	}
	if stored[0].CodeEncrypted == d.Codes[0] || strings.Contains(stored[0].CodeHash, d.Codes[0]) {
		t.Fatal("plaintext card persisted")
	}
	var wg sync.WaitGroup
	success := atomic.Int32{}
	for _, user := range []uint{8, 9} {
		wg.Add(1)
		go func(u uint) {
			defer wg.Done()
			if _, e := f.s.Redeem(context.Background(), u, d.Codes[0]); e == nil {
				success.Add(1)
			} else if !errors.Is(e, contract.ErrUsed) {
				t.Errorf("redeem: %v", e)
			}
		}(user)
	}
	wg.Wait()
	if success.Load() != 1 {
		t.Fatalf("redeemed %d times", success.Load())
	}
	if err = f.s.RevokeDeliveryForRefund(context.Background(), 12); !errors.Is(err, contract.ErrRefundBlocked) {
		t.Fatalf("redeemed card refund permitted: %v", err)
	}
}

func TestRefundTombstoneBlocksLateDeliveryAndUnusedGrantIsRevoked(t *testing.T) {
	f := setup(t)
	f.order(t, 13, 7, 2, "direct")
	if err := f.s.CheckRefundAllowed(13); !errors.Is(err, contract.ErrRefundBlocked) {
		t.Fatal("unmarked refund allowed")
	}
	if err := f.s.RevokeDeliveryForRefund(context.Background(), 13); err != nil {
		t.Fatal(err)
	}
	if err := f.s.CheckRefundAllowed(13); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DeliverPaidOrder(context.Background(), 13); !errors.Is(err, contract.ErrRefundBlocked) {
		t.Fatalf("late delivery resurrected: %v", err)
	}
	f.order(t, 14, 7, 2, "direct")
	if _, err := f.s.DeliverPaidOrder(context.Background(), 14); err != nil {
		t.Fatal(err)
	}
	if err := f.s.RevokeDeliveryForRefund(context.Background(), 14); err != nil {
		t.Fatal(err)
	}
	assertBalance(t, f, 7, 0, 0, 0)
}

func TestUnknownCreateKeepsHoldAndReusesSameKeyAfterRestart(t *testing.T) {
	f := setup(t)
	f.grant(t, 7, 1)
	var firstKey string
	f.p.create = func(ctx context.Context, key string) (*contract.ProviderLease, error) {
		if firstKey == "" {
			firstKey = key
			return nil, &contract.ProviderError{Code: "request_unconfirmed", Pending: true}
		}
		if key != firstKey {
			t.Fatal("changed idempotency key after uncertain mutation")
		}
		if _, err := f.s.Me(7); err != nil {
			t.Fatal(err)
		}
		return waiting("job-stable"), nil
	}
	v := mustStart(t, f, 7, "user-create-001")
	if v.PendingAction != "create" {
		t.Fatalf("pending=%+v", v)
	}
	assertBalance(t, f, 7, 0, 1, 0)
	f.s = f.service()
	f.now = f.now.Add(6 * time.Second)
	again := mustStart(t, f, 7, "user-create-001")
	if again.ID != v.ID || again.Phone == "" {
		t.Fatalf("bad resumed lease: %+v", again)
	}
	assertBalance(t, f, 7, 0, 1, 0)
	if f.p.creates.Load() != 2 {
		t.Fatalf("create requests=%d", f.p.creates.Load())
	}
}

func TestCreateRejectionReturnsUseButAmbiguousErrorsDoNot(t *testing.T) {
	for _, test := range []struct {
		code     string
		pending  bool
		released bool
	}{{"insufficient_quota", false, true}, {"invalid_response", true, false}, {"request_unconfirmed", true, false}, {"rate_limited", true, false}} {
		t.Run(test.code+string(rune('0'+btoi(test.pending))), func(t *testing.T) {
			f := setup(t)
			f.grant(t, 7, 1)
			f.p.create = func(context.Context, string) (*contract.ProviderLease, error) {
				return nil, &contract.ProviderError{Code: test.code, Pending: test.pending}
			}
			_ = mustStart(t, f, 7, "create-rejection")
			if test.released {
				assertBalance(t, f, 7, 1, 0, 0)
			} else {
				assertBalance(t, f, 7, 0, 1, 0)
			}
		})
	}
}
func TestUnknownCreateThenRejectedRetryCannotReleaseHold(t *testing.T) {
	for _, code := range []string{"rate_limited", "authentication_failed", "insufficient_quota"} {
		t.Run(code, func(t *testing.T) {
			f := setup(t)
			f.grant(t, 7, 1)
			var key string
			attempt := 0
			f.p.create = func(_ context.Context, k string) (*contract.ProviderLease, error) {
				attempt++
				if key == "" {
					key = k
				} else if key != k {
					t.Fatal("lost stable key")
				}
				if attempt == 1 {
					return nil, &contract.ProviderError{Code: "request_unconfirmed", Pending: true}
				}
				return nil, &contract.ProviderError{Code: code, Pending: false}
			}
			v := mustStart(t, f, 7, "uncertain-then-denied")
			f.s = f.service()
			f.now = f.now.Add(6 * time.Second)
			if _, err := f.s.Refresh(context.Background(), 7, v.ID); err != nil {
				t.Fatal(err)
			}
			assertBalance(t, f, 7, 0, 1, 0)
		})
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestUnconfirmedExpiryKeepsHoldAndLateSMSChargesOnce(t *testing.T) {
	f := setup(t)
	f.grant(t, 7, 1)
	v := mustStart(t, f, 7, "expiry-late-code")
	f.p.get = func(_ context.Context, id string) (*contract.ProviderLease, error) {
		r := waiting(id)
		r.Status = "expired"
		r.ExpiresAt = ptr(f.now.Add(-time.Minute))
		return r, nil
	}
	f.now = f.now.Add(6 * time.Second)
	if _, err := f.s.Refresh(context.Background(), 7, v.ID); err != nil {
		t.Fatal(err)
	}
	assertBalance(t, f, 7, 0, 1, 0)
	f.p.get = func(_ context.Context, id string) (*contract.ProviderLease, error) {
		r := waiting(id)
		r.SMSCode = "123456"
		r.QuotaCharged = ptr(true)
		return r, nil
	}
	f.now = f.now.Add(6 * time.Second)
	got, err := f.s.Refresh(context.Background(), 7, v.ID)
	if err != nil || got.SMSCode != "123456" {
		t.Fatalf("late result=%+v err=%v", got, err)
	}
	assertBalance(t, f, 7, 0, 0, 1)
	l, _ := f.store.Lease(v.ID, 7, false)
	r := waiting(*l.ProviderJobID)
	r.QuotaCharged = ptr(true)
	for range 3 {
		if err = f.s.applyResult(7, l.ID, l.OperationID, r, nil); err != nil {
			t.Fatal(err)
		}
	}
	assertBalance(t, f, 7, 0, 0, 1)
	r.QuotaCharged = ptr(false)
	r.SettlementFinal = true
	if err = f.s.applyResult(7, l.ID, l.OperationID, r, nil); err != nil {
		t.Fatal(err)
	}
	assertBalance(t, f, 7, 0, 0, 1)
}

func TestSMSWithMissingChargeReceiptDoesNotGuessSettlement(t *testing.T) {
	f := setup(t)
	f.grant(t, 7, 1)
	f.p.create = func(context.Context, string) (*contract.ProviderLease, error) {
		r := waiting("sms-no-charge-receipt")
		r.SMSCode = "123456"
		r.QuotaCharged = nil
		return r, nil
	}
	v := mustStart(t, f, 7, "unknown-charge-code")
	if v.QuotaCharged != nil {
		t.Fatal("invented charge flag")
	}
	assertBalance(t, f, 7, 0, 1, 0)
}

func TestRelease202DoesNotReturnUseUntilFinalRead(t *testing.T) {
	f := setup(t)
	f.grant(t, 7, 1)
	v := mustStart(t, f, 7, "release-create-001")
	pending, err := f.s.Control(context.Background(), 7, v.ID, "release", "release-op-0001")
	if err != nil || pending.PendingAction != "release" {
		t.Fatalf("release=%+v err=%v", pending, err)
	}
	assertBalance(t, f, 7, 0, 1, 0)
	f.p.get = func(_ context.Context, id string) (*contract.ProviderLease, error) {
		r := waiting(id)
		r.Status = "cancelled"
		r.SettlementFinal = true
		r.PhoneReady = false
		return r, nil
	}
	f.now = f.now.Add(6 * time.Second)
	done, err := f.s.Refresh(context.Background(), 7, v.ID)
	if err != nil || done.Status != "released" {
		t.Fatalf("final=%+v err=%v", done, err)
	}
	assertBalance(t, f, 7, 1, 0, 0)
}

func TestFinalFalseReceiptWithCodeCannotReturnUse(t *testing.T) {
	f := setup(t)
	f.grant(t, 7, 1)
	v := mustStart(t, f, 7, "contradictory-code")
	f.p.get = func(_ context.Context, id string) (*contract.ProviderLease, error) {
		r := waiting(id)
		r.SettlementFinal = true
		r.SMSCode = "654321"
		return r, nil
	}
	f.now = f.now.Add(6 * time.Second)
	if _, err := f.s.Refresh(context.Background(), 7, v.ID); err != nil {
		t.Fatal(err)
	}
	assertBalance(t, f, 7, 0, 1, 0)
}

func TestOwnershipAndConcurrentReservations(t *testing.T) {
	f := setup(t)
	f.grant(t, 7, 1)
	var wg sync.WaitGroup
	success := atomic.Int32{}
	var saved string
	var mu sync.Mutex
	for _, key := range []string{"parallel-create-1", "parallel-create-2"} {
		wg.Add(1)
		go func(k string) {
			defer wg.Done()
			v, e := f.s.Start(context.Background(), 7, k)
			if e == nil {
				success.Add(1)
				mu.Lock()
				saved = v.ID
				mu.Unlock()
			} else if !errors.Is(e, contract.ErrNoUses) {
				t.Errorf("start: %v", e)
			}
		}(key)
	}
	wg.Wait()
	if success.Load() != 1 || f.p.creates.Load() != 1 {
		t.Fatalf("success/calls=%d/%d", success.Load(), f.p.creates.Load())
	}
	assertBalance(t, f, 7, 0, 1, 0)
	if _, err := f.s.GetLease(8, saved); !errors.Is(err, contract.ErrNotFound) {
		t.Fatal("other user read")
	}
	if _, err := f.s.Refresh(context.Background(), 8, saved); !errors.Is(err, contract.ErrNotFound) {
		t.Fatal("other user refresh")
	}
	if _, err := f.s.Control(context.Background(), 8, saved, "release", "foreign-release"); !errors.Is(err, contract.ErrNotFound) {
		t.Fatal("other user control")
	}
	if f.p.gets.Load() != 0 || f.p.controls.Load() != 0 {
		t.Fatal("foreign action reached provider")
	}
}

func TestKeyRotationBlockedWhileReservedAndDisabledStillReconciles(t *testing.T) {
	f := setup(t)
	f.grant(t, 7, 2)
	v := mustStart(t, f, 7, "rotate-reserved-01")
	if _, err := f.s.UpdateSettings(contract.SettingsInput{Enabled: true, APIKey: "another-test-key", CostPerUse: "2"}); !errors.Is(err, contract.ErrBusy) {
		t.Fatalf("rotation permitted: %v", err)
	}
	if _, err := f.s.UpdateSettings(contract.SettingsInput{Enabled: false, CostPerUse: "2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Start(context.Background(), 7, "disabled-create"); !errors.Is(err, contract.ErrDisabled) {
		t.Fatal("disabled create allowed")
	}
	f.now = f.now.Add(6 * time.Second)
	if _, err := f.s.Refresh(context.Background(), 7, v.ID); err != nil {
		t.Fatal(err)
	}
	if f.p.gets.Load() != 1 {
		t.Fatal("disabled existing lease not reconciled")
	}
	cfg, err := f.s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(cfg)
	if strings.Contains(string(raw), "test-key") || strings.Contains(string(raw), "test-only-provider-key") {
		t.Fatal("settings leaked secret")
	}
}

func TestRefundedSourceCannotStartOrRedeem(t *testing.T) {
	f := setup(t)
	f.order(t, 15, 7, 1, "direct")
	if _, err := f.s.DeliverPaidOrder(context.Background(), 15); err != nil {
		t.Fatal(err)
	}
	f.orders.orders[15].Refunded = true
	if _, err := f.s.Start(context.Background(), 7, "refunded-source"); !errors.Is(err, contract.ErrNoUses) {
		t.Fatalf("refunded source start: %v", err)
	}
	f.order(t, 16, 7, 1, "card")
	d, err := f.s.DeliverPaidOrder(context.Background(), 16)
	if err != nil {
		t.Fatal(err)
	}
	f.orders.orders[16].Refunded = true
	if _, err = f.s.Redeem(context.Background(), 8, d.Codes[0]); !errors.Is(err, contract.ErrRefundBlocked) {
		t.Fatal("refunded card redeemed")
	}
}

func TestPhoneReadinessAndChangeGeneration(t *testing.T) {
	f := setup(t)
	f.grant(t, 7, 1)
	f.p.create = func(context.Context, string) (*contract.ProviderLease, error) {
		r := waiting("change-job")
		r.PhoneReady = false
		return r, nil
	}
	v := mustStart(t, f, 7, "change-phone-start")
	if v.Phone != "" {
		t.Fatal("showed unready phone")
	}
	f.now = f.now.Add(6 * time.Second)
	if _, err := f.s.Refresh(context.Background(), 7, v.ID); err != nil {
		t.Fatal(err)
	}
	f.p.change = func(_ context.Context, id, key string, c contract.ControlRequest) (*contract.ProviderLease, error) {
		if c.LeaseGeneration == nil || *c.LeaseGeneration != 1 || c.ExecutionGeneration == nil {
			t.Fatal("missing exact control snapshot")
		}
		r := waiting(id)
		r.Pending = true
		return r, nil
	}
	r, err := f.s.Control(context.Background(), 7, v.ID, "change", "change-phone-key")
	if err != nil {
		t.Fatal(err)
	}
	if r.Phone != "" || r.PendingAction != "change" {
		t.Fatalf("old phone exposed during change: %+v", r)
	}
	f.p.get = func(_ context.Context, id string) (*contract.ProviderLease, error) {
		r := waiting(id)
		r.LeaseGeneration = ptr(int64(2))
		r.PhoneNumber = "15550000002"
		return r, nil
	}
	f.now = f.now.Add(6 * time.Second)
	r, err = f.s.Refresh(context.Background(), 7, v.ID)
	if err != nil || r.PendingAction != "" || r.Phone != "15550000002" {
		t.Fatalf("changed=%+v err=%v", r, err)
	}
	assertBalance(t, f, 7, 0, 1, 0)
}

func TestReconcileOldestDueLeaseFirst(t *testing.T) {
	f := setup(t)
	f.grant(t, 7, 2)
	olderLease := mustStart(t, f, 7, "older-lease-0001")
	f.now = f.now.Add(time.Second)
	_ = mustStart(t, f, 7, "newer-lease-0002")
	f.now = f.now.Add(10 * time.Second)
	var seen string
	f.p.get = func(_ context.Context, id string) (*contract.ProviderLease, error) {
		seen = id
		return waiting(id), nil
	}
	if n, err := f.s.Reconcile(context.Background(), 1); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	l, _ := f.store.Lease(olderLease.ID, 7, false)
	if seen != *l.ProviderJobID {
		t.Fatal("older due lease starved")
	}
}

func TestControlConflictReadsCurrentCodeInsteadOfReplayingPost(t *testing.T) {
	f := setup(t)
	f.grant(t, 7, 1)
	v := mustStart(t, f, 7, "conflict-control-create")
	f.p.change = func(context.Context, string, string, contract.ControlRequest) (*contract.ProviderLease, error) {
		return nil, &contract.ProviderError{Code: "state_conflict", HTTPStatus: 409}
	}
	if _, err := f.s.Control(context.Background(), 7, v.ID, "change", "conflict-control-key"); err != nil {
		t.Fatal(err)
	}
	f.p.get = func(_ context.Context, id string) (*contract.ProviderLease, error) {
		r := waiting(id)
		r.SMSCode = "456789"
		r.QuotaCharged = ptr(true)
		return r, nil
	}
	f.now = f.now.Add(6 * time.Second)
	r, err := f.s.Refresh(context.Background(), 7, v.ID)
	if err != nil || r.SMSCode != "456789" || r.PendingAction != "" {
		t.Fatalf("reconciled=%+v err=%v", r, err)
	}
	if f.p.controls.Load() != 1 || f.p.gets.Load() != 1 {
		t.Fatal("conflicting control was replayed without a read")
	}
	assertBalance(t, f, 7, 0, 0, 1)
}

func TestGenerationChangeClearsOldCodeAndRetainsChargeEvidence(t *testing.T) {
	f := setup(t)
	f.grant(t, 7, 1)
	v := mustStart(t, f, 7, "generation-data-test")
	l, _ := f.store.Lease(v.ID, 7, false)
	r := waiting(*l.ProviderJobID)
	r.SMSCode = "old-code"
	r.QuotaCharged = nil
	if err := f.s.applyResult(7, l.ID, l.OperationID, r, nil); err != nil {
		t.Fatal(err)
	}
	r = waiting(*l.ProviderJobID)
	r.PhoneNumber = "15550000002"
	r.LeaseGeneration = ptr(int64(2))
	r.SettlementFinal = true
	r.QuotaCharged = ptr(false)
	if err := f.s.applyResult(7, l.ID, l.OperationID, r, nil); err != nil {
		t.Fatal(err)
	}
	view, err := f.s.GetLease(7, l.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.SMSCode != "" || view.Phone != "15550000002" {
		t.Fatalf("cross-generation data mixed: %+v", view)
	}
	assertBalance(t, f, 7, 0, 1, 0)
}

func TestMissingGenerationAndPendingDisableControlAndSettlement(t *testing.T) {
	f := setup(t)
	f.grant(t, 7, 1)
	v := mustStart(t, f, 7, "missing-generation")
	l, _ := f.store.Lease(v.ID, 7, false)
	r := waiting(*l.ProviderJobID)
	r.LeaseGeneration = nil
	r.ExecutionGeneration = nil
	r.SettlementFinal = true
	r.SMSCode = "untrusted-code"
	if err := f.s.applyResult(7, l.ID, l.OperationID, r, nil); err != nil {
		t.Fatal(err)
	}
	view, _ := f.s.GetLease(7, l.ID)
	if view.CanChange || view.CanRelease || view.SMSCode != "" {
		t.Fatalf("unconfirmed generation trusted: %+v", view)
	}
	assertBalance(t, f, 7, 0, 1, 0)
	r = waiting(*l.ProviderJobID)
	r.Pending = true
	if err := f.s.applyResult(7, l.ID, l.OperationID, r, nil); err != nil {
		t.Fatal(err)
	}
	view, _ = f.s.GetLease(7, l.ID)
	if view.CanChange || view.CanRelease {
		t.Fatal("pending provider state allows control")
	}
	if _, err := f.s.Control(context.Background(), 7, l.ID, "release", "unsafe-pending-control"); !errors.Is(err, contract.ErrConflict) {
		t.Fatalf("pending state released: %v", err)
	}
}

func TestCommittedRunningCreateResumesWithoutAssumingRejectedRetryWasFree(t *testing.T) {
	f := setup(t)
	f.grant(t, 7, 1)
	f.p.create = func(context.Context, string) (*contract.ProviderLease, error) {
		return nil, &contract.ProviderError{Code: "request_unconfirmed", Pending: true}
	}
	v := mustStart(t, f, 7, "crash-running-create")
	l, _ := f.store.Lease(v.ID, 7, false)
	op, _ := f.store.Operation(l.OperationID, false)
	// Simulate a crash between request dispatch and its first result commit.
	op.State = "running"
	op.Uncertain = false
	op.LockedUntil = ptr(f.now.Add(time.Minute))
	if err := f.store.SaveOperation(op); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(2 * time.Minute)
	f.s = f.service()
	f.p.create = func(context.Context, string) (*contract.ProviderLease, error) {
		return nil, &contract.ProviderError{Code: "authentication_failed", HTTPStatus: 401}
	}
	if _, err := f.s.Refresh(context.Background(), 7, v.ID); err != nil {
		t.Fatal(err)
	}
	assertBalance(t, f, 7, 0, 1, 0)
}

func TestReadAndPollingDoNotRepeatProviderRequestsDuringCooldown(t *testing.T) {
	f := setup(t)
	f.grant(t, 7, 1)
	v := mustStart(t, f, 7, "cooldown-start-key")
	for range 8 {
		if _, err := f.s.GetLease(7, v.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.s.Refresh(context.Background(), 7, v.ID); err != nil {
			t.Fatal(err)
		}
	}
	if f.p.gets.Load() != 0 {
		t.Fatal("cooldown did not throttle upstream")
	}
	f.now = f.now.Add(6 * time.Second)
	for range 8 {
		if _, err := f.s.Refresh(context.Background(), 7, v.ID); err != nil {
			t.Fatal(err)
		}
	}
	if f.p.gets.Load() != 1 {
		t.Fatalf("poll calls=%d", f.p.gets.Load())
	}
}

func TestConcurrentRefundAndDeliveryAlwaysLeavesRevokedEntitlement(t *testing.T) {
	f := setup(t)
	f.order(t, 17, 7, 2, "direct")
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, err := f.s.DeliverPaidOrder(context.Background(), 17); err != nil && !errors.Is(err, contract.ErrRefundBlocked) {
			t.Errorf("delivery: %v", err)
		}
	}()
	go func() {
		defer wg.Done()
		if err := f.s.RevokeDeliveryForRefund(context.Background(), 17); err != nil {
			t.Errorf("revoke: %v", err)
		}
	}()
	wg.Wait()
	if err := f.s.CheckRefundAllowed(17); err != nil {
		t.Fatal(err)
	}
	assertBalance(t, f, 7, 0, 0, 0)
}

func TestReservedUsePreventsRefund(t *testing.T) {
	f := setup(t)
	f.order(t, 18, 7, 2, "direct")
	if _, err := f.s.DeliverPaidOrder(context.Background(), 18); err != nil {
		t.Fatal(err)
	}
	_ = mustStart(t, f, 7, "refund-reserved-use")
	if err := f.s.RevokeDeliveryForRefund(context.Background(), 18); !errors.Is(err, contract.ErrRefundBlocked) {
		t.Fatalf("reserved use refunded: %v", err)
	}
	assertBalance(t, f, 7, 1, 1, 0)
}
