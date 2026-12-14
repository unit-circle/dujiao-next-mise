package paymentcallback_test

import (
	"crypto/md5"
	"fmt"
	"testing"

	"github.com/dujiao-next/internal/constants"
	ordergormstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	paymentapp "github.com/dujiao-next/internal/modules/payment/application"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	epayadapter "github.com/dujiao-next/internal/modules/payment/infrastructure/gateway/adapters/epay"
	paymentprovider "github.com/dujiao-next/internal/modules/payment/infrastructure/gateway/provider"
	paymentgormstore "github.com/dujiao-next/internal/modules/payment/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

func TestVerifiedAlipayTradeNoRequiresSignedSuccessfulEpayCallback(t *testing.T) {
	f := newManualConfirmFixture(t, constants.OrderStatusPendingPayment, 1)
	f.seedAvailableSecrets(t, 1)
	ch := &paymentdomain.PaymentChannel{ID: f.payment.ChannelID, ProviderType: constants.PaymentProviderEpay, ChannelType: constants.PaymentChannelTypeAlipay,
		ConfigJSON: jsonmap.JSON{"merchant_id": "1001", "merchant_key": t.Name(), "epay_version": "v1"}}
	f.payment.ChannelType = ch.ChannelType
	f.payment.GatewayOrderNo = "merchant-reference"
	f.payment.Status = constants.PaymentStatusPending
	f.payment.ProviderPayload = jsonmap.JSON{"channel_order_no": "202612132200000000000"}
	if err := f.db.Save(f.payment).Error; err != nil {
		t.Fatal(err)
	}
	registry := paymentprovider.NewRegistry()
	registry.Register(constants.PaymentProviderEpay, "", epayadapter.NewEpayAdapter())
	svc := paymentapp.NewPaymentService(paymentapp.PaymentServiceOptions{
		OrderStore: ordergormstore.New(f.db, t.Name()), PaymentStore: paymentgormstore.New(f.db, t.Name()), PaymentProviderRegistry: registry,
	})
	read := func() *paymentdomain.Payment {
		t.Helper()
		p, err := svc.GetPayment(f.payment.ID)
		if err != nil || p == nil {
			t.Fatalf("read payment: %v", err)
		}
		return p
	}
	const ref = "202612132200000000001"
	form := map[string][]string{
		"pid": {"1001"}, "type": {"alipay"}, "channel_order_no": {ref}, "out_trade_no": {f.payment.GatewayOrderNo}, "trade_no": {"platform-reference"},
		"money": {"50.00"}, "trade_status": {"TRADE_SUCCESS"}, "sign": {"invalid"},
	}
	sign := func() {
		content := fmt.Sprintf("channel_order_no=%s&money=50.00&out_trade_no=merchant-reference&pid=1001&trade_no=platform-reference&trade_status=TRADE_SUCCESS&type=alipay", form["channel_order_no"][0])
		form["sign"] = []string{fmt.Sprintf("%x", md5.Sum([]byte(content+t.Name())))}
	}
	if _, err := svc.HandleSyncCallback(ch, form, nil); err == nil || read().AlipayTradeNo != "" {
		t.Fatal("unsigned callback must not populate Alipay reference")
	}
	sign()
	if _, err := svc.HandleSyncCallback(ch, form, nil); err != nil {
		t.Fatal(err)
	}
	got := read()
	if got.Status != constants.PaymentStatusSuccess || got.AlipayTradeNo != ref || got.ProviderRef != "platform-reference" || got.GatewayOrderNo != "merchant-reference" {
		t.Fatalf("payment identity mismatch: %s %s %s %s", got.Status, got.AlipayTradeNo, got.ProviderRef, got.GatewayOrderNo)
	}
	form["channel_order_no"] = []string{"202612132200000000002"}
	sign()
	if _, err := svc.HandleSyncCallback(ch, form, nil); err != nil || read().AlipayTradeNo != ref {
		t.Fatalf("a later callback changed the original reference: %v", err)
	}
}

func TestManualConfirmCannotPromoteRawChannelOrderNo(t *testing.T) {
	f := newManualConfirmFixture(t, constants.OrderStatusPendingPayment, 1)
	f.seedAvailableSecrets(t, 1)
	f.payment.ChannelType = constants.PaymentChannelTypeAlipay
	f.payment.ProviderPayload = jsonmap.JSON{"channel_order_no": "202612132200000000000"}
	if err := f.db.Save(f.payment).Error; err != nil {
		t.Fatal(err)
	}
	p, err := f.confirm()
	if err != nil || p == nil || p.AlipayTradeNo != "" {
		t.Fatalf("manual confirmation must not set Alipay reference: %v", err)
	}
}
