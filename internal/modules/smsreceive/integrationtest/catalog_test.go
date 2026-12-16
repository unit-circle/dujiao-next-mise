package integrationtest

import (
	"context"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"testing"
)

func (p *supplier) Services(context.Context) ([]contract.SMSService, error) {
	return []contract.SMSService{{ID: 671, Name: "Original"}, {ID: 42, Name: "Example"}}, nil
}
func (p *supplier) ServicePrices(ctx context.Context, id int) ([]contract.NumberPrice, error) {
	if id == 671 {
		return p.Prices(ctx)
	}
	zero, n := 0, 8
	return []contract.NumberPrice{
		{CountryID: 3, CountryName: "Test", CountryCode: "GB", PoolID: 1, CostUSD: "0.02", Stock: &zero},
		{CountryID: 3, CountryName: "Test", CountryCode: "GB", PoolID: 2, CostUSD: "0.20", Stock: &n},
		{CountryID: 3, CountryName: "Test", CountryCode: "GB", PoolID: 8, CostUSD: "0.40", Stock: &n},
		{CountryID: 4, CountryName: "Empty", CountryCode: "DE", PoolID: 1, CostUSD: "0.04", Stock: &zero},
	}, nil
}
func (p *supplier) Suggest(ctx context.Context, id int, mode string) (*contract.Recommendation, error) {
	if id != 42 {
		return nil, contract.ErrNotFound
	}
	return &contract.Recommendation{CountryID: 3, Stock: 16, CostUSD: "0.4", SuccessRate: 71}, nil
}

func TestCatalogSelectionSnapshotsAndLegacyIsolation(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ mode, cap, price string }{{"success", "0.4", "2.72"}, {"cheapest", "0.2", "1.36"}} {
		t.Run(tc.mode, func(t *testing.T) {
			f := setup(t, "10")
			base, e := f.s.NumberCatalog(ctx, 671, tc.mode)
			if e != nil || len(base.Countries) != 1 || base.Countries[0].ID != 12 || base.Recommendation != nil {
				t.Fatalf("wrong original service: %v %v", base, e)
			}
			v, e := f.s.NumberCatalog(ctx, 42, tc.mode)
			if e != nil || len(v.Countries) != 2 || v.Recommendation == nil || v.Recommendation.PriceCNY != tc.price || v.Countries[1].PriceCNY != "" || *v.Countries[0].Stock != 16 {
				t.Fatalf("wrong catalog: %+v %v", v, e)
			}
			for _, bad := range []struct {
				id      int
				mode    string
				country int
			}{{42, "bad", 3}, {1, tc.mode, 3}, {42, tc.mode, 4}, {42, tc.mode, 12}} {
				if _, e = f.s.QuoteService(ctx, 7, bad.id, bad.mode, bad.country); e == nil {
					t.Fatal("invalid selection accepted")
				}
			}
			q, e := f.s.QuoteService(ctx, 7, 42, tc.mode, 0)
			if e != nil || q.ServiceName != "Example" || q.PriceCNY != tc.price || f.p.calls.Load() != 0 {
				t.Fatalf("quote mismatch %+v %v", q, e)
			}
			f.p.purchase = func(in contract.NumberPurchase) (*contract.NumberResult, error) {
				if in.ServiceID != 42 || in.PricingMode != tc.mode || in.CountryID != 3 || in.MaxPriceUSD != tc.cap {
					t.Errorf("wrong purchase: %+v", in)
				}
				return &contract.NumberResult{ID: "synthetic", CostUSD: tc.cap, ExpiresAt: f.now.Add(60000000000)}, nil
			}
			order, e := f.s.BuyNumber(ctx, 7, q.ID)
			if e != nil || order.ServiceName != "Example" || order.ServiceID != 42 || order.PricingMode != tc.mode || order.PriceCNY != tc.price || f.p.calls.Load() != 1 {
				t.Fatalf("snapshot mismatch %+v %v", order, e)
			}
			if _, e := f.s.BuyNumber(ctx, 7, q.ID); e != nil || f.p.calls.Load() != 1 {
				t.Fatalf("repeat quote %v", e)
			}
		})
	}
}

func (*supplier) CountryRate(context.Context, int, int) (float64, error) { return 75, nil }
func TestCountryRateRequiresCatalogPair(t *testing.T) {
	f := setup(t, "10")
	ctx := context.Background()
	if _, e := f.s.NumberCatalog(ctx, 42, "success"); e != nil {
		t.Fatal(e)
	}
	if _, e := f.s.CountryRate(ctx, 42, 12); e == nil {
		t.Fatal("country from other service accepted")
	}
	for range 2 {
		if v, e := f.s.CountryRate(ctx, 42, 3); e != nil || v != 75 {
			t.Fatal(v, e)
		}
	}
}
