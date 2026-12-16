package contract

import "context"

const (
	HighestSuccess = "success"
	LowestPrice    = "cheapest"
)

type SMSService struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type ServiceCatalog struct {
	Countries      []NumberCountry `json:"countries"`
	Recommendation *NumberCountry  `json:"recommendation,omitempty"`
}

type CatalogProvider interface {
	Services(context.Context) ([]SMSService, error)
	ServicePrices(context.Context, int) ([]NumberPrice, error)
	Suggest(context.Context, int, string) (*Recommendation, error)
}

type CountryRateProvider interface {
	CountryRate(context.Context, int, int) (float64, error)
}
