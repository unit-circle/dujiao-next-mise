package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
)

func manualCard(t *testing.T, f *fixture, uses int) contract.CardView {
	t.Helper()
	rows, err := f.s.GenerateCards(contract.GenerateCardsInput{Name: "private test card", Uses: uses, Quantity: 1})
	if err != nil {
		t.Fatal(err)
	}
	return rows[0]
}

func listedCard(t *testing.T, f *fixture, id uint) contract.CardView {
	t.Helper()
	rows, _, err := f.s.ListCards(contract.ListFilter{PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ID == id {
			return row
		}
	}
	t.Fatal("card missing")
	return contract.CardView{}
}

func receiveOne(t *testing.T, f *fixture, user uint, key string) {
	t.Helper()
	f.p.create = func(_ context.Context, k string) (*contract.ProviderLease, error) {
		v := waiting("job-" + k)
		v.Status, v.SMSCode, v.QuotaCharged = "received", "123456", ptr(true)
		v.CanChange, v.CanRelease = ptr(false), ptr(false)
		return v, nil
	}
	v := mustStart(t, f, user, key)
	if v.QuotaCharged == nil || !*v.QuotaCharged || v.SMSCode == "" {
		t.Fatalf("charge was not settled: %+v", v)
	}
}

func TestAdminRevealOriginalCodeWithoutListOrAuditLeak(t *testing.T) {
	f := setup(t)
	c := manualCard(t, f, 4)
	for range 2 {
		got, err := f.s.RevealCard(93, c.ID)
		if err != nil || got != c.Code {
			t.Fatal("original card reveal failed", err)
		}
	}
	view := listedCard(t, f, c.ID)
	if view.Code != "" || !view.CanVoid || view.AvailableUses != 4 || view.TotalUses != 4 {
		t.Fatalf("view=%+v", view)
	}
	logs, _, err := f.store.ListLogs(contract.ListFilter{PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, log := range logs {
		if log.Kind == "card_revealed" {
			count++
			if log.AdminID != 93 || log.UserID != 0 || log.CardID != c.ID {
				t.Fatalf("admin was not explicitly attributed: %+v", log)
			}
		}
	}
	data, _ := json.Marshal(logs)
	if count != 2 || strings.Contains(string(data), c.Code) {
		t.Fatal("reveal audit count or secret redaction failed")
	}
	if _, err = f.s.RevealCard(0, c.ID); !errors.Is(err, contract.ErrInvalid) {
		t.Fatalf("zero admin accepted: %v", err)
	}
	if _, err = f.s.RevealCard(93, 9999); !errors.Is(err, contract.ErrNotFound) {
		t.Fatalf("missing card: %v", err)
	}
}

func TestManualCardVoidBeforeRedemptionIsIdempotent(t *testing.T) {
	f := setup(t)
	setCapacity(t, f, 10)
	c := manualCard(t, f, 7)
	assertCapacity(t, f, 3)
	for range 2 {
		view, err := f.s.VoidCard(91, c.ID)
		if err != nil || view.Status != "disabled" || view.VoidedUses != 7 || view.AvailableUses != 0 || view.CanVoid {
			t.Fatalf("void=%+v err=%v", view, err)
		}
		assertCapacity(t, f, 10)
	}
	f.s = f.service()
	if _, err := f.s.Redeem(context.Background(), 7, c.Code); err == nil {
		t.Fatal("voided card redeemed after service restart")
	}
	logs, _, _ := f.store.ListLogs(contract.ListFilter{PageSize: 100})
	count := 0
	for _, l := range logs {
		if l.Kind == "card_voided" {
			count++
			if l.AdminID != 91 || l.CardID != c.ID || l.UserID != 0 || l.Uses != 7 {
				t.Fatalf("void audit=%+v", l)
			}
		}
	}
	if count != 1 {
		t.Fatalf("duplicate void audit: %d", count)
	}
}

func TestVoidRedeemedCardKeepsChargedHistoryAndOtherGrants(t *testing.T) {
	f := setup(t)
	setCapacity(t, f, 20)
	c := manualCard(t, f, 10)
	if _, err := f.s.Redeem(context.Background(), 7, c.Code); err != nil {
		t.Fatal(err)
	}
	receiveOne(t, f, 7, "charge-one-1")
	receiveOne(t, f, 7, "charge-two-2")
	other := manualCard(t, f, 3)
	if _, err := f.s.Redeem(context.Background(), 7, other.Code); err != nil {
		t.Fatal(err)
	}
	view, err := f.s.VoidCard(92, c.ID)
	if err != nil || view.VoidedUses != 8 || view.ChargedUses != 2 || view.RefundedUses != 0 {
		t.Fatalf("void=%+v err=%v", view, err)
	}
	assertCapacity(t, f, 15)
	g, _ := f.store.GrantBySource(fmt.Sprintf("card:%d", c.ID), false)
	g2, _ := f.store.GrantBySource(fmt.Sprintf("card:%d", other.ID), false)
	if !g.Revoked || g.ChargedUses != 2 || g.Uses != 10 || g.RefundedUses != 0 || g2.Revoked || g2.Uses != 3 {
		t.Fatalf("grant corruption: first=%+v other=%+v", g, g2)
	}
	me, err := f.s.Me(7)
	if err != nil || me.AvailableUses != 3 || me.ChargedUses != 2 || me.TotalUses != 5 || me.RefundedUses != 0 {
		t.Fatalf("historical accounting disappeared: %+v %v", me, err)
	}
	// Re-initialize the capacity ledger to exercise legacy bootstrap recovery.
	if err = f.db.Delete(&domain.Allocation{}, "reference = ?", fmt.Sprintf("card:%d", c.ID)).Error; err != nil {
		t.Fatal(err)
	}
	pool, _ := f.store.Capacity(false)
	pool.Initialized = false
	if err = f.store.SaveCapacity(pool); err != nil {
		t.Fatal(err)
	}
	f.p.me = func(context.Context) (*contract.ProviderAccount, error) { return capacityProviderResult(18), nil }
	if _, err = f.s.SyncCapacity(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertCapacity(t, f, 15)
	a, _ := f.store.Allocation(fmt.Sprintf("card:%d", c.ID), false)
	if a.State != "committed" || a.ReturnedUses != 8 || a.Uses != 10 {
		t.Fatalf("rebuild manufactured charged capacity: %+v", a)
	}
}

func TestVoidFullyRedeemedButUnusedCardPreventsFutureStarts(t *testing.T) {
	f := setup(t)
	c := manualCard(t, f, 3)
	if _, err := f.s.Redeem(context.Background(), 7, c.Code); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.VoidCard(91, c.ID); err != nil {
		t.Fatal(err)
	}
	f.s = f.service()
	if _, err := f.s.Start(context.Background(), 7, "after-void-start"); !errors.Is(err, contract.ErrNoUses) {
		t.Fatalf("voided credits remained spendable: %v", err)
	}
	if f.p.creates.Load() != 0 {
		t.Fatal("void caused a provider request")
	}
}

func TestPurchasedCardsCannotBeVoidedBeforeOrAfterRedemption(t *testing.T) {
	for _, redeemed := range []bool{false, true} {
		t.Run(fmt.Sprint(redeemed), func(t *testing.T) {
			f := setup(t)
			f.order(t, 42, 7, 5, "card")
			d, err := f.s.DeliverPaidOrder(context.Background(), 42)
			if err != nil {
				t.Fatal(err)
			}
			cards, _ := f.store.CardsByOrder(42, false)
			if redeemed {
				if _, err = f.s.Redeem(context.Background(), 7, d.Codes[0]); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = f.s.VoidCard(91, cards[0].ID); !errors.Is(err, contract.ErrCardOrder) {
				t.Fatalf("purchased card bypassed aftersales: %v", err)
			}
			v := listedCard(t, f, cards[0].ID)
			if v.CanVoid || v.VoidReason != "order_requires_aftersales" || v.AvailableUses != 5 || v.VoidedUses != 0 {
				t.Fatalf("view=%+v", v)
			}
		})
	}
}

func TestVoidBlocksUnsettledAndFrozenCredits(t *testing.T) {
	for _, mode := range []string{"reserved", "unknown", "charged_without_code", "refund_frozen", "orphan_running_operation"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			c := manualCard(t, f, 5)
			if _, err := f.s.Redeem(context.Background(), 7, c.Code); err != nil {
				t.Fatal(err)
			}
			want, reason := contract.ErrBusy, "sms_pending"
			switch mode {
			case "refund_frozen":
				g, _ := f.store.GrantBySource(fmt.Sprintf("card:%d", c.ID), false)
				g.FrozenUses = 1
				if err := f.store.SaveGrant(g); err != nil {
					t.Fatal(err)
				}
				want, reason = contract.ErrCardFrozen, "refund_pending"
			case "unknown":
				f.p.create = func(context.Context, string) (*contract.ProviderLease, error) {
					return nil, errors.New("simulated transport timeout")
				}
				mustStart(t, f, 7, "unknown-request")
			case "charged_without_code":
				f.p.create = func(_ context.Context, key string) (*contract.ProviderLease, error) {
					v := waiting(key)
					v.QuotaCharged = ptr(true)
					return v, nil
				}
				mustStart(t, f, 7, "charged-pending")
			case "orphan_running_operation":
				g, _ := f.store.GrantBySource(fmt.Sprintf("card:%d", c.ID), false)
				if err := f.store.CreateLease(&domain.Lease{ID: "inconsistent-final", GrantID: g.ID, UserID: 7, RequestKey: "bad-final", AccountingState: "released"}); err != nil {
					t.Fatal(err)
				}
				if err := f.store.CreateOperation(&domain.Operation{ID: "still-running", LeaseID: "inconsistent-final", RequestKey: "bad-op", ProviderKey: "bad-provider-op", State: "running", Uncertain: true}); err != nil {
					t.Fatal(err)
				}
			default:
				mustStart(t, f, 7, "reserved-request")
			}
			if _, err := f.s.VoidCard(91, c.ID); !errors.Is(err, want) {
				t.Fatalf("void err=%v want=%v", err, want)
			}
			v := listedCard(t, f, c.ID)
			if v.CanVoid || v.VoidReason != reason || v.Status != "redeemed" || v.VoidedUses != 0 {
				t.Fatalf("view=%+v", v)
			}
		})
	}
}

func TestVoidCardAfterStopReturnsAllUnusedExactlyOnce(t *testing.T) {
	f := setup(t)
	setCapacity(t, f, 5)
	c := manualCard(t, f, 5)
	if _, err := f.s.Redeem(context.Background(), 7, c.Code); err != nil {
		t.Fatal(err)
	}
	l := mustStart(t, f, 7, "stop-before-void")
	f.p.get = func(_ context.Context, id string) (*contract.ProviderLease, error) {
		return &contract.ProviderLease{JobID: id, Status: "cancelled", QuotaCharged: ptr(false), SettlementFinal: true, CanChange: ptr(false), CanRelease: ptr(false), LeaseGeneration: ptr(int64(1)), ExecutionGeneration: ptr(int64(1))}, nil
	}
	f.now = f.now.Add(time.Minute)
	if _, err := f.s.Refresh(context.Background(), 7, l.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.VoidCard(91, c.ID); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	if _, err := f.s.Refresh(context.Background(), 7, l.ID); err != nil {
		t.Fatal(err)
	}
	a, _ := f.store.Allocation(fmt.Sprintf("card:%d", c.ID), false)
	if a.ReturnedUses != 5 {
		t.Fatalf("late poll changed returned credits: %+v", a)
	}
}

func TestZeroRemainingAndInconsistentAllocationDoNotVoid(t *testing.T) {
	for _, mode := range []string{"fully_used", "allocation_mismatch", "missing_grant", "card_frozen"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			c := manualCard(t, f, 1)
			want := contract.ErrConflict
			switch mode {
			case "fully_used":
				if _, err := f.s.Redeem(context.Background(), 7, c.Code); err != nil {
					t.Fatal(err)
				}
				receiveOne(t, f, 7, "only-use-is-spent")
				want = contract.ErrCardNoUnused
			case "allocation_mismatch":
				a, _ := f.store.Allocation(fmt.Sprintf("card:%d", c.ID), false)
				a.ReturnedUses = 1
				if err := f.store.SaveAllocation(a); err != nil {
					t.Fatal(err)
				}
			case "missing_grant", "card_frozen":
				row, _ := f.store.Card(c.ID, false)
				if mode == "missing_grant" {
					row.Status, row.RedeemedUserID = "redeemed", 7
				} else {
					row.FrozenUses = 1
					want = contract.ErrCardFrozen
				}
				if err := f.store.SaveCard(row); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := f.s.VoidCard(91, c.ID); !errors.Is(err, want) {
				t.Fatalf("err=%v want=%v", err, want)
			}
		})
	}
}

func TestConcurrentVoidRedemptionAndStartNeverSpendReturnedCredits(t *testing.T) {
	for _, action := range []string{"redeem", "start", "void"} {
		t.Run(action, func(t *testing.T) {
			f := setup(t)
			setCapacity(t, f, 1)
			c := manualCard(t, f, 1)
			if action == "start" {
				if _, err := f.s.Redeem(context.Background(), 7, c.Code); err != nil {
					t.Fatal(err)
				}
			}
			var wg sync.WaitGroup
			begin := make(chan struct{})
			errs := make(chan error, 2)
			wg.Add(2)
			go func() { defer wg.Done(); <-begin; _, err := f.s.VoidCard(91, c.ID); errs <- err }()
			go func() {
				defer wg.Done()
				<-begin
				var err error
				switch action {
				case "redeem":
					_, err = f.s.Redeem(context.Background(), 7, c.Code)
				case "start":
					_, err = f.s.Start(context.Background(), 7, "concurrent-start")
				case "void":
					_, err = f.s.VoidCard(92, c.ID)
				}
				errs <- err
			}()
			close(begin)
			wg.Wait()
			close(errs)
			for err := range errs {
				if err != nil && !errors.Is(err, contract.ErrInvalid) && !errors.Is(err, contract.ErrBusy) && !errors.Is(err, contract.ErrNoUses) {
					t.Fatal(err)
				}
			}
			a, _ := f.store.Allocation(fmt.Sprintf("card:%d", c.ID), false)
			v := listedCard(t, f, c.ID)
			if v.VoidedUses+v.ChargedUses+v.ReservedUses+v.AvailableUses != 1 || a.ReturnedUses != v.VoidedUses {
				t.Fatalf("credits spent and returned twice: view=%+v allocation=%+v", v, a)
			}
			if action != "start" && (v.Status != "disabled" || v.VoidedUses != 1) {
				t.Fatalf("void race did not finish: %+v", v)
			}
		})
	}
}

type auditFailureStore struct{ contract.Store }

func (s auditFailureStore) WithinTransaction(fn func(contract.Store) error) error {
	return s.Store.WithinTransaction(func(tx contract.Store) error { return fn(auditFailureStore{tx}) })
}
func (s auditFailureStore) CreateLog(*domain.Log) error {
	return errors.New("simulated audit write failure")
}

func TestAdminActionsFailClosedWhenAuditCannotPersist(t *testing.T) {
	f := setup(t)
	c := manualCard(t, f, 3)
	bad := NewService(Options{Store: auditFailureStore{f.store}, AppSecretKey: "test-only-encryption-key"})
	if code, err := bad.RevealCard(91, c.ID); err == nil || code != "" {
		t.Fatal("reveal disclosed without audit")
	}
	if _, err := bad.VoidCard(91, c.ID); err == nil {
		t.Fatal("void accepted without audit")
	}
	v := listedCard(t, f, c.ID)
	a, _ := f.store.Allocation(fmt.Sprintf("card:%d", c.ID), false)
	if v.Status != "active" || v.VoidedUses != 0 || v.AvailableUses != 3 || a.ReturnedUses != 0 {
		t.Fatalf("failed audit partially mutated data: %+v %+v", v, a)
	}
}

func TestExistingCardSchemaUpgradePreservesEncryptedCodesAndHistory(t *testing.T) {
	f := setup(t)
	setCapacity(t, f, 10)
	c := manualCard(t, f, 5)
	if _, err := f.s.Redeem(context.Background(), 7, c.Code); err != nil {
		t.Fatal(err)
	}
	receiveOne(t, f, 7, "legacy-charged-use")
	before, _ := f.store.Card(c.ID, false)
	for _, column := range []struct {
		model any
		field string
	}{{&domain.Card{}, "VoidedUses"}, {&domain.Log{}, "AdminID"}, {&domain.Log{}, "CardID"}} {
		if err := f.db.Migrator().DropColumn(column.model, column.field); err != nil {
			t.Fatal(err)
		}
		if f.db.Migrator().HasColumn(column.model, column.field) {
			t.Fatal("old-schema fixture still has new field")
		}
	}
	if err := f.db.AutoMigrate(domain.MigrationModels()...); err != nil {
		t.Fatal(err)
	}
	after, err := f.store.Card(c.ID, false)
	if err != nil || after.VoidedUses != 0 || after.CodeEncrypted != before.CodeEncrypted || after.CodeHash != before.CodeHash || after.Status != "redeemed" {
		t.Fatal("upgrade corrupted historical card", err)
	}
	logs, _, _ := f.store.ListLogs(contract.ListFilter{PageSize: 100})
	for _, log := range logs {
		if log.AdminID != 0 || log.CardID != 0 {
			t.Fatal("new audit columns lack zero default")
		}
	}
	if code, err := f.s.RevealCard(93, c.ID); err != nil || code != c.Code {
		t.Fatal("legacy code no longer decrypts", err)
	}
	view, err := f.s.VoidCard(93, c.ID)
	if err != nil || view.VoidedUses != 4 || view.ChargedUses != 1 {
		t.Fatalf("legacy void=%+v %v", view, err)
	}
	assertCapacity(t, f, 9)
}

func TestRefundRevocationRetainsZeroAvailabilityWithHistoricalCharges(t *testing.T) {
	f := setup(t)
	f.order(t, 72, 7, 5, "direct")
	if _, err := f.s.DeliverPaidOrder(context.Background(), 72); err != nil {
		t.Fatal(err)
	}
	receiveOne(t, f, 7, "refund-spent-use")
	hold, err := f.s.FreezeRefund(context.Background(), contract.RefundFreezeInput{RequestKey: "refund-four-unused", OrderID: 72, UserID: 7, Uses: 4})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.ApproveRefund(context.Background(), hold.RequestKey); err != nil {
		t.Fatal(err)
	}
	me, err := f.s.Me(7)
	if err != nil || me.AvailableUses != 0 || me.ChargedUses != 1 || me.ReservedUses != 0 {
		t.Fatalf("refund accounting regressed: %+v %v", me, err)
	}
}
