package gormstore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/dujiao-next/internal/modules/accountteam/contract"
	team "github.com/dujiao-next/internal/modules/accountteam/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func amount(raw string) money.Amount { return money.FromDecimal(decimal.RequireFromString(raw)) }
func fixture(t *testing.T) (*gorm.DB, *Store, *team.Team, *team.Member) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { sql.Close() })
	if err = db.AutoMigrate(&team.Team{}, &team.Member{}, &team.Purchase{}, &team.AuditEntry{}); err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(`CREATE TABLE orders (id INTEGER PRIMARY KEY, order_no TEXT, user_id INTEGER, account_team_id INTEGER, parent_id INTEGER, reseller_id INTEGER, currency TEXT, status TEXT, total_amount DECIMAL, refunded_amount DECIMAL DEFAULT 0, expires_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Exec("CREATE TABLE users(id INTEGER PRIMARY KEY,status TEXT,deleted_at DATETIME)").Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Exec("INSERT INTO users(id,status) VALUES(1,'active'),(2,'active')").Error; err != nil {
		t.Fatal(err)
	}
	s := New(db)
	now := time.Now()
	owned, err := s.CreateTeam(context.Background(), 1, "Team", now)
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.Invite(context.Background(), contract.InviteInput{OwnerID: 1, UserID: 2, Email: "member@example.test", CanPurchase: true, SpendLimit: amount("100"), Currency: "CNY", InvitationID: "synthetic-invite", Now: now, ExpiresAt: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	return db, s, owned, m
}
func accept(t *testing.T, s *Store) *team.Member {
	t.Helper()
	m, e := s.Accept(context.Background(), 2, "member@example.test", "synthetic-invite", time.Now())
	if e != nil {
		t.Fatal(e)
	}
	return m
}
func reserve(db *gorm.DB, teamID, id uint, value string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if e := tx.Exec("INSERT INTO orders (id,order_no,user_id,account_team_id,currency,status,total_amount,refunded_amount,expires_at) VALUES (?,?,?,?,?,?,?,?,?)", id, fmt.Sprintf("team-%d", id), 2, teamID, "CNY", "pending_payment", value, "0", time.Now().Add(-time.Hour)).Error; e != nil {
			return e
		}
		_, e := New(tx).ReservePurchase(contract.ReserveInput{TeamID: teamID, ActorUserID: 2, OrderID: id, Currency: "CNY", Amount: amount(value), Now: time.Now()})
		return e
	})
}
func TestInvitationIdentityExpiryAndPolicyAudit(t *testing.T) {
	db, s, owned, m := fixture(t)
	ctx := context.Background()
	if _, e := s.Accept(ctx, 3, m.Email, m.InvitationID, time.Now()); !errors.Is(e, contract.ErrForbidden) {
		t.Fatalf("wrong actor accepted: %v", e)
	}
	if _, e := s.Accept(ctx, 2, "other@example.test", m.InvitationID, time.Now()); !errors.Is(e, contract.ErrForbidden) {
		t.Fatalf("wrong email accepted: %v", e)
	}
	if _, e := s.Accept(ctx, 2, m.Email, m.InvitationID, time.Now().Add(2*time.Hour)); !errors.Is(e, contract.ErrInvitationExpired) {
		t.Fatalf("expired accepted: %v", e)
	}
	m = accept(t, s)
	if _, e := s.UpdateMember(ctx, 3, m.ID, contract.MemberPatch{Enabled: true, CanPurchase: true, SpendLimit: amount("100"), Version: m.Version}, time.Now()); !errors.Is(e, contract.ErrForbidden) {
		t.Fatalf("nonowner modified: %v", e)
	}
	if _, e := s.UpdateMember(ctx, 1, m.ID, contract.MemberPatch{Enabled: true, CanPurchase: true, SpendLimit: amount("100"), Version: 0}, time.Now()); !errors.Is(e, contract.ErrConflict) {
		t.Fatalf("stale version allowed: %v", e)
	}
	updated, e := s.UpdateMember(ctx, 1, m.ID, contract.MemberPatch{Enabled: false, SpendLimit: amount("90"), Version: m.Version}, time.Now())
	if e != nil || updated.Status != "disabled" {
		t.Fatalf("disable: %+v %v", updated, e)
	}
	if e = reserve(db, owned.ID, 1, "20"); !errors.Is(e, contract.ErrForbidden) {
		t.Fatalf("disabled purchased: %v", e)
	}
	var count int64
	db.Model(&team.AuditEntry{}).Count(&count)
	if count != 4 {
		t.Fatalf("audit count %d; rejected attempts must not write", count)
	}
	db.Table("orders").Count(&count)
	if count != 0 {
		t.Fatal("failed reservation left order")
	}
}
func TestConcurrentCumulativeReservationsCancelAndRefund(t *testing.T) {
	db, s, owned, _ := fixture(t)
	m := accept(t, s)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, id := range []uint{10, 11} {
		wg.Add(1)
		go func(id uint) { defer wg.Done(); errs <- reserve(db, owned.ID, id, "60") }(id)
	}
	wg.Wait()
	close(errs)
	successes := 0
	for e := range errs {
		if e == nil {
			successes++
		} else if !errors.Is(e, contract.ErrLimitExceeded) {
			t.Fatal(e)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent successes %d", successes)
	}
	var rows []team.Purchase
	db.Find(&rows)
	if len(rows) != 1 {
		t.Fatalf("snapshots %+v", rows)
	}
	used, e := s.usedAmount(m.ID, "CNY")
	if e != nil || !used.Equal(decimal.NewFromInt(60)) {
		t.Fatalf("expired pending must retain quota: %v %v", used, e)
	}
	if e = reserve(db, owned.ID, 12, "41"); !errors.Is(e, contract.ErrLimitExceeded) {
		t.Fatalf("overspend: %v", e)
	}
	db.Table("orders").Where("id = ?", rows[0].OrderID).Updates(map[string]any{"status": "partially_refunded", "refunded_amount": "20"})
	if e = reserve(db, owned.ID, 13, "60"); e != nil {
		t.Fatalf("refund failed to release exact quota: %v", e)
	}
	if e = reserve(db, owned.ID, 14, "0.01"); !errors.Is(e, contract.ErrLimitExceeded) {
		t.Fatalf("extra quota: %v", e)
	}
	db.Table("orders").Where("id = ?", 13).Update("status", "canceled")
	if e = reserve(db, owned.ID, 15, "60"); e != nil {
		t.Fatalf("cancel failed to release quota: %v", e)
	}
	var count int64
	db.Table("orders").Count(&count)
	if count != 3 {
		t.Fatalf("rejected orders were persisted: %d", count)
	}
}
func TestPayerImmutableChildRefundAndFailClosed(t *testing.T) {
	db, s, owned, _ := fixture(t)
	m := accept(t, s)
	if e := reserve(db, owned.ID, 1, "60"); e != nil {
		t.Fatal(e)
	}
	if e := db.Exec("INSERT INTO orders(id,user_id,account_team_id,parent_id,currency,status,total_amount) VALUES(2,2,?,1,'CNY','paid',60)", owned.ID).Error; e != nil {
		t.Fatal(e)
	}
	_, e := s.UpdateMember(context.Background(), 1, m.ID, contract.MemberPatch{Enabled: false, SpendLimit: amount("100"), Version: m.Version}, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	payer, e := s.PayerForOrder(2)
	if e != nil || payer != 1 {
		t.Fatalf("refund must still return owner after disable: %d %v", payer, e)
	}
	e = db.Transaction(func(tx *gorm.DB) error { return New(tx).AuthorizePayment(1, 2) })
	if !errors.Is(e, contract.ErrForbidden) {
		t.Fatalf("disabled payment: %v", e)
	}
	db.Where("order_id = ?", 1).Delete(&team.Purchase{})
	if _, e = s.PayerForOrder(2); !errors.Is(e, contract.ErrConflict) {
		t.Fatalf("missing snapshot must fail closed: %v", e)
	}
}

func TestExpiredInvitationCanBeReissuedAndOldTokenRejected(t *testing.T) {
	_, s, _, m := fixture(t)
	later := time.Now().Add(2 * time.Hour)
	renewed, e := s.Invite(context.Background(), contract.InviteInput{OwnerID: 1, UserID: 2, Email: m.Email, CanPurchase: true, SpendLimit: amount("30"), Currency: "CNY", InvitationID: "new-invite", Now: later, ExpiresAt: later.Add(time.Hour)})
	if e != nil || renewed.ID != m.ID {
		t.Fatalf("renew %+v %v", renewed, e)
	}
	if _, e = s.Accept(context.Background(), 2, m.Email, m.InvitationID, later); !errors.Is(e, contract.ErrForbidden) {
		t.Fatalf("old invitation survived: %v", e)
	}
	if _, e = s.Accept(context.Background(), 2, m.Email, "new-invite", later); e != nil {
		t.Fatal(e)
	}
}
func TestSuspendedOwnerBlocksPurchasesButNotRefundPayer(t *testing.T) {
	db, s, owned, _ := fixture(t)
	accept(t, s)
	if e := reserve(db, owned.ID, 1, "20"); e != nil {
		t.Fatal(e)
	}
	db.Table("users").Where("id = 1").Update("status", "disabled")
	if e := reserve(db, owned.ID, 2, "20"); !errors.Is(e, contract.ErrForbidden) {
		t.Fatalf("suspended owner spent: %v", e)
	}
	if _, e := s.WalletOwner(context.Background(), owned.ID, 2); !errors.Is(e, contract.ErrForbidden) {
		t.Fatalf("suspended owner wallet visible: %v", e)
	}
	if payer, e := s.PayerForOrder(1); e != nil || payer != 1 {
		t.Fatalf("refund payer changed: %d %v", payer, e)
	}
}
