package recharge

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"net/url"
	"regexp"
	"strings"
)

const Protocol = "merchant_recharge"

type Config struct {
	CardBaseURL            string  `json:"card_base_url"`
	CardAPIKey             string  `json:"card_api_key"`
	CardIssueOperationType string  `json:"card_issue_operation_type"`
	VerifyURL              string  `json:"verify_url"`
	Offers                 []Offer `json:"offers"`
}
type Offer struct {
	SKU           string `json:"sku"`
	Title         string `json:"title"`
	PlanType      string `json:"plan_type"`
	Country       string `json:"country"`
	CardProductID string `json:"card_product_id"`
	InitialAmount string `json:"initial_amount"`
	CostCNY       string `json:"cost_cny"`
	Enabled       bool   `json:"enabled"`
}
type Secrets struct {
	MerchantAPIKey string `json:"merchant_api_key"`
	CardAPIKey     string `json:"card_api_key"`
	CardSecret     string `json:"card_secret"`
}

var ErrConfig = errors.New("invalid recharge configuration")
var amountPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,9})\.[0-9]{2}$`)
var countryPattern = regexp.MustCompile(`^[A-Z]{2}$`)
var skuPattern = regexp.MustCompile(`^merchant-[a-z0-9][a-z0-9-]{0,80}-code$`)

func Parse(raw jsonmap.JSON) (Config, error) {
	var c Config
	b, e := json.Marshal(raw)
	if e != nil {
		return c, ErrConfig
	}
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&c) != nil {
		return c, ErrConfig
	}
	if len(c.Offers) > 200 {
		return c, ErrConfig
	}
	if c.CardBaseURL != "" && !HTTPSBase(c.CardBaseURL) {
		return c, ErrConfig
	}
	if c.VerifyURL != "" && !HTTPSBase(c.VerifyURL) {
		return c, ErrConfig
	}
	seen := map[string]bool{}
	for _, o := range c.Offers {
		if !skuPattern.MatchString(o.SKU) || seen[o.SKU] || strings.TrimSpace(o.Title) == "" || len(o.Title) > 120 || !countryPattern.MatchString(o.Country) || !ValidPlan(o.PlanType) {
			return c, ErrConfig
		}
		seen[o.SKU] = true
		if _, e := uuid.Parse(o.CardProductID); e != nil {
			return c, ErrConfig
		}
		if !PositiveAmount(o.InitialAmount) || !PositiveAmount(o.CostCNY) {
			return c, ErrConfig
		}
		if o.Enabled && (c.CardBaseURL == "" || strings.TrimSpace(c.CardIssueOperationType) == "") {
			return c, ErrConfig
		}
	}
	return c, nil
}
func ValidateConfig(raw jsonmap.JSON) error { _, e := Parse(raw); return e }
func HTTPSBase(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	// Allow plain HTTP only for loopback verification gateways.
	return u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1")
}
func PositiveAmount(s string) bool {
	if !amountPattern.MatchString(s) {
		return false
	}
	d, e := decimal.NewFromString(s)
	return e == nil && d.GreaterThan(decimal.Zero)
}
func ValidPlan(p string) bool {
	switch p {
	case "go", "plus", "pro5", "pro20", "pro50", "pro100", "pro200", "pro500", "grok_plus_month", "grok_premium_month", "grok_super_month", "grok_ultra_month", "grok_plus_year", "grok_premium_year", "grok_super_year", "grok_ultra_year", "upgrade_grok_premium_month", "upgrade_grok_super_month", "upgrade_grok_ultra_month":
		return true
	}
	return false
}
func (c Config) Find(sku string) (Offer, bool) {
	sku = strings.TrimSuffix(sku, "-direct")
	if !strings.HasSuffix(sku, "-code") {
		sku += "-code"
	}
	for _, o := range c.Offers {
		if o.SKU == sku && o.Enabled {
			return o, true
		}
	}
	return Offer{}, false
}
