package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/modules/smsreceive/contract"
)

func TestRetailPrice(t *testing.T) {
	for _, tc := range []struct{ cost, rate, markup, want string }{
		{"0.05", "6.7", "1", "1.34"},
		{"0.25", "6.7", "1", "2.68"},
		{"0.05", "6", "0", "0.30"},
		{"0.000001", "1", "0", "0.01"},
	} {
		got, err := RetailPrice(tc.cost, tc.rate, tc.markup)
		if err != nil || got != tc.want {
			t.Fatalf("RetailPrice: got %s want %s error %v", got, tc.want, err)
		}
	}
	for _, values := range [][3]string{{"0", "6.7", "1"}, {"0.05", "0", "1"}, {"0.05", "6.7", "-1"}, {"1e99999", "6.7", "1"}, {"1", "", ""}, {"1", "6.7", "0.0000001"}} {
		if _, err := RetailPrice(values[0], values[1], values[2]); !errors.Is(err, contract.ErrInvalid) {
			t.Errorf("accepted invalid price inputs")
		}
	}
}

type fakePricing struct{}

func (fakePricing) Balance(context.Context) (string, error)                     { return "5.16", nil }
func (fakePricing) Countries(context.Context) ([]contract.NumberCountry, error) { return nil, nil }
func (fakePricing) Prices(context.Context) ([]contract.NumberPrice, error) {
	return []contract.NumberPrice{{CountryID: 52, PoolID: 3, CostUSD: "0.25"}, {CountryID: 12, PoolID: 7, CostUSD: "0.05"}}, nil
}

func TestPricingSettingsAndPreview(t *testing.T) {
	s := setup(t).s
	s.pricingProviderFactory = func(key string) contract.PricingProvider {
		if key != "fixture-pricing-key" {
			t.Error("incorrect decrypted key")
		}
		return fakePricing{}
	}
	before, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.UpdatePricingSettings(contract.PricingSettingsInput{APIKey: "fixture-pricing-key"})
	if err != nil || !v.APIKeySet || !v.Configured || v.ExchangeRate != "6.8" || v.MarkupCNY != "0" {
		t.Fatalf("key-only settings: %v", err)
	}
	raw, _ := json.Marshal(v)
	if strings.Contains(string(raw), "fixture-pricing-key") {
		t.Fatal("key leaked in view")
	}
	after, _ := s.store.Settings()
	if after.SMSPoolKeyEncrypted == "fixture-pricing-key" || after.APIKeyEncrypted != before.APIKeyEncrypted || after.Enabled != before.Enabled {
		t.Fatal("encryption or legacy settings changed")
	}
	quotes, err := s.PreviewNumberPrices(context.Background())
	if err != nil || len(quotes) != 2 || quotes[0].PriceCNY != "0.34" {
		t.Fatalf("unconfigured preview: %v", err)
	}
	v, err = s.UpdatePricingSettings(contract.PricingSettingsInput{ExchangeRate: "6.7", MarkupCNY: "1"})
	if err != nil || !v.APIKeySet || !v.Configured {
		t.Fatalf("pricing save: %v", err)
	}
	quotes, err = s.PreviewNumberPrices(context.Background())
	if err != nil || quotes[0].CountryID != 12 || quotes[0].PriceCNY != "1.34" || quotes[1].PriceCNY != "2.68" {
		t.Fatalf("preview: %v", err)
	}
	if balance, e := s.PricingBalance(context.Background()); e != nil || balance != "5.16" {
		t.Fatalf("balance: %v", e)
	}
	_, err = s.UpdatePricingSettings(contract.PricingSettingsInput{ClearAPIKey: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.PricingBalance(context.Background()); !errors.Is(err, contract.ErrDisabled) {
		t.Fatal("cleared key still usable")
	}
}
