package upstream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestMiseConfiguredCostFXAndDefault(t *testing.T) {
	m := &MisebakoAdapter{}
	value, _, err := m.cnyRate(context.Background(), "USD")
	if err != nil || value != "6.68" {
		t.Fatalf("default rate %q %v", value, err)
	}
	m.costCNYRate = decimal.RequireFromString("7.123456")
	value, _, err = m.cnyRate(context.Background(), "USD")
	if err != nil || value != "7.123456" {
		t.Fatalf("configured rate %q %v", value, err)
	}
	value, _, err = m.cnyRate(context.Background(), "CNY")
	if err != nil || value != "1" {
		t.Fatalf("CNY must not be reconverted: %q %v", value, err)
	}
}

func TestMiseSavedQuoteKeepsRateAfterCostSettingChanges(t *testing.T) {
	expires := time.Now().Add(5 * time.Minute).UTC().Truncate(time.Second)
	adapter, _ := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/price-requests/"+testOrderID {
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "quoted", "quote": miseQuote{ID: testQuoteID, SKUID: "test-direct", Quantity: 1, Total: "1577", Currency: "USD", ExpiresAt: expires}})
	})
	adapter.costCNYRate = decimal.RequireFromString("6.68")
	first, err := adapter.ReadDirectQuote(context.Background(), testOrderID)
	if err != nil {
		t.Fatal(err)
	}
	adapter.costCNYRate = decimal.NewFromInt(9)
	retry, err := adapter.ReadDirectQuote(context.Background(), testOrderID)
	if err != nil {
		t.Fatal(err)
	}
	firstCost, _ := first.CostCNY()
	retryCost, _ := retry.CostCNY()
	if first.CNYRate != "6.68" || retry.CNYRate != "6.68" || firstCost.StringFixed(2) != "105.34" || !firstCost.Equal(retryCost) {
		t.Fatalf("saved quote repriced: %+v %+v", first, retry)
	}
}

func TestMiseCatalogRoundsConfiguredCostOnce(t *testing.T) {
	adapter, _ := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/catalog" {
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		fmt.Fprint(w, `{"currency":"USD","items":[{"id":"test-code","pricingMode":"FIXED","unitMinor":"1577","capabilities":{"quoteEndpoint":"/quotes"}}]}`)
	})
	for _, tc := range []struct{ rate, want string }{{"6.68", "105.34"}, {"7", "110.39"}} {
		adapter.costCNYRate = decimal.RequireFromString(tc.rate)
		catalog, err := adapter.ListProducts(context.Background(), ListProductsOpts{})
		if err != nil || len(catalog.Items) != 1 || catalog.Items[0].Currency != "CNY" || catalog.Items[0].PriceAmount != tc.want || catalog.Items[0].SKUs[0].PriceAmount != tc.want {
			t.Fatalf("configured catalog cost %+v %v", catalog, err)
		}
	}
}
