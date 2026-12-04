package guestclaimtest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	app "github.com/dujiao-next/internal/modules/order/guestclaim/application"
	model "github.com/dujiao-next/internal/modules/order/guestclaim/domain"
	store "github.com/dujiao-next/internal/modules/order/guestclaim/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/mailbrand"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type profile struct{}

func (profile) Email(context.Context, uint) (string, bool, error) {
	return "buyer@example.test", true, nil
}

type mailbox struct {
	code string
	err  error
}

func (m *mailbox) SendVerifyCode(_ string, code, _, _ string, _ mailbrand.Brand) error {
	m.code = code
	return m.err
}
func setup(t *testing.T) (*gorm.DB, *app.Service, *mailbox) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:guest-claim-%d?mode=memory&cache=shared", time.Now().UnixNano())), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.Challenge{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE orders(id INTEGER PRIMARY KEY, parent_id INTEGER, user_id INTEGER NOT NULL DEFAULT 0, guest_email TEXT, guest_password TEXT, reseller_id INTEGER, deleted_at DATETIME, updated_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	m := &mailbox{}
	return db, app.New(store.New(db), profile{}, m, nil), m
}
func seed(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, sql := range []string{
		`INSERT INTO orders(id,guest_email,guest_password) VALUES(1,'buyer@example.test','secret')`,
		`INSERT INTO orders(id,parent_id,guest_email,guest_password) VALUES(2,1,'buyer@example.test','secret')`,
		`INSERT INTO orders(id,reseller_id,guest_email,guest_password) VALUES(3,9,'buyer@example.test','secret')`,
		`INSERT INTO orders(id,guest_email,guest_password) VALUES(4,'other@example.test','secret')`,
		`INSERT INTO orders(id,user_id,guest_email,guest_password) VALUES(5,88,'buyer@example.test','secret')`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
}
func TestClaimMovesRootAndChildrenOnlyInVerifiedTenant(t *testing.T) {
	db, svc, m := setup(t)
	seed(t, db)
	ctx := context.Background()
	scope := app.Scope{UserID: 7}
	summary, err := svc.Summary(ctx, scope)
	if err != nil || summary.ClaimableOrders != 1 {
		t.Fatalf("summary %+v %v", summary, err)
	}
	if err := svc.Send(ctx, scope, " Buyer@example.test ", "zh-CN"); err != nil {
		t.Fatal(err)
	}
	var challenge model.Challenge
	db.First(&challenge)
	if challenge.Digest == m.code || len(challenge.Digest) != 64 {
		t.Fatal("code must only be stored as salted digest")
	}
	if _, err := svc.Claim(ctx, app.Scope{UserID: 8}, "buyer@example.test", m.code); !errors.Is(err, app.ErrInvalid) {
		t.Fatal("other account used proof", err)
	}
	if _, err := svc.Claim(ctx, app.Scope{UserID: 7, TenantID: 9}, "buyer@example.test", m.code); !errors.Is(err, app.ErrInvalid) {
		t.Fatal("other storefront used proof", err)
	}
	result, err := svc.Claim(ctx, scope, "buyer@example.test", m.code)
	if err != nil || result.ClaimedOrders != 1 {
		t.Fatal(result, err)
	}
	var rows []struct {
		ID, UserID    uint
		GuestPassword string
	}
	db.Table("orders").Order("id").Find(&rows)
	if len(rows) != 5 || rows[0].UserID != 7 || rows[1].UserID != 7 || rows[0].GuestPassword != "" || rows[1].GuestPassword != "" || rows[2].UserID != 0 || rows[3].UserID != 0 || rows[4].UserID != 88 {
		t.Fatalf("ownership crossed boundary %+v", rows)
	}
	if _, err := svc.Claim(ctx, scope, "buyer@example.test", m.code); !errors.Is(err, app.ErrInvalid) {
		t.Fatal("proof replayed", err)
	}
}
func TestWrongCodeAttemptsPersistAndExpiryFailsClosed(t *testing.T) {
	db, svc, m := setup(t)
	scope := app.Scope{UserID: 7}
	ctx := context.Background()
	if err := svc.Send(ctx, scope, "buyer@example.test", "en-US"); err != nil {
		t.Fatal(err)
	}
	wrong := "000000"
	if m.code == wrong {
		wrong = "111111"
	}
	for i := 0; i < 5; i++ {
		if _, err := svc.Claim(ctx, scope, "buyer@example.test", wrong); !errors.Is(err, app.ErrInvalid) {
			t.Fatal(err)
		}
	}
	if _, err := svc.Claim(ctx, scope, "buyer@example.test", m.code); !errors.Is(err, app.ErrInvalid) {
		t.Fatal("exhausted proof accepted", err)
	}
	db.Model(&model.Challenge{}).Where("user_id = ?", 7).Updates(map[string]any{"attempts": 0, "expires_at": time.Now().Add(-time.Second)})
	if _, err := svc.Claim(ctx, scope, "buyer@example.test", m.code); !errors.Is(err, app.ErrInvalid) {
		t.Fatal("expired proof accepted", err)
	}
}
func TestConcurrentClaimsAndSendCooldown(t *testing.T) {
	db, svc, m := setup(t)
	seed(t, db)
	scope := app.Scope{UserID: 7}
	ctx := context.Background()
	if err := svc.Send(ctx, scope, "buyer@example.test", "zh-CN"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Send(ctx, app.Scope{UserID: 8}, "buyer@example.test", "zh-CN"); !errors.Is(err, app.ErrFrequent) {
		t.Fatal("mailbox cooldown was bypassed", err)
	}
	var success atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.Claim(ctx, scope, "buyer@example.test", m.code); err == nil {
				success.Add(1)
			}
		}()
	}
	wg.Wait()
	if success.Load() != 1 {
		t.Fatalf("single proof consumed %d times", success.Load())
	}
}
func TestFailedDeliveryCannotLeaveUsableProof(t *testing.T) {
	_, svc, m := setup(t)
	scope := app.Scope{UserID: 7}
	ctx := context.Background()
	m.err = errors.New("delivery failed")
	if err := svc.Send(ctx, scope, "buyer@example.test", "zh-CN"); err == nil {
		t.Fatal("delivery error hidden")
	}
	if _, err := svc.Claim(ctx, scope, "buyer@example.test", m.code); !errors.Is(err, app.ErrInvalid) {
		t.Fatal("undelivered proof accepted", err)
	}
	m.err = nil
	if err := svc.Send(ctx, scope, "buyer@example.test", "zh-CN"); err != nil {
		t.Fatal("failed mail blocked retry", err)
	}
}
