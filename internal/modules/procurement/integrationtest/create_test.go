package procurement_test

import (
	siteconnectiondomain "github.com/dujiao-next/internal/modules/siteconnection/domain"
	"github.com/shopspring/decimal"
	"testing"

	mappingdomain "github.com/dujiao-next/internal/modules/catalog/mapping/domain"

	"github.com/dujiao-next/internal/constants"
)

// ── CreateForOrder tests ──

func TestCreateForOrder_SkipsNonUpstreamItems(t *testing.T) {
	db := setupProcurementTestDB(t)

	order := createProcTestOrder(t, db, "PROC-SKIP-001", constants.OrderStatusPaid, constants.FulfillmentTypeAuto)

	connSvc := newTestSiteConnectionService(db, "test-key", t.TempDir())
	svc := newTestProcurementService(db, connSvc)

	if err := svc.CreateForOrder(order.ID); err != nil {
		t.Fatalf("CreateForOrder: %v", err)
	}

	// 验证没有创建采购单
	var count int64
	db.Model(&ProcurementOrder{}).Count(&count)
	if count != 0 {
		t.Errorf("expected no procurement orders for auto fulfillment, got %d", count)
	}
}

func TestCreateForOrder_IdempotentSkipsDuplicate(t *testing.T) {
	db := setupProcurementTestDB(t)

	order := createProcTestOrder(t, db, "PROC-DUP-001", constants.OrderStatusPaid, constants.FulfillmentTypeUpstream)
	pm := &mappingdomain.Mapping{ConnectionID: 1, LocalProductID: 1, UpstreamProductID: 101, IsActive: true}
	db.Create(pm)
	if err := db.Create(&siteconnectiondomain.Connection{ID: 1, Protocol: "misebako", MiseCNYRate: decimal.RequireFromString("6.68")}).Error; err != nil {
		t.Fatal(err)
	}

	connSvc := newTestSiteConnectionService(db, "test-key", t.TempDir())
	svc := newTestProcurementService(db, connSvc)

	// 第一次创建成功
	if err := svc.CreateForOrder(order.ID); err != nil {
		t.Fatalf("first CreateForOrder: %v", err)
	}

	// 第二次应该返回 ErrExists
	err := svc.CreateForOrder(order.ID)
	if err != ErrExists {
		t.Errorf("expected ErrExists on duplicate, got: %v", err)
	}
}

func TestCreateProcurementFreezesCostFX(t *testing.T) {
	db := setupProcurementTestDB(t)
	order := createProcTestOrder(t, db, "MISE-FX", constants.OrderStatusPaid, constants.FulfillmentTypeUpstream)
	if err := db.Create(&mappingdomain.Mapping{ConnectionID: 1, LocalProductID: 1, UpstreamProductID: 101, IsActive: true}).Error; err != nil {
		t.Fatal(err)
	}
	conn := &siteconnectiondomain.Connection{ID: 1, Protocol: "misebako", MiseCNYRate: decimal.RequireFromString("6.68"), ExchangeRate: decimal.NewFromInt(1)}
	if err := db.Create(conn).Error; err != nil {
		t.Fatal(err)
	}
	svc := newTestProcurementService(db, newTestSiteConnectionService(db, "test-key", t.TempDir()))
	if err := svc.CreateForOrder(order.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(conn).Update("mise_cny_rate", 9).Error; err != nil {
		t.Fatal(err)
	}
	var saved ProcurementOrder
	if err := db.Where("local_order_id = ?", order.ID).First(&saved).Error; err != nil {
		t.Fatal(err)
	}
	if saved.UpstreamExchangeRate.String() != "6.68" {
		t.Fatalf("snapshot %s", saved.UpstreamExchangeRate.String())
	}
	if err := svc.CreateForOrder(order.ID); err != ErrExists {
		t.Fatalf("retry %v", err)
	}
	if err := db.First(&saved, saved.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.UpstreamExchangeRate.String() != "6.68" {
		t.Fatal("retry repriced the snapshot")
	}
}
