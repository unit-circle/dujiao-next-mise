package gormstore

import (
	"fmt"
	"testing"
	"time"

	ordercontract "github.com/dujiao-next/internal/modules/order/contract"

	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"

	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
	userstore "github.com/dujiao-next/internal/modules/identity/user/infrastructure/gormstore"

	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"

	externalidentitydomain "github.com/dujiao-next/internal/modules/identity/externalidentity/domain"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupAdminSearchRepositoryTest(t *testing.T) (*userstore.Store, *Store, *gorm.DB) {
	t.Helper()
	dsn := fmt.Sprintf("file:admin_search_repo_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := db.AutoMigrate(&userdomain.User{}, &externalidentitydomain.Identity{}, &orderdomain.Order{}, &orderdomain.OrderItem{}, &fulfillmentdomain.Fulfillment{}); err != nil {
		t.Fatalf("auto migrate failed: %v", err)
	}
	return userstore.New(db), New(db, "test-guest-credential-secret-with-32-bytes"), db
}

func TestUserRepositoryListSupportsOAuthKeyword(t *testing.T) {
	userRepo, _, db := setupAdminSearchRepositoryTest(t)

	user1 := userdomain.User{Email: "telegram_6059928735@login.local", PasswordHash: "hash", DisplayName: "TG Buyer", Status: "active"}
	user2 := userdomain.User{Email: "normal@example.com", PasswordHash: "hash", DisplayName: "Normal User", Status: "active"}
	if err := db.Create(&user1).Error; err != nil {
		t.Fatalf("create user1 failed: %v", err)
	}
	if err := db.Create(&user2).Error; err != nil {
		t.Fatalf("create user2 failed: %v", err)
	}
	if err := db.Create(&externalidentitydomain.Identity{
		UserID:         user1.ID,
		Provider:       "telegram",
		ProviderUserID: "6059928735",
		Username:       "tg_demo_user",
	}).Error; err != nil {
		t.Fatalf("create oauth identity failed: %v", err)
	}

	users, total, err := userRepo.List(usercontract.ListFilter{Page: 1, PageSize: 20, Keyword: "tg_demo_user"})
	if err != nil {
		t.Fatalf("list by username failed: %v", err)
	}
	if total != 1 || len(users) != 1 || users[0].ID != user1.ID {
		t.Fatalf("unexpected result by username: total=%d users=%+v", total, users)
	}

	users, total, err = userRepo.List(usercontract.ListFilter{Page: 1, PageSize: 20, Keyword: "6059928735"})
	if err != nil {
		t.Fatalf("list by provider user id failed: %v", err)
	}
	if total != 1 || len(users) != 1 || users[0].ID != user1.ID {
		t.Fatalf("unexpected result by provider user id: total=%d users=%+v", total, users)
	}

	users, total, err = userRepo.List(usercontract.ListFilter{Page: 1, PageSize: 20, UserID: user2.ID})
	if err != nil {
		t.Fatalf("list by user id failed: %v", err)
	}
	if total != 1 || len(users) != 1 || users[0].ID != user2.ID {
		t.Fatalf("unexpected result by user id: total=%d users=%+v", total, users)
	}
}

func TestAdminReferencesRespectPermissionsAndFilters(t *testing.T) {
	_, repo, db := setupAdminSearchRepositoryTest(t)
	root := orderdomain.Order{OrderNo: "DJROOT", Currency: "CNY", Status: "paid"}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	child := orderdomain.Order{OrderNo: "DJROOT-01", ParentID: &root.ID, Currency: "CNY", Status: "paid", DirectClosureStatus: "pending"}
	if err := db.Create(&child).Error; err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"CREATE TABLE payments (order_id INTEGER, gateway_order_no TEXT, provider_ref TEXT, alipay_trade_no TEXT, deleted_at DATETIME)",
		"CREATE TABLE procurement_orders (local_order_id INTEGER, upstream_order_no TEXT, deleted_at DATETIME)",
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec("INSERT INTO payments VALUES (?, 'merchant1', 'retry', '', NULL), (?, 'merchant2', 'retry', '202612132200000000001', NULL), (?, 'removed', '', '', CURRENT_TIMESTAMP)", root.ID, root.ID, root.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO procurement_orders VALUES (?, 'upstream1', NULL), (?, 'old', CURRENT_TIMESTAMP)", child.ID, child.ID).Error; err != nil {
		t.Fatal(err)
	}
	check := func(ref string, pay, proc bool, status string, want int) {
		t.Helper()
		rows, total, err := repo.ListAdmin(ordercontract.ListFilter{
			OrderNo: ref, IncludePaymentRefs: pay, IncludeUpstreamRefs: proc, Status: status, Page: 1, PageSize: 10,
		})
		if err != nil || total != int64(want) || len(rows) != want || (want == 1 && (rows[0].ID != root.ID || rows[0].DirectClosure() == nil)) {
			t.Fatalf("ref=%q pay=%t proc=%t status=%q total=%d rows=%d err=%v", ref, pay, proc, status, total, len(rows), err)
		}
	}
	for _, ref := range []string{"merchant1", "merchant2", "retry", "202612132200000000001"} {
		check(ref, true, false, "paid", 1)
		check(ref, false, true, "paid", 0)
		check(ref, true, true, "refunded", 0)
	}
	check("upstream1", false, true, "paid", 1)
	check("upstream1", true, false, "paid", 0)
	for _, ref := range []string{"removed", "old", "upstream", "%", "_", "20261213"} {
		check(ref, true, true, "", 0)
	}
}

func TestOrderRepositoryListAdminResolvesExactChildOrderNo(t *testing.T) {
	_, repo, db := setupAdminSearchRepositoryTest(t)
	parent := orderdomain.Order{OrderNo: "DJ-LOCAL", Currency: "CNY", Status: "paid"}
	if err := db.Create(&parent).Error; err != nil {
		t.Fatal(err)
	}
	child := orderdomain.Order{OrderNo: "DJ-LEAF-01", ParentID: &parent.ID, Currency: "CNY", Status: "paid"}
	if err := db.Create(&child).Error; err != nil {
		t.Fatal(err)
	}
	check := func(number, status string, want int) {
		t.Helper()
		rows, total, err := repo.ListAdmin(ordercontract.ListFilter{OrderNo: number, Status: status, Page: 1, PageSize: 20})
		if err != nil || total != int64(want) || len(rows) != want || (want == 1 && rows[0].ID != parent.ID) {
			t.Fatalf("number=%q status=%q rows=%d total=%d err=%v", number, status, len(rows), total, err)
		}
	}
	check(parent.OrderNo, "", 1)
	check(" "+child.OrderNo+" ", "paid", 1)
	check(child.OrderNo, "refunded", 0)
	check("DJ-LEAF", "", 0)
	if err := db.Model(&child).Update("deleted_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	check(child.OrderNo, "", 0)
}

func TestOrderRepositoryListAdminSupportsUserKeyword(t *testing.T) {
	_, orderRepo, db := setupAdminSearchRepositoryTest(t)

	user := userdomain.User{Email: "telegram_6059928735@login.local", PasswordHash: "hash", DisplayName: "TG Buyer", Status: "active"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user failed: %v", err)
	}
	if err := db.Create(&externalidentitydomain.Identity{
		UserID:         user.ID,
		Provider:       "telegram",
		ProviderUserID: "6059928735",
		Username:       "tg_demo_user",
	}).Error; err != nil {
		t.Fatalf("create oauth identity failed: %v", err)
	}

	order := orderdomain.Order{
		OrderNo:   "DJ-ORDER-TG-001",
		UserID:    user.ID,
		Status:    "paid",
		Currency:  "USD",
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatalf("create order failed: %v", err)
	}

	rows, total, err := orderRepo.ListAdmin(ordercontract.ListFilter{Page: 1, PageSize: 20, UserKeyword: "tg_demo_user"})
	if err != nil {
		t.Fatalf("list orders by oauth username failed: %v", err)
	}
	if total != 1 || len(rows) != 1 || rows[0].ID != order.ID {
		t.Fatalf("unexpected result by oauth username: total=%d rows=%+v", total, rows)
	}

	rows, total, err = orderRepo.ListAdmin(ordercontract.ListFilter{Page: 1, PageSize: 20, UserKeyword: "6059928735"})
	if err != nil {
		t.Fatalf("list orders by provider user id failed: %v", err)
	}
	if total != 1 || len(rows) != 1 || rows[0].ID != order.ID {
		t.Fatalf("unexpected result by provider user id: total=%d rows=%+v", total, rows)
	}
}
