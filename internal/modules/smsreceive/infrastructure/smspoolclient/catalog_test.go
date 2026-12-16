package smspoolclient

import (
	"context"
	"fmt"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServiceCatalogWire(t *testing.T) {
	for _, tc := range []struct{ mode, selector, purchase string }{{"success", "0", "1"}, {"cheapest", "1", "0"}} {
		t.Run(tc.mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := r.URL.Path
				if path != "/purchase/sms" && r.Header.Get("Authorization") != "" {
					t.Error("credential on public request")
				}
				if path != "/service/retrieve_all" && r.FormValue("service") != "42" {
					t.Error("service mismatch", path)
				}
				switch path {
				case "/service/retrieve_all":
					fmt.Fprint(w, `[{"ID":42,"name":"Example"}]`)
				case "/request/pricing":
					fmt.Fprint(w, `[{"country":1,"service":42,"pool":3,"price":"0.40","country_name":"Test","short_name":"US"}]`)
				case "/sms/all_stock":
					fmt.Fprint(w, `[[{"country":1,"service":42,"pool":3,"stock":8}]]`)
				case "/request/auto_country":
					if r.FormValue("pricing_option") != tc.selector {
						t.Error("recommendation mode")
					}
					fmt.Fprint(w, `{"success":1,"country_id":1,"price":"0.40","stock":8,"success_rate":88}`)
				case "/purchase/sms":
					if r.FormValue("pool") != "" || r.FormValue("pricing_option") != tc.purchase || r.FormValue("max_price") != "0.4" {
						t.Error("purchase selection")
					}
					fmt.Fprint(w, `{"success":0,"type":"OUT_OF_STOCK"}`)
				default:
					t.Error("unexpected request")
				}
			}))
			defer server.Close()
			c := New("fixture")
			c.baseURL = server.URL
			ctx := context.Background()
			items, e := c.Services(ctx)
			if e != nil || len(items) != 1 || items[0].ID != 42 {
				t.Fatal("service list", e)
			}
			prices, e := c.ServicePrices(ctx, 42)
			if e != nil || len(prices) != 1 || prices[0].Stock == nil || *prices[0].Stock != 8 {
				t.Fatal("price list", e)
			}
			if _, e = c.Suggest(ctx, 42, tc.mode); e != nil {
				t.Fatal(e)
			}
			if _, e = c.Purchase(ctx, contract.NumberPurchase{ServiceID: 42, PricingMode: tc.mode, CountryID: 1, Key: "00000000-0000-4000-8000-000000000000", MaxPriceUSD: "0.4"}); e == nil {
				t.Fatal("rejection ignored")
			}
		})
	}
}
