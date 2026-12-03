package misequote

import "testing"

func TestCurrencyAndDeployedUpgradeSurcharges(t *testing.T) {
	for _, tc := range []struct{ sku, rate, want string }{
		{"chatgpt-upgrade-plus-direct", "6.68", "76.80"},
		{"chatgpt-upgrade-pro-100-direct", "6.68", "106.80"},
		{"chatgpt-upgrade-pro-200-direct", "6.68", "116.80"},
		{"chatgpt-upgrade-pro-500-direct", "6.68", "196.80"},
		// Historical snapshots must not be repriced with the new fixed rate.
		{"chatgpt-upgrade-pro-100-direct", "7", "110.00"},
		{"chatgpt-upgrade-pro-200-direct", "7", "120.00"},
		{"chatgpt-upgrade-pro-500-direct", "7", "200.00"},
	} {
		q := Quote{SKU: tc.sku, Currency: "USD", Total: "1000", CNYRate: tc.rate}
		price, ok, err := q.UpgradePrice()
		if err != nil || !ok || price.StringFixed(2) != tc.want {
			t.Fatalf("wrong upgrade price: %s %v", price, err)
		}
	}
	for _, q := range []Quote{{Currency: "USD", Total: "1000"}, {Currency: "CNY", Total: "-1"}, {Currency: "CNY", Total: "1.25"}, {Currency: "EUR", Total: "1000"}} {
		if _, err := q.CostCNY(); err == nil {
			t.Fatal("invalid monetary value accepted")
		}
	}
	b := Binding{Quote: Quote{ConnectionID: 3, ID: "quote"}}
	if b.ChildOrderNo() != b.OrderNo()+"-01" {
		t.Fatal("child reference differs from order service numbering")
	}
}

func TestUpgradeSKUAllowsOnlySupportedPlans(t *testing.T) {
	for _, tc := range []struct{ tier, sku string }{
		{"plus", "chatgpt-upgrade-plus-direct"},
		{"100", "chatgpt-upgrade-pro-100-direct"},
		{"200", "chatgpt-upgrade-pro-200-direct"},
		{"500", "chatgpt-upgrade-pro-500-direct"},
	} {
		if sku, ok := UpgradeSKU(tc.tier); !ok || sku != tc.sku {
			t.Fatalf("wrong supplier SKU for %q: %q, supported=%v", tc.tier, sku, ok)
		}
	}
	for _, tier := range []string{"", "Plus", "pro-100", "../plus", "1000"} {
		if _, ok := UpgradeSKU(tier); ok {
			t.Fatalf("unsupported plan %q accepted", tier)
		}
	}
}
