package upstream

import (
	"github.com/dujiao-next/internal/shared/recharge"
	"testing"
)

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
