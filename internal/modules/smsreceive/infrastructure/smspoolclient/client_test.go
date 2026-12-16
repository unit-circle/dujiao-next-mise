package smspoolclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/modules/smsreceive/contract"
)

func TestReadOnlyRequests(t *testing.T) {
	seen := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen[r.URL.Path]++
		if r.Method != http.MethodPost || r.URL.RawQuery != "" {
			t.Errorf("unexpected request method or query")
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		switch r.URL.Path {
		case "/request/balance":
			if r.Header.Get("Authorization") != "Bearer fixture-key" || r.Form.Get("key") != "" {
				t.Error("invalid authentication")
			}
			fmt.Fprint(w, `{"balance":"5.16"}`)
		case "/country/retrieve_all":
			if r.Header.Get("Authorization") != "" {
				t.Error("public query sent credentials")
			}
			fmt.Fprint(w, `[{"ID":12,"name":"Philippines","short_name":"PH","cc":"63"}]`)
		case "/request/pricing":
			if r.Form.Get("service") != "671" || r.Header.Get("Authorization") != "" {
				t.Error("wrong service or credentials on public query")
			}
			fmt.Fprint(w, `[{"service":671,"country":12,"country_name":"Philippines","short_name":"PH","pool":7,"price":"0.05"}]`)
		default:
			t.Error("unexpected endpoint: read-only test must not buy numbers")
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	c := New("fixture-key")
	c.baseURL = server.URL
	balance, err := c.Balance(context.Background())
	if err != nil || balance != "5.16" {
		t.Fatalf("balance parse failed: %v", err)
	}
	countries, err := c.Countries(context.Background())
	if err != nil || len(countries) != 1 || countries[0].DialCode != "63" {
		t.Fatalf("country parse failed: %v", err)
	}
	prices, err := c.Prices(context.Background())
	if err != nil || len(prices) != 1 || prices[0].CostUSD != "0.05" || prices[0].PoolID != 7 {
		t.Fatalf("price parse failed: %v", err)
	}
	if len(seen) != 3 {
		t.Fatalf("unexpected request count")
	}
}

func TestUntrustedResponses(t *testing.T) {
	for _, tc := range []struct {
		name, body, code string
		status           int
	}{
		{"wrong service", `[{"service":1,"country":12,"country_name":"Philippines","pool":7,"price":"0.05"}]`, "invalid_response", 200},
		{"negative price", `[{"service":671,"country":12,"country_name":"Philippines","pool":7,"price":"-1"}]`, "invalid_response", 200},
		{"exponent price", `[{"service":671,"country":12,"country_name":"Philippines","pool":7,"price":"1e99999999"}]`, "invalid_response", 200},
		{"API error", `{"success":0,"message":"fixture-key must not leak"}`, "invalid_response", 200},
		{"null", `null`, "invalid_response", 200},
		{"HTML", `<html>fixture-key</html>`, "invalid_response", 200},
		{"unauthorized", `fixture-key`, "invalid_key", 401},
		{"forbidden", `fixture-key`, "invalid_key", 403},
		{"limited", `fixture-key`, "rate_limited", 429},
		{"server error", `fixture-key`, "upstream_error", 500},
		{"oversized", strings.Repeat("x", responseLimit+1), "invalid_response", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "17")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()
			c := New("fixture-key")
			c.baseURL = srv.URL
			_, err := c.Prices(context.Background())
			var upstream *contract.ProviderError
			if !errors.As(err, &upstream) || upstream.Code != tc.code || strings.Contains(err.Error(), "fixture-key") {
				t.Fatalf("wrong sanitized error: %v", err)
			}
			if tc.status == 429 && upstream.RetryAfterSeconds != 17 {
				t.Error("lost retry delay")
			}
		})
	}
}

func TestNoRedirectAndNoBlankKeyRequest(t *testing.T) {
	called := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	c := New("fixture-key")
	c.baseURL = source.URL
	if _, err := c.Balance(context.Background()); err == nil || called {
		t.Fatal("redirect must fail without forwarding key")
	}
	c = New("")
	c.baseURL = target.URL
	if _, err := c.Balance(context.Background()); err == nil || called {
		t.Fatal("blank key must not make a request")
	}
}

// Explicitly opt in; this test only calls balance and catalog endpoints.
func TestLiveReadOnly(t *testing.T) {
	if os.Getenv("SMSPOOL_READONLY_LIVE") != "1" {
		t.Skip("read-only live check is opt-in")
	}
	c := New(os.Getenv("SMSPOOL_READONLY_KEY"))
	balance, err := c.Balance(context.Background())
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	countries, err := c.Countries(context.Background())
	if err != nil {
		t.Fatalf("countries: %v", err)
	}
	prices, err := c.Prices(context.Background())
	if err != nil {
		t.Fatalf("prices: %v", err)
	}
	t.Logf("balance_usd=%s countries=%d prices=%d; no purchase endpoint called", balance, len(countries), len(prices))
}

func TestRecommendationIsReadOnly(t *testing.T) {
	for _, tc := range []struct {
		body         string
		valid, empty bool
	}{
		{`{"success":1,"country_id":34,"price":"0.40","low_price":"0.10","success_rate":50,"stock":42,"rate_measured":true}`, true, false},
		{`{"success":1,"country_id":34,"price":0.40,"success_rate":50,"stock":42}`, true, false},
		{`{"success":0,"message":"empty"}`, false, true},
		{`{"success":1,"country_id":34,"price":"0.5","stock":10,"success_rate":104}`, false, false},
		{`{}`, false, false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/request/auto_country" || r.Method != "POST" || r.Header.Get("Authorization") != "" || r.FormValue("service") == "" || len(r.Form) != 1 {
				t.Error("unexpected request")
			}
			fmt.Fprint(w, tc.body)
		}))
		c := New("")
		c.baseURL = srv.URL
		result, err := c.Recommendation(context.Background())
		srv.Close()
		if (err == nil) != tc.valid || errors.Is(err, contract.ErrNotFound) != tc.empty {
			t.Fatal(err)
		}
		if tc.valid && (result.CostUSD != "0.4" || result.Stock != 42 || result.SuccessRate != 50 || result.CountryID != 34) {
			t.Fatal(result)
		}
	}
}
