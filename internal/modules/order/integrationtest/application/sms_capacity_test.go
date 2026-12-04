package application_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	carddomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	smsapp "github.com/dujiao-next/internal/modules/smsreceive/application"
	smscontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsdomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	smsstore "github.com/dujiao-next/internal/modules/smsreceive/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

type smsTestProvider struct{ smscontract.Provider }

func (smsTestProvider) Me(context.Context) (*smscontract.ProviderAccount, error) {
	n, z := 10, 0
	return &smscontract.ProviderAccount{AvailableUses: &n, RemainingUses: &n, ReservedUses: &z}, nil
}

func TestSMSOrderCapacityReserveCancelExpireAndRecoveryAreAtomic(t *testing.T) {
	for _, uses := range []any{3, "3"} {
		t.Run(fmt.Sprintf("%T", uses), func(t *testing.T) {
			testSMSOrderCapacityLifecycle(t, uses)
		})
	}
}

func testSMSOrderCapacityLifecycle(t *testing.T, uses any) {
	f := newOrderResellerSnapshotFixture(t)
	sql, _ := f.db.DB()
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { sql.Close() })
	models := append(smsdomain.MigrationModels(), &carddomain.Secret{})
	if e := f.db.AutoMigrate(models...); e != nil {
		t.Fatal(e)
	}
	if e := f.db.Model(&f.sku).Update("spec_values_json", jsonmap.JSON{"sms_receive_uses": uses, "sms_receive_mode": "direct"}).Error; e != nil {
		t.Fatal(e)
	}
	s := smsapp.NewService(smsapp.Options{Store: smsstore.New(f.db), AppSecretKey: "fixture", ProviderFactory: func(string) smscontract.Provider { return smsTestProvider{} }})
	if _, e := s.UpdateSettings(smscontract.SettingsInput{Enabled: true, APIKey: "fixture", CostPerUse: "1"}); e != nil {
		t.Fatal(e)
	}
	if _, e := s.SaveOffer(smsdomain.Offer{ProductID: f.product.ID, SKUID: f.sku.ID, Uses: 3, Mode: "direct", Enabled: true}); e != nil {
		t.Fatal(e)
	}
	if _, e := s.SyncCapacity(context.Background()); e != nil {
		t.Fatal(e)
	}
	input := orderapp.CreateOrderInput{UserID: f.buyer.ID, Items: []orderapp.CreateOrderItem{{ProductID: f.product.ID, SKUID: f.sku.ID, Quantity: 3}}}
	o, e := f.svc.CreateOrder(input)
	if e != nil {
		t.Fatal(e)
	}
	v, _ := s.Capacity()
	if v.AvailableUses != 1 || v.HeldUses != 9 {
		t.Fatalf("created capacity %+v", v)
	}
	if _, e = f.svc.CreateOrder(input); !errors.Is(e, smscontract.ErrCapacity) {
		t.Fatalf("second order bypassed capacity: %v", e)
	}
	if _, e = f.svc.CancelOrder(o.ID, f.buyer.ID); e != nil {
		t.Fatal(e)
	}
	v, _ = s.Capacity()
	if v.AvailableUses != 10 {
		t.Fatalf("cancel capacity %+v", v)
	}
	second, e := f.svc.CreateOrder(input)
	if e != nil {
		t.Fatal(e)
	}
	repo := orderstore.New(f.db, "fixture")
	cancelled, e := repo.GetByID(o.ID)
	if e != nil {
		t.Fatal(e)
	}
	e = repo.WithinTransaction(func(tx ordercontract.Transaction) error {
		return orderapp.ReopenCanceledOrderInTx(tx, cancelled, time.Now())
	})
	if !errors.Is(e, smscontract.ErrCapacity) {
		t.Fatalf("reopened without capacity: %v", e)
	}
	still, e := repo.GetByID(o.ID)
	if e != nil || still.Status != "canceled" {
		t.Fatalf("failed reopen changed order %+v %v", still, e)
	}
	past := time.Now().Add(-time.Minute)
	if e = f.db.Model(second).Update("expires_at", past).Error; e != nil {
		t.Fatal(e)
	}
	if _, e = f.svc.CancelExpiredOrder(second.ID); e != nil {
		t.Fatal(e)
	}
	v, _ = s.Capacity()
	if v.AvailableUses != 10 {
		t.Fatalf("expire capacity %+v", v)
	}
	if e = repo.WithinTransaction(func(tx ordercontract.Transaction) error {
		if e := orderapp.ReopenCanceledOrderInTx(tx, still, time.Now()); e != nil {
			return e
		}
		return orderapp.CommitSMSCapacity(tx, still)
	}); e != nil {
		t.Fatal(e)
	}
	v, _ = s.Capacity()
	if v.AvailableUses != 1 || v.HeldUses != 0 || v.CommittedUses != 9 {
		t.Fatalf("recovery capacity %+v", v)
	}
	var actual productdomain.ProductSKU
	if e = f.db.First(&actual, f.sku.ID).Error; e != nil {
		t.Fatal(e)
	}
	if actual.ManualStockTotal != f.sku.ManualStockTotal || actual.ManualStockLocked != f.sku.ManualStockLocked || actual.ManualStockSold != f.sku.ManualStockSold || actual.PriceAmount.String() != f.sku.PriceAmount.String() {
		t.Fatal("capacity path changed catalog stock or price")
	}
}
