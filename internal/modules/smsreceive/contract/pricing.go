package contract

import "context"

// PricingProvider only reads upstream data. It cannot allocate a number.
type PricingProvider interface {
	Balance(context.Context) (string, error)
	Countries(context.Context) ([]NumberCountry, error)
	Prices(context.Context) ([]NumberPrice, error)
}

// RecommendationProvider is a read-only capability. A missing suggestion
// must never be replaced with the cheapest item in the local catalog.
type RecommendationProvider interface {
	Recommendation(context.Context) (*Recommendation, error)
}

type Recommendation struct {
	CountryID   int
	CostUSD     string
	Stock       int
	SuccessRate float64
	Measured    *bool
}

type NumberCountry struct {
	Stock        *int     `json:"stock,omitempty"`
	SuccessRate  *float64 `json:"success_rate,omitempty"`
	RateMeasured *bool    `json:"rate_measured,omitempty"`
	PriceCNY     string   `json:"price_cny,omitempty"`
	ID           int      `json:"id"`
	Name         string   `json:"name"`
	Code         string   `json:"code"`
	DialCode     string   `json:"dial_code"`
}

type NumberPrice struct {
	Stock       *int   `json:"-"`
	CountryID   int    `json:"country_id"`
	CountryName string `json:"country_name"`
	CountryCode string `json:"country_code"`
	PoolID      int    `json:"pool_id"`
	CostUSD     string `json:"cost_usd"`
}

type PricingSettingsInput struct {
	Enabled      *bool  `json:"enabled"`
	APIKey       string `json:"api_key"`
	ClearAPIKey  bool   `json:"clear_api_key"`
	ExchangeRate string `json:"exchange_rate"`
	MarkupCNY    string `json:"markup_cny"`
}

type PricingSettingsView struct {
	Enabled      bool   `json:"enabled"`
	APIKeySet    bool   `json:"api_key_set"`
	ExchangeRate string `json:"exchange_rate"`
	MarkupCNY    string `json:"markup_cny"`
	Configured   bool   `json:"configured"`
}

type NumberQuote struct {
	NumberPrice
	PriceCNY string `json:"price_cny"`
}
