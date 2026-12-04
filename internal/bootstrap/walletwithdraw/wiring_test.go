package walletwithdrawbootstrap

import (
	"context"
	"fmt"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"testing"
	"time"
)

func TestFundingOrdersUseTransactionAndImmutablePayer(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:withdraw-wiring-%d?mode=memory&cache=shared", time.Now().UnixNano())), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sql, _ := db.DB()
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { sql.Close() })
	for _, query := range []string{
		"CREATE TABLE orders (id integer primary key, parent_id integer, user_id integer, account_team_id integer default 0,total_amount decimal, wallet_paid_amount decimal, online_paid_amount decimal, paid_at datetime, deleted_at datetime)",
		"CREATE TABLE account_team_orders (order_id integer primary key,payer_owner_id integer)",
		"INSERT INTO orders(id,user_id,account_team_id,total_amount,wallet_paid_amount,online_paid_amount) VALUES (1,10,0,30,30,0),(2,11,9,20,20,0),(3,12,8,10,10,0),(5,10,8,10,10,0)",
		"INSERT INTO orders(id,parent_id,user_id,account_team_id,total_amount,wallet_paid_amount,online_paid_amount) VALUES (4,2,11,9,20,20,0)",
		"INSERT INTO account_team_orders(order_id,payer_owner_id) VALUES (2,10),(3,12),(5,12)",
	} {
		if e := db.Exec(query).Error; e != nil {
			t.Fatal(e)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if e := tx.Exec("UPDATE orders SET wallet_paid_amount=19 WHERE id=2").Error; e != nil {
			return e
		}
		got, e := fundingOrders(tx, 10)
		if e != nil {
			return e
		}
		if len(got) != 3 || got[1].ID != 1 || got[2].WalletPaidAmount.String() != "19.00" || got[4].ID != 4 {
			t.Fatalf("wrong owner funding snapshots: %+v", got)
		}
		actor, e := fundingOrders(tx, 11)
		if e != nil {
			return e
		}
		if len(actor) != 0 {
			t.Fatal("member must not inherit owner's refund provenance")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
