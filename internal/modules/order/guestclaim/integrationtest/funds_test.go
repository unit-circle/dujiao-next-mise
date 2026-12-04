package guestclaimtest

import (
	"context"
	"errors"
	"testing"
	"time"

	app "github.com/dujiao-next/internal/modules/order/guestclaim/application"
	model "github.com/dujiao-next/internal/modules/order/guestclaim/domain"
	store "github.com/dujiao-next/internal/modules/order/guestclaim/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

func TestClaimFundsAndOwnershipCommitTogether(t *testing.T) {
	for _, fail := range []bool{true, false} {
		t.Run(map[bool]string{true: "credit rollback", false: "credit and consume"}[fail], func(t *testing.T) {
			db, _, m := setup(t)
			seed(t, db)
			if err := db.Exec("CREATE TABLE claim_funds(user_id INTEGER, amount TEXT)").Error; err != nil {
				t.Fatal(err)
			}
			amount := money.FromDecimal(decimal.NewFromInt(19))
			calls := 0
			funds := store.Funds{
				Pending: func(_ context.Context, handle *gorm.DB, scope app.Scope, email string) (money.Amount, error) {
					if scope.UserID != 7 || scope.TenantID != 0 || email != "buyer@example.test" {
						t.Fatal("wrong summary scope")
					}
					return amount, nil
				},
				Claim: func(_ context.Context, tx *gorm.DB, scope app.Scope, email string, roots []uint, _ time.Time) (money.Amount, error) {
					calls++
					if len(roots) != 1 || roots[0] != 1 || scope.UserID != 7 || email != "buyer@example.test" {
						t.Fatal("wrong claim scope")
					}
					var owned int64
					if err := tx.Table("orders").Where("id IN ? AND user_id = 7", []uint{1, 2}).Count(&owned).Error; err != nil || owned != 2 {
						t.Fatalf("ownership must already be visible in transaction: %d %v", owned, err)
					}
					if err := tx.Exec("INSERT INTO claim_funds(user_id,amount) VALUES(?,?)", scope.UserID, amount.String()).Error; err != nil {
						return money.Amount{}, err
					}
					if fail {
						return money.Amount{}, errors.New("simulated credit failure")
					}
					return amount, nil
				},
			}
			svc := app.New(store.New(db, funds), profile{}, m, nil)
			ctx := context.Background()
			scope := app.Scope{UserID: 7}
			summary, err := svc.Summary(ctx, scope)
			if err != nil || !summary.GuestWalletSupported || summary.ClaimableBalance.String() != "19.00" {
				t.Fatal(summary, err)
			}
			if err := svc.Send(ctx, scope, "buyer@example.test", "en-US"); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Claim(ctx, app.Scope{UserID: 8}, "buyer@example.test", m.code); err == nil || calls != 0 {
				t.Fatal("unverified caller reached funds")
			}
			result, err := svc.Claim(ctx, scope, "buyer@example.test", m.code)
			var entries, owned int64
			db.Table("claim_funds").Count(&entries)
			db.Table("orders").Where("user_id = 7").Count(&owned)
			var proof model.Challenge
			db.First(&proof)
			if fail {
				if err == nil || entries != 0 || owned != 0 || proof.ConsumedAt != nil {
					t.Fatalf("partial commit: %v %d %d %+v", err, entries, owned, proof)
				}
			} else {
				if err != nil || entries != 1 || owned != 2 || proof.ConsumedAt == nil || result.TransferredAmount.String() != "19.00" || result.Currency != "CNY" {
					t.Fatal(result, err, entries, owned)
				}
				if _, err := svc.Claim(ctx, scope, "buyer@example.test", m.code); err == nil || calls != 1 {
					t.Fatal("proof replay credited twice")
				}
			}
		})
	}
}
