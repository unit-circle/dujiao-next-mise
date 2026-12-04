package application

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
)

func capacityProviderResult(n int) *contract.ProviderAccount {
	return &contract.ProviderAccount{AvailableUses: ptr(n), RemainingUses: ptr(n), ReservedUses: ptr(0)}
}
func setCapacity(t *testing.T, f *fixture, n int) {
	t.Helper()
	f.p.me = func(context.Context) (*contract.ProviderAccount, error) { return capacityProviderResult(n), nil }
	if _, e := f.s.SyncCapacity(context.Background()); e != nil {
		t.Fatal(e)
	}
}
func assertCapacity(t *testing.T, f *fixture, n int) {
	t.Helper()
	v, e := f.s.Capacity()
	if e != nil || !v.Ready || v.AvailableUses != n {
		t.Fatalf("capacity=%+v err=%v want=%d", v, e, n)
	}
}
func reserveOrder(t *testing.T, f *fixture, id uint, uses int) error {
	t.Helper()
	return f.store.WithinTransaction(func(tx contract.Store) error {
		return tx.ReserveOrder(contract.CapacityOrder{OrderID: id, UserID: 7, Items: []contract.PaidItem{{ProductID: 101, SKUID: 202, Uses: uses, Quantity: 1, Mode: "direct"}}})
	})
}

func TestCapacityConcurrentOrdersShareLastNineUses(t *testing.T) {
	f := setup(t)
	f.now = time.Now()
	setCapacity(t, f, 10)
	f.order(t, 1, 7, 1, "direct")
	if _, e := f.s.DeliverPaidOrder(context.Background(), 1); e != nil {
		t.Fatal(e)
	}
	assertCapacity(t, f, 9)
	var wg sync.WaitGroup
	var ok atomic.Int32
	errs := make(chan error, 30)
	won := make(chan uint, 30)
	for i := uint(2); i < 32; i++ {
		wg.Add(1)
		go func(id uint) {
			defer wg.Done()
			e := reserveOrder(t, f, id, 1)
			if e == nil {
				ok.Add(1)
				won <- id
			} else if !errors.Is(e, contract.ErrCapacity) {
				errs <- e
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	close(won)
	for e := range errs {
		t.Fatal(e)
	}
	if ok.Load() != 9 {
		t.Fatalf("accepted %d orders", ok.Load())
	}
	assertCapacity(t, f, 0)
	id := <-won
	if e := reserveOrder(t, f, id, 1); e != nil {
		t.Fatal(e)
	}
	assertCapacity(t, f, 0)
	for range 2 {
		if e := f.store.WithinTransaction(func(tx contract.Store) error { return tx.ReleaseOrder(id) }); e != nil {
			t.Fatal(e)
		}
	}
	assertCapacity(t, f, 1)
	if e := reserveOrder(t, f, 99, 1); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		if e := f.store.WithinTransaction(func(tx contract.Store) error { return tx.CommitOrder(99) }); e != nil {
			t.Fatal(e)
		}
	}
	assertCapacity(t, f, 0)
}

func TestRevocationBeforeDeliveryReturnsHeldCapacityWithoutRevival(t *testing.T) {
	for _, paid := range []bool{false, true} {
		t.Run(fmt.Sprintf("committed_%v", paid), func(t *testing.T) {
			f := setup(t)
			f.now = time.Now()
			setCapacity(t, f, 10)
			f.order(t, 51, 7, 3, "direct")
			if err := reserveOrder(t, f, 51, 3); err != nil {
				t.Fatal(err)
			}
			if paid {
				if err := f.store.WithinTransaction(func(tx contract.Store) error { return tx.CommitOrder(51) }); err != nil {
					t.Fatal(err)
				}
			}
			assertCapacity(t, f, 7)
			for range 2 {
				if err := f.s.RevokeDeliveryForRefund(context.Background(), 51); err != nil {
					t.Fatal(err)
				}
				assertCapacity(t, f, 10)
			}
			if _, err := f.s.DeliverPaidOrder(context.Background(), 51); !errors.Is(err, contract.ErrRefundBlocked) {
				t.Fatalf("late delivery=%v", err)
			}
			if err := reserveOrder(t, f, 51, 3); !errors.Is(err, contract.ErrRefundBlocked) {
				t.Fatalf("late reopen=%v", err)
			}
			if err := f.store.WithinTransaction(func(tx contract.Store) error { return tx.CommitOrder(51) }); !errors.Is(err, contract.ErrRefundBlocked) {
				t.Fatalf("late payment=%v", err)
			}
			assertCapacity(t, f, 10)
		})
	}
}

func TestUnredeemedCardsAndRedemptionDoNotManufactureCapacity(t *testing.T) {
	f := setup(t)
	setCapacity(t, f, 10)
	cards, e := f.s.GenerateCards(contract.GenerateCardsInput{Name: "batch", Uses: 2, Quantity: 3})
	if e != nil {
		t.Fatal(e)
	}
	assertCapacity(t, f, 4)
	if _, e = f.s.Redeem(context.Background(), 7, cards[0].Code); e != nil {
		t.Fatal(e)
	}
	assertCapacity(t, f, 4)
	if _, e = f.s.GenerateCards(contract.GenerateCardsInput{Name: "too many", Uses: 5, Quantity: 1}); !errors.Is(e, contract.ErrCapacity) {
		t.Fatalf("oversold: %v", e)
	}
	listed, total, e := f.s.ListCards(contract.ListFilter{})
	if e != nil || total != 3 || len(listed) != 3 {
		t.Fatalf("failed transaction left cards: %d %v", total, e)
	}
	f.p.release = func(_ context.Context, id, key string, c contract.ControlRequest) (*contract.ProviderLease, error) {
		r := waiting(id)
		r.Pending = true
		return r, nil
	}
	l := mustStart(t, f, 7, "first-number")
	assertCapacity(t, f, 4)
	if _, e = f.s.Control(context.Background(), 7, l.ID, "release", "release-one"); e != nil {
		t.Fatal(e)
	}
	f.p.get = func(_ context.Context, id string) (*contract.ProviderLease, error) {
		r := waiting(id)
		r.Status = "cancelled"
		r.SettlementFinal = true
		return r, nil
	}
	f.now = f.now.Add(10 * time.Second)
	if _, e = f.s.Refresh(context.Background(), 7, l.ID); e != nil {
		t.Fatal(e)
	}
	assertBalance(t, f, 7, 2, 0, 0)
	assertCapacity(t, f, 4)
}

func TestCapacitySyncCannotReuseAChargeDuringInflightSnapshot(t *testing.T) {
	f := setup(t)
	setCapacity(t, f, 10)
	f.grant(t, 7, 1)
	assertCapacity(t, f, 9)
	started, finish := make(chan struct{}), make(chan struct{})
	f.p.me = func(context.Context) (*contract.ProviderAccount, error) {
		close(started)
		<-finish
		return capacityProviderResult(10), nil
	}
	done := make(chan error, 1)
	go func() { _, e := f.s.SyncCapacity(context.Background()); done <- e }()
	<-started
	f.p.create = func(_ context.Context, key string) (*contract.ProviderLease, error) {
		r := waiting("received-" + key)
		r.Status = "received"
		r.QuotaCharged = ptr(true)
		r.SMSCode = "654321"
		return r, nil
	}
	mustStart(t, f, 7, "charge-during-sync")
	close(finish)
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	assertCapacity(t, f, 9)
	setCapacity(t, f, 9)
	assertCapacity(t, f, 9)
}

func TestCapacityOutageExternalConsumptionAndStalenessCloseNewSales(t *testing.T) {
	f := setup(t)
	setCapacity(t, f, 10)
	f.grant(t, 7, 4)
	setCapacity(t, f, 3)
	assertCapacity(t, f, 0)
	f.p.me = func(context.Context) (*contract.ProviderAccount, error) { return nil, errors.New("offline") }
	if _, e := f.s.SyncCapacity(context.Background()); !errors.Is(e, contract.ErrCapacityUnavailable) {
		t.Fatal(e)
	}
	v, e := f.s.Capacity()
	if e != nil || v.Ready || v.AvailableUses != 0 {
		t.Fatalf("offline capacity %+v %v", v, e)
	}
	if e = f.s.EnsureCapacity(context.Background()); !errors.Is(e, contract.ErrCapacityUnavailable) {
		t.Fatalf("outage retry bypassed backoff: %v", e)
	}
	f.now = f.now.Add(16 * time.Second)
	setCapacity(t, f, 10)
	assertCapacity(t, f, 6)
	f.now = f.now.Add(46 * time.Second)
	v, e = f.s.Capacity()
	if e != nil || v.Ready || v.AvailableUses != 0 {
		t.Fatalf("stale capacity %+v %v", v, e)
	}
	if e = f.store.WithinTransaction(func(tx contract.Store) error {
		return tx.HoldAllocation(&domain.Allocation{Reference: "stale", Uses: 1, State: "held"}, f.now)
	}); !errors.Is(e, contract.ErrCapacityUnavailable) {
		t.Fatalf("stale sale accepted: %v", e)
	}
}

func TestCapacityLegacyIssuanceBackfilledBeforeSelling(t *testing.T) {
	f := setup(t)
	setCapacity(t, f, 10)
	if e := f.store.CreateDelivery(&domain.Delivery{OrderID: 1, UserID: 7, Mode: "direct", Uses: 2}); e != nil {
		t.Fatal(e)
	}
	if e := f.store.CreateGrant(&domain.Grant{Source: "order:1:item:0", OrderID: 1, UserID: 7, Uses: 2, ChargedUses: 1}); e != nil {
		t.Fatal(e)
	}
	if e := f.db.Delete(&domain.Capacity{}, 1).Error; e != nil {
		t.Fatal(e)
	}
	setCapacity(t, f, 9)
	assertCapacity(t, f, 8)
	setCapacity(t, f, 9)
	assertCapacity(t, f, 8)
}

func TestPartialRefundFreezeRejectApproveAndUsedRemainder(t *testing.T) {
	f := setup(t)
	setCapacity(t, f, 10)
	f.order(t, 1, 7, 10, "direct")
	if _, e := f.s.DeliverPaidOrder(context.Background(), 1); e != nil {
		t.Fatal(e)
	}
	// A confirmed charged use belongs to the original sale and remains non-refundable.
	gs, _ := f.store.Grants(7, false)
	gs[0].ChargedUses = 2
	if e := f.store.SaveGrant(&gs[0]); e != nil {
		t.Fatal(e)
	}
	v, e := f.s.RefundEligibility(context.Background(), 1, 7)
	if e != nil || v.AvailableUses != 8 || v.TotalUses != 10 {
		t.Fatalf("eligibility %+v %v", v, e)
	}
	in := contract.RefundFreezeInput{RequestKey: "refund-one", OrderID: 1, UserID: 7, Uses: 8}
	for range 2 {
		if _, e = f.s.FreezeRefund(context.Background(), in); e != nil {
			t.Fatal(e)
		}
	}
	assertBalance(t, f, 7, 0, 0, 2)
	assertCapacity(t, f, 0)
	if _, e = f.s.Start(context.Background(), 7, "frozen-use"); !errors.Is(e, contract.ErrNoUses) {
		t.Fatalf("spent frozen use: %v", e)
	}
	for range 2 {
		if _, e = f.s.ReleaseRefund(context.Background(), in.RequestKey); e != nil {
			t.Fatal(e)
		}
	}
	assertBalance(t, f, 7, 8, 0, 2)
	in.RequestKey = "refund-two"
	if _, e = f.s.FreezeRefund(context.Background(), in); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		h, e := f.s.ApproveRefund(context.Background(), in.RequestKey)
		if e != nil || h.State != "approved" {
			t.Fatalf("approve %+v %v", h, e)
		}
	}
	assertBalance(t, f, 7, 0, 0, 2)
	assertCapacity(t, f, 8)
	if _, e = f.s.ReleaseRefund(context.Background(), in.RequestKey); !errors.Is(e, contract.ErrConflict) {
		t.Fatal("approved refund reopened")
	}
	v, e = f.s.RefundEligibility(context.Background(), 1, 7)
	if e != nil || v.RefundedUses != 8 || v.AvailableUses != 0 {
		t.Fatalf("post refund %+v %v", v, e)
	}
}

func TestPartialCardRefundThenRedeemAndRefundSameOwner(t *testing.T) {
	f := setup(t)
	setCapacity(t, f, 10)
	f.order(t, 1, 7, 10, "card")
	d, e := f.s.DeliverPaidOrder(context.Background(), 1)
	if e != nil {
		t.Fatal(e)
	}
	in := contract.RefundFreezeInput{RequestKey: "card-partial", OrderID: 1, UserID: 7, Uses: 3}
	if _, e = f.s.FreezeRefund(context.Background(), in); e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.Redeem(context.Background(), 7, d.Codes[0]); !errors.Is(e, contract.ErrRefundBlocked) {
		t.Fatalf("redeemed frozen card: %v", e)
	}
	if _, e = f.s.ApproveRefund(context.Background(), in.RequestKey); e != nil {
		t.Fatal(e)
	}
	assertCapacity(t, f, 3)
	if _, e = f.s.Redeem(context.Background(), 7, d.Codes[0]); e != nil {
		t.Fatal(e)
	}
	assertBalance(t, f, 7, 7, 0, 0)
	v, e := f.s.RefundEligibility(context.Background(), 1, 7)
	if e != nil || v.AvailableUses != 7 || v.RefundedUses != 3 {
		t.Fatalf("redeemed eligibility %+v %v", v, e)
	}
	in.RequestKey = "redeemed-card"
	in.Uses = 7
	if _, e = f.s.FreezeRefund(context.Background(), in); e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.ApproveRefund(context.Background(), in.RequestKey); e != nil {
		t.Fatal(e)
	}
	assertCapacity(t, f, 10)
	f.s = f.service()
	if _, e = f.s.Redeem(context.Background(), 7, d.Codes[0]); !errors.Is(e, contract.ErrRefundBlocked) {
		t.Fatalf("refunded card revived after restart: %v", e)
	}
	if _, e = f.s.Start(context.Background(), 7, "refunded-card-after-restart"); !errors.Is(e, contract.ErrNoUses) {
		t.Fatalf("refunded grant spent after restart: %v", e)
	}
	if _, e = f.s.DeliverPaidOrder(context.Background(), 1); !errors.Is(e, contract.ErrRefundBlocked) {
		t.Fatalf("refunded order reissued after restart: %v", e)
	}
}

func TestRefundCrossUserAndPendingSMSAreBlocked(t *testing.T) {
	for _, mode := range []string{"direct", "card"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			f.order(t, 1, 7, 2, mode)
			d, e := f.s.DeliverPaidOrder(context.Background(), 1)
			if e != nil {
				t.Fatal(e)
			}
			want := "sms_pending"
			if mode == "card" {
				if _, e = f.s.Redeem(context.Background(), 8, d.Codes[0]); e != nil {
					t.Fatal(e)
				}
				want = "card_transferred"
			} else {
				mustStart(t, f, 7, "pending-number")
			}
			v, e := f.s.RefundEligibility(context.Background(), 1, 7)
			if e != nil || v.BlockedReason != want {
				t.Fatalf("eligibility %+v %v", v, e)
			}
			if _, e = f.s.FreezeRefund(context.Background(), contract.RefundFreezeInput{RequestKey: "blocked", OrderID: 1, UserID: 7, Uses: 1}); !errors.Is(e, contract.ErrRefundBlocked) {
				t.Fatalf("freeze accepted: %v", e)
			}
		})
	}
}

func TestConcurrentRefundAndStartCannotSpendSameUse(t *testing.T) {
	f := setup(t)
	f.order(t, 1, 7, 1, "direct")
	if _, e := f.s.DeliverPaidOrder(context.Background(), 1); e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); _, e := f.s.Start(context.Background(), 7, "race-number"); results <- e }()
	go func() {
		defer wg.Done()
		_, e := f.s.FreezeRefund(context.Background(), contract.RefundFreezeInput{RequestKey: "race", OrderID: 1, UserID: 7, Uses: 1})
		results <- e
	}()
	wg.Wait()
	close(results)
	success := 0
	for e := range results {
		if e == nil {
			success++
		} else if !errors.Is(e, contract.ErrNoUses) && !errors.Is(e, contract.ErrRefundBlocked) {
			t.Fatal(e)
		}
	}
	if success != 1 {
		t.Fatal(fmt.Sprintf("%d competing operations succeeded", success))
	}
}
