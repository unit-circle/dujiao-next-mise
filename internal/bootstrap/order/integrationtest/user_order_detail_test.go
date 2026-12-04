package orderwiring_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/app/container"
	orderwiring "github.com/dujiao-next/internal/bootstrap/order"
	"github.com/dujiao-next/internal/constants"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	orderstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	orderhttp "github.com/dujiao-next/internal/modules/order/transport/http"
	orderpresenter "github.com/dujiao-next/internal/modules/order/transport/presenter"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Use the production composition adapter, routes, service and GORM queries:
// a stubbed query port would conceal the parent_id IS NULL regression.
func TestUserOrderDetailParentAndChildHTTP(t *testing.T) {
	previousMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(previousMode) })
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:order_detail_%d?mode=memory&cache=shared", time.Now().UnixNano())), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err = db.AutoMigrate(&orderdomain.Order{}, &orderdomain.OrderItem{}, &fulfillmentdomain.Fulfillment{}); err != nil {
		t.Fatal(err)
	}
	store := orderstore.New(db, "order-detail-test-only")
	handler := orderwiring.New(&container.Container{
		OrderStore: store,
		OrderService: orderapp.NewOrderService(orderapp.OrderServiceOptions{
			OrderStore: store,
		}),
	}).User
	const ownerID uint = 17
	main := reseller.MainTenantContext("main.example.test")
	shop := reseller.ResellerTenantContext("shop.example.test", 31, 41, "shop.example.test")
	otherShop := reseller.ResellerTenantContext("other.example.test", 32, 42, "other.example.test")

	createFamily := func(prefix string, tenant reseller.TenantContext, childAmount, siblingAmount int64) (orderdomain.Order, orderdomain.Order) {
		t.Helper()
		now := time.Now().UTC()
		amount := func(v int64) money.Amount { return money.FromDecimal(decimal.NewFromInt(v)) }
		parent := orderdomain.Order{
			OrderNo: prefix + "-parent", UserID: ownerID, ResellerID: tenant.ResellerID,
			Status: constants.OrderStatusDelivered, Currency: "CNY", PaidAt: &now,
			OriginalAmount: amount(childAmount + siblingAmount), TotalAmount: amount(childAmount + siblingAmount),
		}
		if err := store.Create(&parent, nil); err != nil {
			t.Fatal(err)
		}
		var first orderdomain.Order
		for index, value := range []int64{childAmount, siblingAmount} {
			child := orderdomain.Order{
				OrderNo: fmt.Sprintf("%s-child-%d", prefix, index), ParentID: &parent.ID,
				UserID: ownerID, ResellerID: tenant.ResellerID, Status: constants.OrderStatusDelivered,
				Currency: "CNY", PaidAt: &now, OriginalAmount: amount(value), TotalAmount: amount(value),
			}
			item := orderdomain.OrderItem{
				ProductID: uint(index + 1), TitleJSON: jsonmap.JSON{"zh-CN": child.OrderNo},
				Quantity: 1, UnitPrice: amount(value), TotalPrice: amount(value),
				CostPrice: amount(7), FulfillmentType: constants.FulfillmentTypeUpstream,
			}
			if err := store.Create(&child, []orderdomain.OrderItem{item}); err != nil {
				t.Fatal(err)
			}
			fulfillment := fulfillmentdomain.Fulfillment{
				OrderID: child.ID, Type: constants.FulfillmentTypeUpstream,
				Status: constants.OrderStatusDelivered, Payload: "delivery-" + child.OrderNo,
				LogisticsJSON: jsonmap.JSON{"message": "completed-" + child.OrderNo}, DeliveredAt: &now,
			}
			if err := db.Create(&fulfillment).Error; err != nil {
				t.Fatal(err)
			}
			if index == 0 {
				first = child
			}
		}
		return parent, first
	}
	mainParent, mainChild := createFamily("main", main, 120, 10)
	shopParent, shopChild := createFamily("shop", shop, 200, 40)

	request := func(t *testing.T, userID uint, tenant reseller.TenantContext, orderNo string) (int, orderpresenter.OrderDetail, string) {
		t.Helper()
		router := gin.New()
		router.Use(func(c *gin.Context) {
			// The authentication boundary supplies identity; never take it from order input.
			if userID != 0 {
				c.Set("user_id", userID)
			}
			c.Request = c.Request.WithContext(reseller.WithTenantContext(c.Request.Context(), tenant))
			c.Next()
		})
		orderhttp.RegisterUserReadRoutes(router.Group("/api/v1"), handler)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/orders/"+orderNo, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("HTTP status = %d: %s", recorder.Code, recorder.Body.String())
		}
		var body struct {
			StatusCode int                        `json:"status_code"`
			Data       orderpresenter.OrderDetail `json:"data"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.StatusCode, body.Data, recorder.Body.String()
	}
	assertChild := func(t *testing.T, actual orderpresenter.OrderDetail, expected orderdomain.Order) {
		t.Helper()
		if actual.OrderNo != expected.OrderNo || actual.Status != constants.OrderStatusDelivered || actual.Currency != "CNY" || !actual.TotalAmount.Equal(expected.TotalAmount.Decimal) {
			t.Fatalf("child identity or amount differs: %+v", actual)
		}
		if len(actual.Children) != 0 || len(actual.Items) != 1 || actual.Items[0].Quantity != 1 || !actual.Items[0].TotalPrice.Equal(expected.TotalAmount.Decimal) {
			t.Fatalf("child items differ: %+v", actual.Items)
		}
		f := actual.Fulfillment
		if f == nil || f.Payload != "delivery-"+expected.OrderNo || f.Status != constants.OrderStatusDelivered || f.Type != constants.FulfillmentTypeManual || f.DeliveryData["message"] != "completed-"+expected.OrderNo {
			t.Fatalf("child delivery differs: %+v", f)
		}
	}
	for _, family := range []struct {
		name   string
		tenant reseller.TenantContext
		parent orderdomain.Order
		child  orderdomain.Order
	}{{"main", main, mainParent, mainChild}, {"reseller", shop, shopParent, shopChild}} {
		t.Run(family.name+"/owner_parent", func(t *testing.T) {
			code, detail, body := request(t, ownerID, family.tenant, family.parent.OrderNo)
			if code != 0 || detail.OrderNo != family.parent.OrderNo || !detail.TotalAmount.Equal(family.parent.TotalAmount.Decimal) || len(detail.Children) != 2 {
				t.Fatalf("parent detail failed: %s", body)
			}
			for _, child := range detail.Children {
				if child.OrderNo == family.child.OrderNo {
					assertChild(t, child, family.child)
					return
				}
			}
			t.Fatal("parent omitted expected child")
		})
		t.Run(family.name+"/owner_child", func(t *testing.T) {
			code, detail, body := request(t, ownerID, family.tenant, family.child.OrderNo)
			if code != 0 {
				t.Fatalf("owner child detail rejected: %s", body)
			}
			assertChild(t, detail, family.child)
			if strings.Contains(body, "cost_price") || strings.Contains(body, "delivery-"+family.parent.OrderNo) {
				t.Fatal("child detail exposed private cost or parent delivery")
			}
		})
		for _, order := range []orderdomain.Order{family.parent, family.child} {
			for _, access := range []struct {
				name   string
				userID uint
				tenant reseller.TenantContext
				code   int
			}{{"other_user", ownerID + 1, family.tenant, response.CodeNotFound},
				{"other_tenant", ownerID, otherShop, response.CodeNotFound},
				{"anonymous", 0, family.tenant, response.CodeUnauthorized}} {
				t.Run(order.OrderNo+"/"+access.name, func(t *testing.T) {
					code, detail, body := request(t, access.userID, access.tenant, order.OrderNo)
					if code != access.code || detail.OrderNo != "" || strings.Contains(body, "delivery-") {
						t.Fatalf("order ownership isolation failed: %s", body)
					}
				})
			}
			foreignTenant := shop
			if family.tenant.IsReseller() {
				foreignTenant = main
			}
			t.Run(order.OrderNo+"/main_reseller_boundary", func(t *testing.T) {
				code, _, body := request(t, ownerID, foreignTenant, order.OrderNo)
				if code != response.CodeNotFound || strings.Contains(body, "delivery-") {
					t.Fatalf("main/reseller isolation failed: %s", body)
				}
			})
		}
		t.Run(family.name+"/unknown", func(t *testing.T) {
			code, _, body := request(t, ownerID, family.tenant, "unknown-order")
			if code != response.CodeNotFound {
				t.Fatalf("unknown order not rejected: %s", body)
			}
		})
	}
}
