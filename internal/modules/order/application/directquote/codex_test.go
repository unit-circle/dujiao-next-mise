package directquote

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	"github.com/dujiao-next/internal/shared/misequote"
)

type codexGatewayFake struct {
	quoteGatewayFake
	started          ordercontract.DirectTarget
	starts           int
	wrongProduct     bool
	changedSelection bool
}

func (f *codexGatewayFake) Resolve(_ context.Context, code, tier string) (ordercontract.DirectTarget, error) {
	if tier != "" {
		return ordercontract.DirectTarget{}, ErrDirectQuote
	}
	target := ordercontract.DirectTarget{ConnectionID: 3, ProductID: 22, SKUID: 50, SKU: misequote.CodexCustomSKU, Fields: []ordercontract.QuoteField{
		{Key: "session", Type: "credential"},
		{Key: misequote.CodexCreditsInput, Type: "integer_step", Min: 250, Max: 250000, Step: 250},
		{Key: "billing_name", Type: "text", Optional: true},
	}}
	if code == misequote.CodexCustomSKU {
		return target, nil
	}
	credits := misequote.CodexFixedCredits(code)
	price := map[int]string{250: "80.00", 500: "150.00", 1000: "300.00", 2000: "580.00", 2500: "710.00"}[credits]
	if price == "" {
		return ordercontract.DirectTarget{}, ErrDirectQuote
	}
	target.SKU = strings.TrimSuffix(code, "-code") + "-direct"
	target.SKUID = uint(credits)
	target.Retail = price
	target.CodexCredits = credits
	target.Fields = []ordercontract.QuoteField{target.Fields[0], target.Fields[2]}
	if f.wrongProduct {
		target.ProductID++
	}
	return target, nil
}

func (f *codexGatewayFake) Start(_ context.Context, target ordercontract.DirectTarget, inputs map[string]string) (string, time.Time, error) {
	f.starts++
	f.started = target
	f.received = inputs
	return "synthetic-codex-request", f.expires, nil
}

func (f *codexGatewayFake) Read(ctx context.Context, target ordercontract.DirectTarget, id string) (*misequote.DirectQuoteStatus, error) {
	status, err := f.quoteGatewayFake.Read(ctx, target, id)
	if err == nil && status.Quote != nil && status.Quote.SKU == misequote.CodexCustomSKU {
		status.Quote.CodexCredits = target.CodexCredits
		status.Quote.CodexPricing = misequote.NewCodexPricing()
		status.Quote.CNYRate = status.Quote.CodexPricing.CNYRate
		if f.changedSelection {
			status.Quote.CodexCredits += 250
		}
	}
	return status, err
}

func newCodexService() (*DirectQuoteService, *codexGatewayFake, *quoteOrderFake) {
	gateway := &codexGatewayFake{quoteGatewayFake: quoteGatewayFake{expires: time.Now().Add(5 * time.Minute), rate: "6.68"}}
	orders := &quoteOrderFake{}
	return NewDirectQuoteService(gateway, orders, strings.Repeat("test-only-", 8)), gateway, orders
}

func codexInput(credits string) ordercontract.DirectQuoteInput {
	return ordercontract.DirectQuoteInput{SKUCode: misequote.CodexCustomSKU, Consent: true, Inputs: map[string]string{"session": "synthetic-sensitive-value", misequote.CodexCreditsInput: credits}}
}

func TestCodexCustomInputUsesRealFixedSKUsAndUnchangedRetail(t *testing.T) {
	for _, tc := range []struct {
		credits int
		retail  string
	}{{250, "80.00"}, {500, "150.00"}, {1000, "300.00"}, {2000, "580.00"}, {2500, "710.00"}} {
		t.Run(strconv.Itoa(tc.credits), func(t *testing.T) {
			service, gateway, orders := newCodexService()
			created, err := service.Create(context.Background(), 10, codexInput(strconv.Itoa(tc.credits)))
			if err != nil {
				t.Fatal(err)
			}
			code, _ := misequote.CodexFixedCode(tc.credits)
			wantSKU := strings.TrimSuffix(code, "-code") + "-direct"
			if gateway.starts != 1 || created.SKU != wantSKU || gateway.started.SKU != wantSKU || gateway.started.SKUID != uint(tc.credits) || created.CodexCredits != tc.credits {
				t.Fatalf("not canonicalized before supplier quote: %+v / %+v", created, gateway.started)
			}
			if _, sent := gateway.received[misequote.CodexCreditsInput]; sent {
				t.Fatal("custom quantity sent to fixed SKU")
			}
			result, err := service.Status(context.Background(), 10, created.Ticket)
			if err != nil || result.Amount != tc.retail || result.CodexCredits != tc.credits || result.SKU != wantSKU {
				t.Fatalf("fixed retail changed: %+v %v", result, err)
			}
			if _, err = service.Order(context.Background(), 10, created.Ticket, "127.0.0.1"); err != nil || orders.binding.Retail != tc.retail || orders.binding.Quote.CodexCredits != tc.credits {
				t.Fatalf("fixed order differs: %+v %v", orders.binding, err)
			}
		})
	}
}

func TestCodexSelectionIsSignedWithoutPersistingCredentials(t *testing.T) {
	service, gateway, _ := newCodexService()
	created, err := service.Create(context.Background(), 10, codexInput(" 750 "))
	if err != nil {
		t.Fatal(err)
	}
	if gateway.received[misequote.CodexCreditsInput] != "750" || created.CodexCredits != 750 || created.SKU != misequote.CodexCustomSKU {
		t.Fatalf("unexpected custom input: %+v", created)
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.Split(unsealForTest(t, service, created.Ticket), ".")[1])
	if err != nil || strings.Contains(string(payload), "synthetic-sensitive-value") {
		t.Fatal("credential in ticket")
	}
	var claims directClaims
	if json.Unmarshal(payload, &claims) != nil || claims.Target.CodexCredits != 750 || !claims.Target.CodexPricing.Valid() || claims.Target.Retail != "" || claims.Target.Fields != nil {
		t.Fatalf("unsafe or missing selection snapshot: %s", payload)
	}
}

func TestCodexCustomQuoteAndOrderShareWholeOrderPricingSnapshot(t *testing.T) {
	service, gateway, orders := newCodexService()
	created, err := service.Create(context.Background(), 10, codexInput("750"))
	if err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(context.Background(), 10, created.Ticket)
	if err != nil || status.Amount != "81.80" || status.Currency != "CNY" || status.CodexCredits != 750 {
		t.Fatalf("incorrect custom quote price: %+v %v", status, err)
	}
	// A connection configuration edit cannot change the accepted version-1 rule.
	gateway.rate = "9"
	if _, err := service.Order(context.Background(), 10, created.Ticket, "127.0.0.1"); err != nil || orders.binding.Retail != "81.80" || orders.binding.Quote.CNYRate != "6.68" || orders.binding.Quote.CodexPricing.AddonCNY != "15.00" {
		t.Fatalf("custom price drifted from the ticket: %+v %v", orders.binding, err)
	}
	gateway.changedSelection = true
	if _, err := service.Order(context.Background(), 10, created.Ticket, "127.0.0.1"); err == nil || orders.calls != 1 {
		t.Fatal("changed credit selection reached order creation")
	}
	parts := strings.Split(unsealForTest(t, service, created.Ticket), ".")
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	parts[1] = base64.RawURLEncoding.EncodeToString([]byte(strings.Replace(string(payload), `"addon_cny":"15.00"`, `"addon_cny":"0.00"`, 1)))
	before := gateway.reads
	if _, err := service.Order(context.Background(), 10, resealForTest(t, service, strings.Join(parts, ".")), "127.0.0.1"); err == nil || gateway.reads != before {
		t.Fatal("tampered pricing snapshot accepted")
	}
}

func TestCodexRejectsInvalidCreditsAndCrossProductCanonicalMappingBeforeQuote(t *testing.T) {
	for _, credits := range []string{"", "249", "251", "250001", "250.0", "+500", "2.5e2"} {
		service, gateway, _ := newCodexService()
		if _, err := service.Create(context.Background(), 10, codexInput(credits)); err == nil || gateway.starts != 0 {
			t.Fatalf("invalid credits %q reached supplier", credits)
		}
	}
	service, gateway, _ := newCodexService()
	gateway.wrongProduct = true
	if _, err := service.Create(context.Background(), 10, codexInput("500")); err == nil || gateway.starts != 0 {
		t.Fatal("cross-product fixed mapping accepted")
	}
}
