package recharge

import (
	"github.com/dujiao-next/internal/shared/jsonmap"
	"testing"
)

func validConfig() jsonmap.JSON {
	return jsonmap.JSON{"card_base_url": "https://cards.example.test/api/v1/external", "card_api_key": "test-key", "card_issue_operation_type": "ISSUE", "offers": []any{map[string]any{"sku": "merchant-plus-ph-code", "title": "Plus PH", "plan_type": "plus", "country": "PH", "card_product_id": "11111111-1111-4111-8111-111111111111", "initial_amount": "20.00", "cost_cny": "150.00", "enabled": true}}}
}
func TestConfigValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(jsonmap.JSON)
	}{
		{"unknown secret", func(c jsonmap.JSON) { c["card_secret"] = "leak" }},
		{"unknown nested secret", func(c jsonmap.JSON) { c["offers"].([]any)[0].(map[string]any)["cvv"] = "123" }},
		{"missing operation type", func(c jsonmap.JSON) { delete(c, "card_issue_operation_type") }},
		{"unsupported upgrade", func(c jsonmap.JSON) {
			c["offers"].([]any)[0].(map[string]any)["plan_type"] = "grok_ultra_forever"
		}},
		{"float amount", func(c jsonmap.JSON) { c["offers"].([]any)[0].(map[string]any)["cost_cny"] = 150.0 }},
		{"fractional minor amount", func(c jsonmap.JSON) { c["offers"].([]any)[0].(map[string]any)["cost_cny"] = "150.001" }},
		{"zero amount", func(c jsonmap.JSON) { c["offers"].([]any)[0].(map[string]any)["initial_amount"] = "0.00" }},
		{"invalid country", func(c jsonmap.JSON) { c["offers"].([]any)[0].(map[string]any)["country"] = "" }},
		{"unsafe url", func(c jsonmap.JSON) { c["card_base_url"] = "http://cards.example.test" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := validConfig()
			tc.change(c)
			if ValidateConfig(c) == nil {
				t.Fatal("accepted invalid config")
			}
		})
	}
	c, e := Parse(validConfig())
	if e != nil {
		t.Fatal(e)
	}
	for _, sku := range []string{"merchant-plus-ph-code", "merchant-plus-ph-direct"} {
		if _, ok := c.Find(sku); !ok {
			t.Fatalf("missing %s", sku)
		}
	}
	c.Offers[0].Enabled = false
	if _, ok := c.Find("merchant-plus-ph-direct"); ok {
		t.Fatal("disabled offer sold")
	}
	empty, e := Parse(nil)
	if e != nil || len(empty.Offers) != 0 {
		t.Fatal("empty config should remain unsaleable", e)
	}
	if _, ok := empty.Find("merchant-plus-ph-direct"); ok {
		t.Fatal("empty config sold")
	}
}
