package application

import (
	"context"
	"sort"
	"strings"

	appcrypto "github.com/dujiao-next/internal/crypto"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/shopspring/decimal"
)

func pricingDecimal(raw string, allowZero bool, max int64) (decimal.Decimal, error) {
	if raw == "" || len(raw) > 32 {
		return decimal.Zero, contract.ErrInvalid
	}
	for _, c := range raw {
		if (c < '0' || c > '9') && c != '.' {
			return decimal.Zero, contract.ErrInvalid
		}
	}
	v, err := decimal.NewFromString(raw)
	if err != nil || v.IsNegative() || (!allowZero && v.IsZero()) || v.GreaterThan(decimal.NewFromInt(max)) || v.Exponent() < -6 {
		return decimal.Zero, contract.ErrInvalid
	}
	return v, nil
}

// RetailPrice rounds upward to a fen so fractional conversion never rounds
// a sale below its configured cost plus margin. It uses no floating point.
func RetailPrice(costUSD, exchangeRate, markupCNY string) (string, error) {
	cost, err := pricingDecimal(costUSD, false, 1000000)
	if err != nil {
		return "", err
	}
	fx, err := pricingDecimal(exchangeRate, false, 1000)
	if err != nil {
		return "", err
	}
	markup, err := pricingDecimal(markupCNY, true, 1000000)
	if err != nil {
		return "", err
	}
	return cost.Mul(fx).Add(markup).RoundCeil(2).StringFixed(2), nil
}

func pricingSettings(v *domain.Settings) *contract.PricingSettingsView {
	r := &contract.PricingSettingsView{ExchangeRate: "6.8", MarkupCNY: "0", Configured: true}
	if v == nil {
		return r
	}
	r.APIKeySet = v.SMSPoolKeyEncrypted != ""
	r.Enabled = v.SMSPoolEnabled
	r.ExchangeRate, r.MarkupCNY = v.SMSPoolExchangeRate, v.SMSPoolMarkupCNY
	if r.ExchangeRate == "" && r.MarkupCNY == "" {
		r.ExchangeRate, r.MarkupCNY = "6.8", "0"
	}
	_, err := RetailPrice("1", r.ExchangeRate, r.MarkupCNY)
	r.Configured = err == nil
	return r
}

func (s *Service) PricingSettings() (*contract.PricingSettingsView, error) {
	v, err := s.store.Settings()
	if err != nil {
		return nil, err
	}
	return pricingSettings(v), nil
}

func (s *Service) UpdatePricingSettings(in contract.PricingSettingsInput) (*contract.PricingSettingsView, error) {
	fxRaw, markupRaw := strings.TrimSpace(in.ExchangeRate), strings.TrimSpace(in.MarkupCNY)
	// Owner-approved initial pricing: 6.8 CNY/USD with no markup.
	if fxRaw == "" && markupRaw == "" {
		fxRaw, markupRaw = "6.8", "0"
	}
	if fxRaw != "" || markupRaw != "" {
		fx, err := pricingDecimal(fxRaw, false, 1000)
		if err != nil {
			return nil, err
		}
		markup, err := pricingDecimal(markupRaw, true, 1000000)
		if err != nil {
			return nil, err
		}
		fxRaw, markupRaw = fx.String(), markup.String()
	}
	key := strings.TrimSpace(in.APIKey)
	if len(key) > 4096 || strings.ContainsAny(key, "\r\n") || (key != "" && in.ClearAPIKey) {
		return nil, contract.ErrInvalid
	}
	var encrypted string
	var err error
	if key != "" {
		encrypted, err = appcrypto.Encrypt(s.encryptionKey, key)
		if err != nil {
			return nil, err
		}
	}
	err = s.store.WithinTransaction(func(tx contract.Store) error {
		if e := tx.LockUser(0); e != nil {
			return e
		}
		v, e := tx.Settings()
		if e != nil {
			return e
		}
		if v == nil {
			v = &domain.Settings{ID: 1, CostPerUse: "1"}
		}
		if key != "" || in.ClearAPIKey {
			if ns, ok := tx.(contract.NumberStore); ok {
				busy, e := ns.HasUnsettledNumberOrders(0)
				if e != nil {
					return e
				}
				if busy {
					return contract.ErrBusy
				}
			}
			v.SMSPoolKeyEncrypted = encrypted
		}
		if in.Enabled != nil {
			v.SMSPoolEnabled = *in.Enabled
		}
		if v.SMSPoolEnabled && (v.SMSPoolKeyEncrypted == "" || fxRaw == "" || markupRaw == "") {
			return contract.ErrInvalid
		}
		v.SMSPoolExchangeRate, v.SMSPoolMarkupCNY = fxRaw, markupRaw
		v.UpdatedAt = s.now()
		return tx.SaveSettings(v)
	})
	if err != nil {
		return nil, err
	}
	return s.PricingSettings()
}

func (s *Service) pricingProvider() (contract.PricingProvider, *domain.Settings, error) {
	cfg, err := s.store.Settings()
	if err != nil {
		return nil, nil, err
	}
	if cfg == nil || cfg.SMSPoolKeyEncrypted == "" || s.pricingProviderFactory == nil {
		return nil, nil, contract.ErrDisabled
	}
	if cfg.SMSPoolExchangeRate == "" && cfg.SMSPoolMarkupCNY == "" {
		cfg.SMSPoolExchangeRate, cfg.SMSPoolMarkupCNY = "6.8", "0"
	}
	key, err := appcrypto.Decrypt(s.encryptionKey, cfg.SMSPoolKeyEncrypted)
	if err != nil {
		return nil, nil, contract.ErrUpstream
	}
	p := s.pricingProviderFactory(key)
	if p == nil {
		return nil, nil, contract.ErrUpstream
	}
	return p, cfg, nil
}

func (s *Service) PricingBalance(ctx context.Context) (string, error) {
	p, _, err := s.pricingProvider()
	if err != nil {
		return "", err
	}
	return p.Balance(ctx)
}

// PreviewNumberPrices is admin-only. Prices are indicative, not proof of stock
// or a signed authorization to purchase. Empty retail prices require setup.
func (s *Service) PreviewNumberPrices(ctx context.Context) ([]contract.NumberQuote, error) {
	p, cfg, err := s.pricingProvider()
	if err != nil {
		return nil, err
	}
	prices, err := p.Prices(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]contract.NumberQuote, 0, len(prices))
	configured := pricingSettings(cfg).Configured
	for _, price := range prices {
		quote := contract.NumberQuote{NumberPrice: price}
		if configured {
			quote.PriceCNY, err = RetailPrice(price.CostUSD, cfg.SMSPoolExchangeRate, cfg.SMSPoolMarkupCNY)
			if err != nil {
				return nil, contract.ErrUpstream
			}
		}
		result = append(result, quote)
	}
	sort.Slice(result, func(i, j int) bool {
		a, ea := decimal.NewFromString(result[i].CostUSD)
		b, eb := decimal.NewFromString(result[j].CostUSD)
		if ea != nil || eb != nil || a.Equal(b) {
			if result[i].CountryID == result[j].CountryID {
				return result[i].PoolID < result[j].PoolID
			}
			return result[i].CountryID < result[j].CountryID
		}
		return a.LessThan(b)
	})
	return result, nil
}
