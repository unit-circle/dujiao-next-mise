package application_test

import (
	"errors"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	. "github.com/dujiao-next/internal/modules/fulfillment/application"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	fulfillmentstore "github.com/dujiao-next/internal/modules/fulfillment/infrastructure/gormstore"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	orderstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

func TestSystemDeliveryRecordsNoAdministratorAndCannotBeRepeated(t *testing.T) {
	db := setupFulfillmentServiceTestDB(t)
	order := &orderdomain.Order{OrderNo: "SYSTEM-DELIVERY", UserID: 1, Status: constants.OrderStatusPaid, Currency: "CNY"}
	if err := db.Create(order).Error; err != nil {
		t.Fatal(err)
	}
	svc := New(Options{OrderStore: orderstore.New(db, "test-guest-credential-secret-with-32-bytes"), FulfillmentStore: fulfillmentstore.New(db)})
	deliveredAt := time.Now().Add(-time.Minute)
	input := CreateSystemInput{OrderID: order.ID, DeliveryData: jsonmap.JSON{"note": "领取接码权益"}, DeliveredAt: &deliveredAt}
	created, err := svc.CreateSystem(input)
	if err != nil {
		t.Fatal(err)
	}
	if created.DeliveredBy != nil || created.Type != constants.FulfillmentTypeAuto || created.Payload == "" {
		t.Fatalf("unexpected generated delivery: %+v", created)
	}
	var persisted fulfillmentdomain.Fulfillment
	if err := db.First(&persisted, created.ID).Error; err != nil {
		t.Fatal(err)
	}
	if persisted.DeliveredBy != nil || persisted.DeliveredAt == nil || !persisted.DeliveredAt.Equal(deliveredAt) {
		t.Fatalf("system identity or delivery date not preserved: %+v", persisted)
	}
	var after orderdomain.Order
	if err := db.First(&after, order.ID).Error; err != nil {
		t.Fatal(err)
	}
	if after.Status != constants.OrderStatusDelivered {
		t.Fatalf("order status = %s", after.Status)
	}
	if _, err := svc.CreateSystem(input); !errors.Is(err, ErrOrderStatusInvalid) {
		t.Fatalf("duplicate delivered order accepted: %v", err)
	}
	// 即使有人把订单改回待交付，已有交付记录也不允许重复创建。
	if err := db.Model(&after).Update("status", constants.OrderStatusPaid).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateSystem(input); !errors.Is(err, ErrFulfillmentExists) {
		t.Fatalf("duplicate fulfillment accepted: %v", err)
	}
	var count int64
	if err := db.Model(&fulfillmentdomain.Fulfillment{}).Where("order_id = ?", order.ID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("fulfillment count = %d, err = %v", count, err)
	}
}

func TestManualDeliveryStillRequiresAdministrator(t *testing.T) {
	svc := New(Options{})
	if _, err := svc.CreateManual(CreateManualInput{OrderID: 1, Payload: "content"}); !errors.Is(err, ErrFulfillmentInvalid) {
		t.Fatalf("manual delivery without admin accepted: %v", err)
	}
	for _, input := range []CreateSystemInput{{Payload: "content"}, {OrderID: 1}} {
		if _, err := svc.CreateSystem(input); !errors.Is(err, ErrFulfillmentInvalid) {
			t.Fatalf("invalid system delivery accepted: %v", err)
		}
	}
}
