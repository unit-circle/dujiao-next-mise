package application

import (
	"context"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"sync"
	"time"
)

type servicePrices struct {
	rates map[int]cachedRate
	mu    sync.Mutex
	rows  []contract.NumberPrice
	at    time.Time
}

func (s *Service) catalogProvider() (contract.CatalogProvider, *domain.Settings, error) {
	if s.currency != nil {
		if v, e := s.currency(); e != nil || v != "CNY" {
			return nil, nil, contract.ErrDisabled
		}
	}
	p, cfg, e := s.pricingProvider()
	if e != nil {
		return nil, nil, e
	}
	source, ok := p.(contract.CatalogProvider)
	if !ok || !cfg.SMSPoolEnabled || !pricingSettings(cfg).Configured {
		return nil, nil, contract.ErrDisabled
	}
	return source, cfg, nil
}
func (s *Service) NumberServices(ctx context.Context) ([]contract.SMSService, error) {
	p, _, err := s.catalogProvider()
	if err != nil {
		return nil, err
	}
	return s.catalogList(ctx, p)
}
func (s *Service) catalogList(ctx context.Context, p contract.CatalogProvider) ([]contract.SMSService, error) {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	if len(s.catalogServices) == 0 || s.now().Sub(s.catalogAt) >= 15*time.Minute {
		rows, e := p.Services(ctx)
		if e != nil {
			return nil, e
		}
		s.catalogServices = rows
		s.catalogAt = s.now()
	}
	return append([]contract.SMSService(nil), s.catalogServices...), nil
}
func (s *Service) pricesForService(ctx context.Context, p contract.CatalogProvider, id int) ([]contract.NumberPrice, error) {
	s.catalogMu.Lock()
	entry := s.catalogs[id]
	if entry == nil {
		if s.catalogs == nil || len(s.catalogs) >= 48 {
			s.catalogs = make(map[int]*servicePrices)
		}
		entry = &servicePrices{}
		s.catalogs[id] = entry
	}
	s.catalogMu.Unlock()
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.at.IsZero() || s.now().Sub(entry.at) >= 30*time.Second {
		rows, e := p.ServicePrices(ctx, id)
		if e != nil {
			return nil, e
		}
		entry.rows, entry.at = rows, s.now()
	}
	return entry.rows, nil
}

type offer struct {
	country contract.NumberCountry
	cost    decimal.Decimal
	known   bool
}
type selection struct {
	service contract.SMSService
	cfg     *domain.Settings
	offers  map[int]*offer
	catalog contract.ServiceCatalog
}

func (s *Service) selectService(ctx context.Context, id int, mode string, recommend bool) (*selection, error) {
	if id <= 0 || (mode != contract.HighestSuccess && mode != contract.LowestPrice) {
		return nil, contract.ErrInvalid
	}
	p, cfg, e := s.catalogProvider()
	if e != nil {
		return nil, e
	}
	services, e := s.catalogList(ctx, p)
	if e != nil {
		return nil, e
	}
	sel := &selection{cfg: cfg, offers: map[int]*offer{}}
	for _, service := range services {
		if service.ID == id {
			sel.service = service
			break
		}
	}
	if sel.service.ID == 0 {
		return nil, contract.ErrInvalid
	}
	rows, e := s.pricesForService(ctx, p, id)
	if e != nil {
		return nil, e
	}
	ids := make([]int, 0, len(rows))
	for _, row := range rows {
		item := sel.offers[row.CountryID]
		if item == nil {
			ids = append(ids, row.CountryID)
			item = &offer{known: true, country: contract.NumberCountry{ID: row.CountryID, Name: row.CountryName, Code: row.CountryCode, Stock: new(int)}}
			sel.offers[row.CountryID] = item
		}
		if row.Stock == nil {
			item.known = false
		} else {
			*item.country.Stock += *row.Stock
			if *row.Stock == 0 {
				continue
			}
		}
		cost, err := pricingDecimal(row.CostUSD, false, 1000000)
		if err != nil {
			return nil, contract.ErrUpstream
		}
		// With success priority, the displayed amount is the ceiling across
		// available pools. Only the provider decides the best route.
		if item.cost.IsZero() || (mode == contract.HighestSuccess && cost.GreaterThan(item.cost)) || (mode == contract.LowestPrice && cost.LessThan(item.cost)) {
			item.cost = cost
		}
	}
	sel.catalog.Countries = make([]contract.NumberCountry, 0, len(ids))
	for _, country := range ids {
		item := sel.offers[country]
		if !item.known {
			item.country.Stock = nil
		}
		if !item.cost.IsZero() {
			item.country.PriceCNY, e = RetailPrice(item.cost.String(), cfg.SMSPoolExchangeRate, cfg.SMSPoolMarkupCNY)
			if e != nil {
				return nil, e
			}
		}
		sel.catalog.Countries = append(sel.catalog.Countries, item.country)
	}
	if recommend && len(ids) > 0 {
		rec, err := p.Suggest(ctx, id, mode)
		if err != nil || rec == nil || rec.Stock <= 0 {
			return sel, nil
		}
		item := sel.offers[rec.CountryID]
		if item == nil || item.cost.IsZero() {
			return sel, nil
		}
		// Never substitute another country or raise the provider's suggested cap.
		capUSD, err := pricingDecimal(rec.CostUSD, false, 1000000)
		if err != nil || item.cost.GreaterThan(capUSD) {
			return sel, nil
		}
		if mode == contract.HighestSuccess && !item.cost.Equal(capUSD) {
			return sel, nil
		}
		country := item.country
		country.Stock = &rec.Stock
		country.SuccessRate = &rec.SuccessRate
		country.RateMeasured = rec.Measured
		sel.catalog.Recommendation = &country
	}
	return sel, nil
}

func (s *Service) NumberCatalog(ctx context.Context, id int, mode string) (*contract.ServiceCatalog, error) {
	sel, e := s.selectService(ctx, id, mode, true)
	if e != nil {
		return nil, e
	}
	return &sel.catalog, nil
}

// Only a deliberate selection issues a short-lived quote. Browsing and
// refreshing recommendations never create orders or persistent quotes.
func (s *Service) QuoteService(ctx context.Context, user uint, id int, mode string, country int) (*domain.NumberQuote, error) {
	if user == 0 || country < 0 {
		return nil, contract.ErrInvalid
	}
	store, e := s.numberStore()
	if e != nil {
		return nil, e
	}
	sel, e := s.selectService(ctx, id, mode, country == 0)
	if e != nil {
		return nil, e
	}
	var choice contract.NumberCountry
	if country == 0 {
		if sel.catalog.Recommendation == nil {
			return nil, contract.ErrNotFound
		}
		choice = *sel.catalog.Recommendation
	} else if item := sel.offers[country]; item != nil {
		choice = item.country
	}
	if choice.PriceCNY == "" {
		return nil, contract.ErrNotFound
	}
	now := s.now()
	q := &domain.NumberQuote{
		ID: uuid.NewString(), UserID: user, ServiceID: id, ServiceName: sel.service.Name, PricingMode: mode,
		CountryID: choice.ID, CountryName: choice.Name, CountryCode: choice.Code,
		CostUSD: sel.offers[choice.ID].cost.String(), ExchangeRate: sel.cfg.SMSPoolExchangeRate, MarkupCNY: sel.cfg.SMSPoolMarkupCNY,
		Stock: choice.Stock, SuccessRate: choice.SuccessRate, RateMeasured: choice.RateMeasured,
		PriceCNY: choice.PriceCNY, CreatedAt: now, ExpiresAt: now.Add(time.Minute),
	}
	return q, store.CreateNumberQuote(q)
}

type cachedRate struct {
	rate float64
	at   time.Time
}

// Only query visible country cards from a previously validated service catalog.
func (s *Service) CountryRate(ctx context.Context, id, country int) (float64, error) {
	if id <= 0 || country <= 0 {
		return 0, contract.ErrInvalid
	}
	p, _, e := s.catalogProvider()
	if e != nil {
		return 0, e
	}
	source, ok := p.(contract.CountryRateProvider)
	if !ok {
		return 0, contract.ErrNotFound
	}
	s.catalogMu.Lock()
	entry := s.catalogs[id]
	if entry == nil || s.rateInFlight >= 4 {
		s.catalogMu.Unlock()
		return 0, contract.ErrNotFound
	}
	s.rateInFlight++
	s.catalogMu.Unlock()
	defer func() { s.catalogMu.Lock(); s.rateInFlight--; s.catalogMu.Unlock() }()
	entry.mu.Lock()
	if row, ok := entry.rates[country]; ok && s.now().Sub(row.at) < 5*time.Minute {
		entry.mu.Unlock()
		return row.rate, nil
	}
	exists := false
	for _, row := range entry.rows {
		if row.CountryID == country {
			exists = true
			break
		}
	}
	entry.mu.Unlock()
	if !exists {
		return 0, contract.ErrNotFound
	}
	rate, e := source.CountryRate(ctx, id, country)
	if e != nil {
		return 0, e
	}
	entry.mu.Lock()
	if entry.rates == nil {
		entry.rates = make(map[int]cachedRate)
	}
	entry.rates[country] = cachedRate{rate, s.now()}
	entry.mu.Unlock()
	return rate, nil
}
