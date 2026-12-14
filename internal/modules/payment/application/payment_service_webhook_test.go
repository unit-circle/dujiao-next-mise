package application

import (
	"errors"
	"testing"

	"github.com/dujiao-next/internal/constants"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

func TestSupportsBlindWebhookCandidateMatching(t *testing.T) {
	cases := []struct {
		channelType string
		want        bool
	}{
		{constants.PaymentChannelTypeWechat, true},
		{constants.PaymentChannelTypeStripe, true},
		{constants.PaymentChannelTypePaypal, false},
		{constants.PaymentChannelTypeAlipay, false},
		{"", false},
		{"  WECHAT  ", true},
	}
	for _, tc := range cases {
		if got := supportsBlindWebhookCandidateMatching(tc.channelType); got != tc.want {
			t.Fatalf("channelType=%q: got %v, want %v", tc.channelType, got, tc.want)
		}
	}
}

// TestHandleWechatWebhookFallbackNoCandidate 验证 channel_id 为 0 且没有任何 active wechat
// channel 时,wechat webhook 返回 ErrPaymentChannelNotFound(而非 ErrPaymentInvalid);
// 这是相对 67bbc47 重构后回归行为(硬性拒绝 channel_id==0)的关键修复。
func TestHandleWechatWebhookFallbackNoCandidate(t *testing.T) {
	svc, _ := setupPaymentServiceWalletTest(t)

	_, _, err := svc.HandleWechatWebhook(WebhookCallbackInput{
		ChannelID: 0,
		Body:      []byte(`{"resource":{}}`),
		Headers:   map[string]string{},
	})
	if !errors.Is(err, ErrPaymentChannelNotFound) {
		t.Fatalf("expected ErrPaymentChannelNotFound for empty wechat candidate list, got: %v", err)
	}
}

// TestHandlePaypalWebhookRequiresChannelID 验证 paypal webhook 必须带 channel_id,
// 不具备盲匹配能力;channel_id==0 直接走 ErrPaymentInvalid。
func TestHandlePaypalWebhookRequiresChannelID(t *testing.T) {
	svc, _ := setupPaymentServiceWalletTest(t)

	_, _, err := svc.HandlePaypalWebhook(WebhookCallbackInput{
		ChannelID: 0,
		Body:      []byte(`{}`),
		Headers:   map[string]string{},
	})
	if !errors.Is(err, ErrPaymentInvalid) {
		t.Fatalf("expected ErrPaymentInvalid for paypal without channel_id, got: %v", err)
	}
}

func TestVerifiedAlipayReference(t *testing.T) {
	const ref = "202612132200000000001"
	const other = "202612132200000000002"
	channel := &paymentdomain.PaymentChannel{ID: 10, ProviderType: constants.PaymentProviderEpay, ChannelType: constants.PaymentChannelTypeAlipay}
	p := &paymentdomain.Payment{ChannelID: 10, ProviderType: channel.ProviderType, ChannelType: channel.ChannelType, GatewayOrderNo: "merchant", Amount: money.FromDecimal(decimal.NewFromInt(50)), Currency: "CNY"}
	r := &paymentcontract.GatewayCallbackResult{Status: constants.PaymentStatusSuccess, Amount: p.Amount, Currency: "CNY", OrderNo: p.GatewayOrderNo, ProviderRef: "platform"}
	form := map[string][]string{"out_trade_no": {p.GatewayOrderNo}, "trade_no": {r.ProviderRef}, "type": {"alipay"}}
	check := func(want string) {
		t.Helper()
		if got := verifiedAlipayReference(channel, p, r, form); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	check("")
	form["api_trade_no"] = []string{ref}
	check(ref)
	form["channel_order_no"] = []string{other}
	check("")
	form["channel_order_no"] = []string{ref, ref}
	check("")
	form["channel_order_no"] = []string{ref}
	check(ref)
	delete(form, "api_trade_no")
	form["type"] = []string{"wxpay"}
	check("")
	form["type"] = []string{"alipay"}
	r.Status = constants.PaymentStatusPending
	check("")
	r.Status = constants.PaymentStatusSuccess
	p.ChannelID = 11
	check("")
	p.ChannelID = 10
	form["channel_order_no"] = []string{"invalid-channel-id"}
	check("")
	channel.ProviderType = constants.PaymentProviderOfficial
	p.ProviderType = channel.ProviderType
	r.ProviderRef = ref
	form["trade_no"] = []string{ref}
	check(ref)
}
