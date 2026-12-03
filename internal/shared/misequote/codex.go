package misequote

import (
	"errors"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
)

// CodexPricing is frozen when the customer requests a quote. Version 1 is the
// approved whole-order rule: convert USD at 6.68, round to cents, add CNY 15.
// Keep old versions immutable when a future pricing rule is introduced.
type CodexPricing struct {
	Version  int    `json:"version"`
	CNYRate  string `json:"cny_rate"`
	AddonCNY string `json:"addon_cny"`
}

func NewCodexPricing() *CodexPricing {
	return &CodexPricing{Version: 1, CNYRate: "6.68", AddonCNY: "15.00"}
}

func (p *CodexPricing) Valid() bool {
	return p != nil && *p == *NewCodexPricing()
}

type CodexSelection struct {
	Credits int           `json:"codex_credits_quantity"`
	Pricing *CodexPricing `json:"pricing"`
}

func (s CodexSelection) Valid() bool {
	return ValidateCodexSelection(CodexCustomSKU, s.Credits) && s.Pricing.Valid()
}

func (q Quote) CodexCustomPrice() (decimal.Decimal, bool, error) {
	if q.SKU != CodexCustomSKU {
		return decimal.Zero, false, nil
	}
	if !ValidateCodexSelection(q.SKU, q.CodexCredits) || !q.CodexPricing.Valid() || q.Currency != "USD" || q.CNYRate != q.CodexPricing.CNYRate {
		return decimal.Zero, true, errors.New("invalid custom Codex pricing snapshot")
	}
	cost, err := q.CostCNY()
	if err != nil {
		return decimal.Zero, true, err
	}
	addon, err := decimal.NewFromString(q.CodexPricing.AddonCNY)
	if err != nil {
		return decimal.Zero, true, err
	}
	return cost.Add(addon).Round(2), true, nil
}

const (
	CodexCustomSKU    = "codex-credits-custom-direct"
	CodexAnchorCode   = "codex-credits-250-code"
	CodexCreditsInput = "codex_credits_quantity"
)

// Codex credits are a property of one direct-delivery item, never the number of
// items to purchase. The supplier accepts 250..250000 in steps of 250.
func ParseCodexCredits(value string) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 6 || strings.Trim(value, "0123456789") != "" {
		return 0, errors.New("invalid Codex credits")
	}
	credits, err := strconv.Atoi(value)
	if err != nil || credits < 250 || credits > 250000 || credits%250 != 0 {
		return 0, errors.New("invalid Codex credits")
	}
	return credits, nil
}

func CodexFixedCode(credits int) (string, bool) {
	switch credits {
	case 250, 500, 1000, 2000, 2500:
		return "codex-credits-" + strconv.Itoa(credits) + "-code", true
	default:
		return "", false
	}
}

func CodexFixedCredits(sku string) int {
	for _, credits := range []int{250, 500, 1000, 2000, 2500} {
		code, _ := CodexFixedCode(credits)
		if sku == code || sku == strings.TrimSuffix(code, "-code")+"-direct" {
			return credits
		}
	}
	return 0
}

// ValidateCodexSelection also prevents custom pricing from being used for a
// fixed denomination. Historical non-custom quotes may omit the new metadata.
func ValidateCodexSelection(sku string, credits int) bool {
	if sku != CodexCustomSKU {
		return credits == 0 || credits == CodexFixedCredits(sku)
	}
	if _, err := ParseCodexCredits(strconv.Itoa(credits)); err != nil {
		return false
	}
	_, fixed := CodexFixedCode(credits)
	return !fixed
}
