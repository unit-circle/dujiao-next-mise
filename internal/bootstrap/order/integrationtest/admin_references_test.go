package orderwiring_test

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	orderhttp "github.com/dujiao-next/internal/modules/order/transport/http"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/gin-gonic/gin"
)

type referenceFixture struct {
	orderhttp.OrderQuery
	filter             orderhttp.OrderListFilter
	canPay, canProcure bool
	err                error
}

func (f *referenceFixture) EnforceAdmin(id uint, resource, verb string) (bool, error) {
	return id == 7 && verb == "GET" && (resource == "/admin/payments" && f.canPay || resource == "/admin/procurement-orders" && f.canProcure), f.err
}

func (f *referenceFixture) ListOrdersForAdmin(filter orderhttp.OrderListFilter) ([]orderdomain.Order, int64, error) {
	f.filter = filter
	o, _ := f.GetOrderForAdmin(12)
	return []orderdomain.Order{*o}, 1, nil
}

func (*referenceFixture) GetOrderForAdmin(id uint) (*orderdomain.Order, error) {
	return &orderdomain.Order{ID: id, OrderNo: "ROOT", Children: []orderdomain.Order{
		{ID: 13, OrderNo: "CHILD", DirectClosureStatus: "review"},
	}}, nil
}

func (*referenceFixture) RefundReversesCost() bool { return false }

func (*referenceFixture) ListByOrderID(uint) ([]paymentdomain.Payment, error) {
	return []paymentdomain.Payment{
		{ID: 1, GatewayOrderNo: "merchant-first", ProviderRef: "platform-first", ProviderPayload: jsonmap.JSON{"a": "private-payload"}, PayURL: "private-pay", QRCode: "private-qr"},
		{ID: 2, GatewayOrderNo: "merchant-second", ProviderRef: "platform-second", AlipayTradeNo: "202612132200000000001"},
	}, nil
}

func TestAdminReferencePermissionsAndDirectClosure(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		super, token         bool
		canPay, canProcure   bool
		err                  error
		wantPay, wantProcure bool
	}{
		{name: "no other role"},
		{name: "super", super: true, wantPay: true, wantProcure: true},
		{name: "payment only", canPay: true, wantPay: true},
		{name: "procurement only", canProcure: true, wantProcure: true},
		{name: "api token", token: true, canPay: true, canProcure: true},
		{name: "policy unavailable", canPay: true, canProcure: true, err: errors.New("unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &referenceFixture{canPay: tc.canPay, canProcure: tc.canProcure, err: tc.err}
			h := orderhttp.NewAdminHandler(f, struct{ orderhttp.UserDirectory }{}, struct{ orderhttp.CouponLookup }{},
				struct{ orderhttp.PromotionLookup }{}, f, struct {
					orderhttp.PaymentChannelDirectory
				}{}, f, f)
			for _, detail := range []bool{false, true} {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest("GET", "/admin/orders?order_no=merchant-first", nil)
				c.Set("admin_id", uint(7))
				c.Set("admin_is_super", tc.super)
				if tc.token {
					c.Set("admin_api_token_id", uint(3))
				}
				if detail {
					c.Params = gin.Params{{Key: "id", Value: "12"}}
					h.AdminGetOrder(c)
				} else {
					h.AdminListOrders(c)
					if f.filter.OrderNo != "merchant-first" || f.filter.IncludePaymentRefs != tc.wantPay || f.filter.IncludeUpstreamRefs != tc.wantProcure {
						t.Fatalf("wrong search scope %+v", f.filter)
					}
				}
				body := w.Body.String()
				if strings.Contains(body, "private-") || strings.Count(body, "direct_closure") != 2 || !strings.Contains(body, "CHILD") {
					t.Fatalf("invalid response %s", body)
				}
				for _, ref := range []string{"merchant-first", "merchant-second", "platform-first", "platform-second", "202612132200000000001"} {
					if strings.Contains(body, ref) != (tc.wantPay && detail) {
						t.Fatalf("reference access error on %s", ref)
					}
				}
			}
		})
	}
}
