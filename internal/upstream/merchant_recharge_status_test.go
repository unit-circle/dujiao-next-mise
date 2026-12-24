package upstream

import (
	"github.com/dujiao-next/internal/shared/recharge"
	"testing"

	"github.com/dujiao-next/internal/platform/merchantapi"
)

func TestMerchantRechargeStatusNeedsAttention(t *testing.T) {
	m := &MerchantRechargeAdapter{}
	attention := "needs_attention"
	for _, tc := range []struct {
		name         string
		status       merchantapi.Status
		verification *string
		want         string
	}{
		{"pending", merchantapi.StatusPending, nil, "processing"},
		{"processing", merchantapi.StatusProcessing, nil, "processing"},
		{"verification", merchantapi.StatusPendingVerification, nil, "pending_verification"},
		{"manual verification", merchantapi.StatusPendingVerification, &attention, "attention"},
		{"success", merchantapi.StatusSuccess, nil, "success"},
		{"failure", merchantapi.StatusFailed, nil, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := rechargeOrderState{MerchantOrderNo: "order-1", Status: "pending"}
			err := m.applyMerchantStatus(&s, &merchantapi.Order{OrderNo: "order-1", Status: tc.status, SubscriptionVerificationState: tc.verification})
			if err != nil || s.Status != tc.want {
				t.Fatalf("status=%q error=%v; want %q", s.Status, err, tc.want)
			}
		})
	}
}

func TestMerchantRechargeStatusRejectsOtherOrder(t *testing.T) {
	m := &MerchantRechargeAdapter{}
	s := rechargeOrderState{MerchantOrderNo: "order-1", Status: "processing"}
	if err := m.applyMerchantStatus(&s, &merchantapi.Order{OrderNo: "order-2", Status: merchantapi.StatusSuccess}); err == nil {
		t.Fatal("accepted status for another order")
	}
	if s.Status != "processing" {
		t.Fatal("mismatched response changed state")
	}
}

func TestInitialFundingAmount(t *testing.T) {
	for _, tc := range []struct {
		name, country, plan, base, want string
	}{
		{"PH Plus triples", "PH", "plus", "15.37", "46.11"},
		{"PH Go uses buffer", "PH", "go", "15.37", "17.37"},
		{"US Plus uses buffer", "US", "plus", "15.37", "17.37"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := initialFundingAmount(recharge.Offer{Country: tc.country, PlanType: tc.plan, InitialAmount: tc.base})
			if err != nil || got.StringFixed(2) != tc.want {
				t.Fatalf("got %v, %v; want %s", got, err, tc.want)
			}
		})
	}
}
