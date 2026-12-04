package aftersales_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	app "github.com/dujiao-next/internal/modules/aftersales/application"
	ac "github.com/dujiao-next/internal/modules/aftersales/contract"
	ad "github.com/dujiao-next/internal/modules/aftersales/domain"
	store "github.com/dujiao-next/internal/modules/aftersales/infrastructure/gormstore"
	sc "github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type testCredit struct {
	ID        uint   `gorm:"primaryKey"`
	Reference string `gorm:"uniqueIndex"`
	OrderID   uint
	Amount    string
}
type fakeOrders struct {
	mu              sync.Mutex
	order           ac.Order
	supplier        ac.Supplier
	posts, credits  int
	failAfterCredit bool
	db              *gorm.DB
}

func (o *fakeOrders) Read(context.Context, string, uint) (*ac.Order, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.order
	return &r, nil
}
func (o *fakeOrders) ReadID(context.Context, uint) (*ac.Order, error) {
	return o.Read(context.Background(), "", 0)
}
func (o *fakeOrders) Supplier(context.Context, uint) (*ac.Supplier, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.supplier
	return &r, nil
}
func (o *fakeOrders) RequestSupplier(context.Context, uint, string) (*ac.Supplier, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.posts++
	r := o.supplier
	return &r, nil
}
func (o *fakeOrders) Credit(_ context.Context, r *ad.Request) (uint, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.credits++
	var existing testCredit
	e := o.db.Where("reference = ?", r.RequestKey).First(&existing).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		if e = o.db.Create(&testCredit{Reference: r.RequestKey, OrderID: r.OrderID, Amount: r.ApprovedAmount}).Error; e != nil {
			return 0, e
		}
		n, _ := decimal.NewFromString(o.order.Refunded)
		v, _ := decimal.NewFromString(r.ApprovedAmount)
		o.order.Refunded = n.Add(v).StringFixed(2)
	} else if e != nil {
		return 0, e
	}
	if o.failAfterCredit {
		o.failAfterCredit = false
		return 0, errors.New("synthetic receipt loss after durable credit")
	}
	return o.order.UserID, nil
}

type fakeSMS struct {
	mu                           sync.Mutex
	all, available, refunded     int
	holds                        map[string]sc.RefundHold
	freezes, approvals, releases int
	freezeErr                    error
	previousAtFreeze             *int
}

func (s *fakeSMS) RefundEligibility(context.Context, uint, uint) (*sc.RefundEligibility, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &sc.RefundEligibility{TotalUses: s.all, AvailableUses: s.available, RefundedUses: s.refunded}, nil
}
func (s *fakeSMS) FreezeRefund(_ context.Context, in sc.RefundFreezeInput) (*sc.RefundHold, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.freezes++
	if s.freezeErr != nil {
		return nil, s.freezeErr
	}
	if h, ok := s.holds[in.RequestKey]; ok {
		return &h, nil
	}
	if in.Uses > s.available {
		return nil, sc.ErrRefundBlocked
	}
	h := sc.RefundHold{RequestKey: in.RequestKey, OrderID: in.OrderID, UserID: in.UserID, Uses: in.Uses, TotalUses: s.all, PreviouslyRefundedUses: s.refunded, State: "frozen"}
	if s.previousAtFreeze != nil {
		h.PreviouslyRefundedUses = *s.previousAtFreeze
	}
	s.available -= in.Uses
	s.holds[in.RequestKey] = h
	return &h, nil
}
func (s *fakeSMS) ReleaseRefund(_ context.Context, key string) (*sc.RefundHold, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releases++
	h, ok := s.holds[key]
	if !ok {
		return nil, sc.ErrNotFound
	}
	if h.State == "frozen" {
		s.available += h.Uses
		h.State = "released"
		s.holds[key] = h
	}
	return &h, nil
}
func (s *fakeSMS) ApproveRefund(_ context.Context, key string) (*sc.RefundHold, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.approvals++
	h, ok := s.holds[key]
	if !ok {
		return nil, sc.ErrRefundBlocked
	}
	if h.State == "frozen" {
		s.refunded += h.Uses
		h.State = "approved"
		s.holds[key] = h
	}
	return &h, nil
}

func fixture(t *testing.T, kind string) (*app.Service, *store.Store, *gorm.DB, *fakeOrders, *fakeSMS) {
	t.Helper()
	db, e := gorm.Open(sqlite.Open(fmt.Sprintf("file:aftersales-%s?mode=memory&cache=shared", uuid.NewString())), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if e != nil {
		t.Fatal(e)
	}
	pool, _ := db.DB()
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	if e = db.AutoMigrate(&ad.Request{}, &ad.Audit{}, &testCredit{}); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(time.Hour)
	o := &fakeOrders{db: db, order: ac.Order{ID: 3, UserID: 7, OrderNo: "ORDER-3", Currency: "CNY", Total: "10.00", Refunded: "0.00", Kind: kind, Paid: true, Leaf: true, Deadline: &deadline}, supplier: ac.Supplier{Supported: true, Eligible: true, State: "NONE", Deadline: &deadline}}
	s := &fakeSMS{all: 10, available: 10, holds: map[string]sc.RefundHold{}}
	repo := store.New(db, nil)
	return app.New(repo, o, s), repo, db, o, s
}
func create(t *testing.T, s *app.Service) *ad.Request {
	t.Helper()
	r, e := s.Create(context.Background(), "ORDER-3", 7, ac.CreateInput{Reason: "unused", RequestID: uuid.NewString()})
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func countCredits(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if e := db.Model(&testCredit{}).Count(&n).Error; e != nil {
		t.Fatal(e)
	}
	return n
}

func TestRefundCanBeLocatedByParentLeafOrSupplierOrderBeforeApproval(t *testing.T) {
	s, repo, _, orders, _ := fixture(t, "supplier")
	orders.order.ParentOrderNo = "PARENT-42"
	orders.supplier.ProcurementID = 82
	orders.supplier.ProviderOrderID = "PROVIDER-91"
	r := create(t, s)
	for _, no := range []string{"ORDER-3", "PARENT-42", "PROVIDER-91"} {
		rows, count, err := repo.List(ac.Filter{OrderNo: no})
		if err != nil || count != 1 || len(rows) != 1 || rows[0].ID != r.ID || rows[0].ProcurementID != 82 {
			t.Fatalf("lookup %s: count=%d rows=%v error=%v", no, count, rows, err)
		}
		_, count, err = repo.List(ac.Filter{OrderNo: no, UserID: 99})
		if err != nil || count != 0 {
			t.Fatalf("foreign owner lookup: count=%d error=%v", count, err)
		}
	}
	if orders.posts != 0 || orders.credits != 0 {
		t.Fatal("reference binding or lookup caused a financial side effect")
	}
}

func TestManualApprovalIsRequiredBeforeAnyCreditOrSupplierMutation(t *testing.T) {
	for _, kind := range []string{"sms", "supplier"} {
		t.Run(kind, func(t *testing.T) {
			s, _, db, o, sms := fixture(t, kind)
			r := create(t, s)
			if r.Status != "pending" {
				t.Fatalf("status=%s", r.Status)
			}
			if e := s.Process(context.Background(), r.ID); e != nil {
				t.Fatal(e)
			}
			if o.posts != 0 || o.credits != 0 || sms.approvals != 0 || countCredits(t, db) != 0 {
				t.Fatal("side effect before review")
			}
			if _, e := s.Review(context.Background(), 0, r.ID, ac.ReviewInput{Action: "approve"}); !errors.Is(e, ac.ErrNotFound) {
				t.Fatalf("anonymous review=%v", e)
			}
		})
	}
}

func TestSMSRejectRestoresFrozenUsesWithoutCredit(t *testing.T) {
	s, _, db, o, sms := fixture(t, "sms")
	r := create(t, s)
	if sms.available != 0 {
		t.Fatal("uses not frozen")
	}
	r, e := s.Review(context.Background(), 9, r.ID, ac.ReviewInput{Action: "reject", Note: "not approved"})
	if e != nil {
		t.Fatal(e)
	}
	if r.Status != "rejected" || r.ActiveOrderID != nil || sms.available != 10 || sms.refunded != 0 || o.credits != 0 {
		t.Fatalf("reject did not release %#v", r)
	}
	if _, e = s.Review(context.Background(), 9, r.ID, ac.ReviewInput{Action: "reject", Note: "same"}); e != nil {
		t.Fatal(e)
	}
	if sms.available != 10 || countCredits(t, db) != 0 {
		t.Fatal("repeat rejection changed funds")
	}
}

func TestSupplierApprovalWaitsForConfirmedOrderRefund(t *testing.T) {
	s, _, db, o, _ := fixture(t, "supplier")
	r := create(t, s)
	o.supplier.State = "APPROVED"
	r, e := s.Review(context.Background(), 9, r.ID, ac.ReviewInput{Action: "approve"})
	if e != nil {
		t.Fatal(e)
	}
	if r.Status != "upstream_pending" || o.posts != 1 || countCredits(t, db) != 0 {
		t.Fatalf("approved prematurely settled %#v", r)
	}
	if e = s.Process(context.Background(), r.ID); e != nil {
		t.Fatal(e)
	}
	if o.posts != 1 || countCredits(t, db) != 0 {
		t.Fatal("poll mutated or credited unconfirmed refund")
	}
	o.supplier.Confirmed = true
	if e = s.Process(context.Background(), r.ID); e != nil {
		t.Fatal(e)
	}
	r, e = s.Get(r.ID)
	if e != nil || r.Status != "refunded" || countCredits(t, db) != 1 {
		t.Fatalf("confirmed not settled %#v %v", r, e)
	}
	for i := 0; i < 3; i++ {
		if e = s.Process(context.Background(), r.ID); e != nil {
			t.Fatal(e)
		}
	}
	if countCredits(t, db) != 1 || o.posts != 1 {
		t.Fatal("reconciliation repeated financial action")
	}
}

func TestLostCreditReceiptAndRestartDoNotDuplicateCredit(t *testing.T) {
	s, repo, db, o, sms := fixture(t, "sms")
	r := create(t, s)
	o.failAfterCredit = true
	r, e := s.Review(context.Background(), 9, r.ID, ac.ReviewInput{Action: "approve"})
	if e != nil {
		t.Fatal(e)
	}
	if r.Status != "settling" || countCredits(t, db) != 1 {
		t.Fatalf("unexpected intermediate state %#v", r)
	}
	s = app.New(repo, o, sms)
	if e = s.Process(context.Background(), r.ID); e != nil {
		t.Fatal(e)
	}
	r, e = s.Get(r.ID)
	if e != nil || r.Status != "refunded" || countCredits(t, db) != 1 || sms.refunded != 10 {
		t.Fatalf("restart duplicated side effect %#v %v", r, e)
	}
}

func TestConcurrentCreateHasOneActiveRequestAndOneHold(t *testing.T) {
	s, _, db, o, sms := fixture(t, "sms")
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := s.Create(context.Background(), "ORDER-3", 7, ac.CreateInput{Reason: "unused", RequestID: uuid.NewString()})
			if e != nil && !errors.Is(e, ac.ErrConflict) && !errors.Is(e, ac.ErrIneligible) {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	var count int64
	if e := db.Model(&ad.Request{}).Where("active_order_id IS NOT NULL").Count(&count).Error; e != nil {
		t.Fatal(e)
	}
	if count != 1 || len(sms.holds) != 1 || sms.available != 0 || o.credits != 0 {
		t.Fatalf("active=%d holds=%d available=%d", count, len(sms.holds), sms.available)
	}
}

func TestOptionsRejectForeignParentUnpaidAndPartialSupplier(t *testing.T) {
	for _, mode := range []string{"foreign", "parent", "unpaid", "partial", "expired", "missing_supplier_deadline"} {
		t.Run(mode, func(t *testing.T) {
			s, _, _, o, _ := fixture(t, "supplier")
			switch mode {
			case "foreign":
				o.order.UserID = 8
			case "parent":
				o.order.Leaf = false
			case "unpaid":
				o.order.Paid = false
			case "partial":
				o.order.Refunded = "1.00"
			case "expired":
				v := time.Now().Add(-time.Second)
				o.order.Deadline = &v
			case "missing_supplier_deadline":
				o.supplier.Deadline = nil
			}
			r, e := s.Options(context.Background(), "ORDER-3", 7)
			if e == nil && r.Eligible {
				t.Fatalf("ineligible mode=%s accepted", mode)
			}
			if o.posts != 0 || o.credits != 0 {
				t.Fatal("options mutated")
			}
		})
	}
}

func TestSMSIncrementalRefundRoundingReturnsFullPaidTotal(t *testing.T) {
	s, _, db, o, sms := fixture(t, "sms")
	sms.all = 3
	sms.available = 1
	for i := 0; i < 3; i++ {
		sms.available = 1
		r := create(t, s)
		r, e := s.Review(context.Background(), 9, r.ID, ac.ReviewInput{Action: "approve"})
		if e != nil || r.Status != "refunded" {
			t.Fatalf("round %d: %#v %v", i, r, e)
		}
	}
	if o.order.Refunded != "10.00" || sms.refunded != 3 || countCredits(t, db) != 3 {
		t.Fatalf("partial rounding lost funds: total=%s uses=%d", o.order.Refunded, sms.refunded)
	}
}

func TestPermanentFreezeFailureCanBeRejectedWithoutInventingReleasedUses(t *testing.T) {
	s, _, db, o, sms := fixture(t, "sms")
	sms.freezeErr = sc.ErrRefundBlocked
	r := create(t, s)
	if r.Status != "manual_review" {
		t.Fatalf("freeze refusal stranded case in %s", r.Status)
	}
	r, e := s.Review(context.Background(), 9, r.ID, ac.ReviewInput{Action: "reject", Note: "no eligible units"})
	if e != nil || r.Status != "rejected" || r.ActiveOrderID != nil {
		t.Fatalf("rejection did not close case %#v %v", r, e)
	}
	if sms.available != 10 || sms.refunded != 0 || o.credits != 0 || countCredits(t, db) != 0 {
		t.Fatal("failed freeze changed money or units")
	}
}

func TestFreezeReceiptDriftRequiresManualReviewAndNeverIncreasesUserAmount(t *testing.T) {
	s, _, db, o, sms := fixture(t, "sms")
	old := 1
	sms.previousAtFreeze = &old
	r := create(t, s)
	if r.Status != "manual_review" || r.RequestedAmount != "10.00" {
		t.Fatalf("changed hold automatically approved or repriced %#v", r)
	}
	if _, e := s.Review(context.Background(), 9, r.ID, ac.ReviewInput{Action: "approve"}); !errors.Is(e, ac.ErrConflict) {
		t.Fatalf("drift approved=%v", e)
	}
	if o.credits != 0 || countCredits(t, db) != 0 {
		t.Fatal("drift credited funds")
	}
	if _, e := s.Review(context.Background(), 9, r.ID, ac.ReviewInput{Action: "reject", Note: "hold changed"}); e != nil {
		t.Fatal(e)
	}
	if sms.available != 10 {
		t.Fatal("drift rejection did not release hold")
	}
}

func TestRequestIDCannotBeReusedByOtherUserOrWithDifferentReason(t *testing.T) {
	s, _, db, _, _ := fixture(t, "supplier")
	key := uuid.NewString()
	in := ac.CreateInput{Reason: "unused", RequestID: key}
	r, e := s.Create(context.Background(), "ORDER-3", 7, in)
	if e != nil {
		t.Fatal(e)
	}
	if again, e := s.Create(context.Background(), "ORDER-3", 7, in); e != nil || again.ID != r.ID {
		t.Fatalf("retry: %#v %v", again, e)
	}
	if _, e = s.Create(context.Background(), "ORDER-3", 8, in); !errors.Is(e, ac.ErrConflict) {
		t.Fatalf("foreign key reuse=%v", e)
	}
	in.Reason = "changed"
	if _, e = s.Create(context.Background(), "ORDER-3", 7, in); !errors.Is(e, ac.ErrConflict) {
		t.Fatalf("changed request reuse=%v", e)
	}
	if countCredits(t, db) != 0 {
		t.Fatal("idempotent request created credit")
	}
}
