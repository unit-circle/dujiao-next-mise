package contract

import "context"

// PricingProvider only reads upstream data. It cannot allocate a number.
type PricingProvider interface {
	Balance(context.Context) (string, error)
	Countries(context.Context) ([]NumberCountry, error)
	Prices(context.Context) ([]NumberPrice, error)
}

type NumberCountry struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Code     string `json:"code"`
	DialCode string `json:"dial_code"`
}

type NumberPrice struct {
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
