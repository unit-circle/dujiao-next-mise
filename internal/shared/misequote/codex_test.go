package misequote

import "testing"

func TestCodexCreditsBoundsAndCanonicalFixedDenominations(t *testing.T) {
	for _, value := range []string{"250", "750", "1250", "250000", " 750 "} {
		if _, err := ParseCodexCredits(value); err != nil {
			t.Fatalf("valid credits %q rejected: %v", value, err)
		}
	}
	for _, value := range []string{"", "0", "249", "251", "250001", "250250", "-250", "+250", "250.0", "2.5e2", "25000000000000", "２５０"} {
		if _, err := ParseCodexCredits(value); err == nil {
			t.Fatalf("invalid credits %q accepted", value)
		}
	}
	for _, credits := range []int{250, 500, 1000, 2000, 2500} {
		code, ok := CodexFixedCode(credits)
		if !ok || CodexFixedCredits(code) != credits || ValidateCodexSelection(CodexCustomSKU, credits) {
			t.Fatalf("fixed denomination %d could bypass its existing retail", credits)
		}
	}
	for _, tc := range []struct {
		sku     string
		credits int
		valid   bool
	}{
		{CodexCustomSKU, 750, true},
		{CodexCustomSKU, 250000, true},
		{CodexCustomSKU, 0, false},
		{CodexCustomSKU, 251, false},
		{"codex-credits-500-direct", 500, true},
		{"codex-credits-500-direct", 750, false},
		{"chatgpt-plus-us-direct", 750, false},
		{"chatgpt-plus-us-direct", 0, true},
		{"codex-credits-500-direct", 0, true},
	} {
		if got := ValidateCodexSelection(tc.sku, tc.credits); got != tc.valid {
			t.Fatalf("selection %q/%d: %v", tc.sku, tc.credits, got)
		}
	}
}

func TestCustomCodexWholeOrderCNYConversionAndFifteenYuanAddon(t *testing.T) {
	for _, tc := range []struct {
		total, want string
		credits     int
	}{{"3100", "222.08", 750}, {"1034", "84.07", 750}, {"1033", "84.00", 1250}, {"1", "15.07", 250000}} {
		q := Quote{SKU: CodexCustomSKU, CodexCredits: tc.credits, CodexPricing: NewCodexPricing(), Currency: "USD", Total: tc.total, CNYRate: "6.68"}
		price, custom, err := q.CodexCustomPrice()
		if err != nil || !custom || price.StringFixed(2) != tc.want {
			t.Fatalf("whole-order conversion wrong: %s %v", price, err)
		}
	}
	for _, mutate := range []func(*Quote){
		func(q *Quote) { q.CodexPricing = nil },
		func(q *Quote) { q.CodexPricing.AddonCNY = "0.00" },
		func(q *Quote) { q.CodexPricing.Version = 2 },
		func(q *Quote) { q.CodexPricing.CNYRate = "7" },
		func(q *Quote) { q.CNYRate = "7" },
		func(q *Quote) { q.Currency = "CNY" },
		func(q *Quote) { q.CodexCredits = 250 },
	} {
		q := Quote{SKU: CodexCustomSKU, CodexCredits: 750, CodexPricing: NewCodexPricing(), Currency: "USD", Total: "3100", CNYRate: "6.68"}
		mutate(&q)
		if _, custom, err := q.CodexCustomPrice(); !custom || err == nil {
			t.Fatalf("invalid custom pricing accepted: %+v", q)
		}
	}
	q := Quote{SKU: "codex-credits-250-direct", Currency: "USD", Total: "1034", CNYRate: "6.68"}
	if _, custom, err := q.CodexCustomPrice(); custom || err != nil {
		t.Fatal("fixed price treated as custom")
	}
}
