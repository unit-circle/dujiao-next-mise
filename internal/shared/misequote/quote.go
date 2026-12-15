package misequote

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/shopspring/decimal"
	"strings"
	"time"
)

// Binding contains only server-verified, non-secret purchase data.
type Binding struct {
	CouponCode string `json:"coupon_code,omitempty"`
	// Opt in only on the first insert of a new server-side quote binding.
	// Existing bindings, including new callbacks for old orders, remain manual.
	AutoRefundOnRelease bool   `json:"auto_refund_on_release,omitempty"`
	AccountTeamID       uint   `json:"account_team_id,omitempty"`
	Quote               Quote  `json:"quote"`
	UserID              uint   `json:"user_id"`
	ProductID           uint   `json:"product_id"`
	SKUID               uint   `json:"sku_id"`
	UpstreamSKUID       uint   `json:"upstream_sku_id"`
	Retail              string `json:"retail"`
}

func (b Binding) OrderNo() string {
	return fmt.Sprintf("MQ%x", sha256.Sum256([]byte(fmt.Sprintf("%d/%s", b.Quote.ConnectionID, b.Quote.ID))))[:34]
}
func (b Binding) ChildOrderNo() string { return b.OrderNo() + "-01" }

// Quote is the non-secret portion of a provider quote. Customer credentials must
// never be persisted in this value or in local order forms.
type Quote struct {
	CodexPricing *CodexPricing `json:"codex_pricing,omitempty"`
	CodexCredits int           `json:"codex_credits_quantity,omitempty"`
	CNYRate      string        `json:"cny_rate,omitempty"`
	ConnectionID uint          `json:"connection_id"`
	ID           string        `json:"id"`
	SKU          string        `json:"sku"`
	Title        string        `json:"title"`
	Currency     string        `json:"currency"`
	Total        string        `json:"total"`
	ExpiresAt    time.Time     `json:"expires_at"`
}

func (q Quote) CostCNY() (decimal.Decimal, error) {
	if (q.Currency != "CNY" && q.Currency != "USD") || q.Total == "" || strings.Trim(q.Total, "0123456789") != "" {
		return decimal.Zero, errors.New("invalid CNY quote amount")
	}
	d, err := decimal.NewFromString(q.Total)
	if err != nil {
		return decimal.Zero, err
	}
	amount := d.Shift(-2)
	if q.Currency == "USD" {
		rate, err := decimal.NewFromString(q.CNYRate)
		if err != nil || !rate.GreaterThan(decimal.Zero) {
			return decimal.Zero, errors.New("valid USD/CNY rate is required")
		}
		amount = amount.Mul(rate)
	}
	return amount.Round(2), nil
}

// UpgradeSKU maps a supported store option to its exact supplier SKU. Plus
// does not use the Pro SKU naming pattern.
func UpgradeSKU(tier string) (string, bool) {
	sku, ok := map[string]string{
		"plus": "chatgpt-upgrade-plus-direct",
		"100":  "chatgpt-upgrade-pro-100-direct",
		"200":  "chatgpt-upgrade-pro-200-direct",
		"500":  "chatgpt-upgrade-pro-500-direct",
	}[tier]
	return sku, ok
}

// UpgradePrice uses the approved CNY surcharges and the quote's saved exchange
// rate, so previously accepted quotes retain their original conversion.
func (q Quote) UpgradePrice() (decimal.Decimal, bool, error) {
	markup, ok := map[string]int64{"chatgpt-upgrade-plus-direct": 10, "chatgpt-upgrade-pro-100-direct": 40, "chatgpt-upgrade-pro-200-direct": 50, "chatgpt-upgrade-pro-500-direct": 130}[q.SKU]
	if !ok {
		return decimal.Zero, false, nil
	}
	cost, err := q.CostCNY()
	if err != nil {
		return decimal.Zero, true, err
	}
	return cost.Add(decimal.NewFromInt(markup)).Round(2), true, nil
}
