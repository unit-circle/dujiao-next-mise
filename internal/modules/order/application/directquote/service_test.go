package directquote

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	teamcontract "github.com/dujiao-next/internal/modules/accountteam/contract"
	"strings"
	"testing"
	"time"

	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/misequote"
)

type quoteGatewayFake struct {
	reads, binds int
	received     map[string]string
	wrongSKU     bool
	expires      time.Time
	rate         string
	status       string
}

func (f *quoteGatewayFake) Resolve(_ context.Context, _ string, tier string) (ordercontract.DirectTarget, error) {
	target := ordercontract.DirectTarget{ConnectionID: 3, ProductID: 18, SKUID: 38, SKU: "chatgpt-plus-us-direct", Retail: "150.00", Fields: []ordercontract.QuoteField{{Key: "session", Label: "Account", Type: "credential"}, {Key: "billing_name", Label: "Name", Optional: true}}}
	if tier != "" {
		var ok bool
		target.SKU, ok = misequote.UpgradeSKU(tier)
		if !ok {
			return ordercontract.DirectTarget{}, ErrDirectQuote
		}
		target.Retail = ""
	}
	return target, nil
}
func (f *quoteGatewayFake) Start(_ context.Context, _ ordercontract.DirectTarget, inputs map[string]string) (string, time.Time, error) {
	f.received = inputs
	return "synthetic-request", f.expires, nil
}
func (f *quoteGatewayFake) Read(_ context.Context, target ordercontract.DirectTarget, _ string) (*misequote.DirectQuoteStatus, error) {
	f.reads++
	if f.status == "declined" {
		return &misequote.DirectQuoteStatus{Status: "declined", DeclineCode: "quote_blocked_region"}, nil
	}
	if f.status == "pending" || f.status == "expired" {
		return &misequote.DirectQuoteStatus{Status: f.status}, nil
	}
	sku := target.SKU
	if f.wrongSKU {
		sku = "different-direct"
	}
	rate := f.rate
	if rate == "" {
		rate = "7"
	}
	return &misequote.DirectQuoteStatus{
		Status: "quoted", AccountMask: "a***@example.test", EligibilitySummary: "Eligible for this synthetic offer",
		Quote: &misequote.Quote{ConnectionID: 3, ID: "synthetic-quote", SKU: sku, Title: "Synthetic product", Currency: "USD", Total: "1000", CNYRate: rate, ExpiresAt: f.expires},
	}, nil
}
func (f *quoteGatewayFake) Bind(target ordercontract.DirectTarget, userID uint, q misequote.Quote) (misequote.Binding, error) {
	f.binds++
	return misequote.Binding{Quote: q, UserID: userID, Retail: target.Retail}, nil
}

type quoteOrderFake struct {
	calls   int
	binding misequote.Binding
}

func (f *quoteOrderFake) PreviewMiseOrder(b misequote.Binding) (*ordercontract.DirectQuoteResult, error) {
	if b.CouponCode == "LOCAL10" {
		return &ordercontract.DirectQuoteResult{Amount: "140.00", OriginalAmount: b.Retail, DiscountAmount: "10.00"}, nil
	}
	return &ordercontract.DirectQuoteResult{Amount: b.Retail, OriginalAmount: b.Retail, DiscountAmount: "0.00"}, nil
}

func TestDirectCouponStaysLocalAndFollowsSignedQuoteToOrder(t *testing.T) {
	g := &quoteGatewayFake{expires: time.Now().Add(5 * time.Minute)}
	o := &quoteOrderFake{}
	s := NewDirectQuoteService(g, o, strings.Repeat("test-only-", 8))
	r, err := s.Create(context.Background(), 10, ordercontract.DirectQuoteInput{CouponCode: " LOCAL10 ", Consent: true, Inputs: map[string]string{"session": "synthetic"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.received) != 1 || g.received["session"] != "synthetic" {
		t.Fatal("local coupon leaked into supplier inputs")
	}
	status, err := s.Status(context.Background(), 10, r.Ticket)
	if err != nil || status.Amount != "140.00" || status.OriginalAmount != "150.00" || status.DiscountAmount != "10.00" {
		t.Fatalf("coupon preview failed: %+v %v", status, err)
	}
	if _, err := s.Order(context.Background(), 10, r.Ticket, ""); err != nil {
		t.Fatal(err)
	}
	if o.binding.CouponCode != "LOCAL10" || o.binding.Retail != "150.00" {
		t.Fatal("coupon or base price lost before order validation")
	}
}

func (f *quoteOrderFake) CreateMiseOrder(b misequote.Binding, _ string) (*orderdomain.Order, error) {
	f.calls++
	f.binding = b
	return &orderdomain.Order{ID: 100, UserID: b.UserID}, nil
}

func (f *quoteOrderFake) CreateMiseBatchOrder(bs []misequote.Binding, _ string) (*orderdomain.Order, error) {
	f.calls += len(bs)
	if len(bs) > 0 {
		f.binding = bs[0]
	}
	children := make([]orderdomain.Order, 0, len(bs))
	for i, b := range bs {
		children = append(children, orderdomain.Order{OrderNo: fmt.Sprintf("MQB-test-%02d", i+1), UserID: b.UserID})
	}
	return &orderdomain.Order{ID: 200, UserID: bs[0].UserID, Children: children}, nil
}

func TestDirectQuoteAuthorizationAndNoCredentialInTicket(t *testing.T) {
	g := &quoteGatewayFake{expires: time.Now().Add(5 * time.Minute)}
	o := &quoteOrderFake{}
	s := NewDirectQuoteService(g, o, strings.Repeat("test-only-", 8))
	r, err := s.Create(context.Background(), 10, ordercontract.DirectQuoteInput{SKUCode: "chatgpt-plus-us-code", Consent: true, Inputs: map[string]string{"session": "synthetic-sensitive-value", "billing_name": ""}})
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := base64.RawURLEncoding.DecodeString(strings.Split(unsealForTest(t, s, r.Ticket), ".")[1])
	if strings.Contains(string(payload), "synthetic-sensitive-value") {
		t.Fatal("credential persisted in ticket")
	}
	if _, ok := g.received["billing_name"]; ok {
		t.Fatal("empty optional input forwarded")
	}
	if _, err = s.Status(context.Background(), 11, r.Ticket); err == nil || g.reads != 0 {
		t.Fatal("another buyer could read quote")
	}
	if _, err = s.Order(context.Background(), 11, r.Ticket, "127.0.0.1"); err == nil || g.binds != 0 || o.calls != 0 {
		t.Fatal("another buyer could buy quote")
	}
	if _, err = s.Status(context.Background(), 10, r.Ticket+"invalid"); err == nil {
		t.Fatal("tampered ticket accepted")
	}
	status, err := s.Status(context.Background(), 10, r.Ticket)
	if err != nil || status.Amount != "150.00" || status.Currency != "CNY" {
		t.Fatalf("retail changed: %+v %v", status, err)
	}
	if _, err = s.Order(context.Background(), 10, r.Ticket, "127.0.0.1"); err != nil || o.calls != 1 || o.binding.Retail != "150.00" {
		t.Fatalf("valid purchase failed: %v", err)
	}
}

func TestDirectQuoteRejectsChangedSKUAndExpiredQuote(t *testing.T) {
	g := &quoteGatewayFake{expires: time.Now().Add(5 * time.Minute)}
	o := &quoteOrderFake{}
	s := NewDirectQuoteService(g, o, strings.Repeat("test-only-", 8))
	r, err := s.Create(context.Background(), 10, ordercontract.DirectQuoteInput{Consent: true, Inputs: map[string]string{"session": "synthetic"}})
	if err != nil {
		t.Fatal(err)
	}
	g.wrongSKU = true
	if _, err = s.Order(context.Background(), 10, r.Ticket, ""); err == nil {
		t.Fatal("mismatched sku accepted")
	}
	g.wrongSKU = false
	g.expires = time.Now().Add(20 * time.Second)
	if _, err = s.Order(context.Background(), 10, r.Ticket, ""); err == nil || o.calls != 0 {
		t.Fatal("near-expired quote accepted")
	}
}

func TestDirectQuoteValidatesProviderFields(t *testing.T) {
	fields := []ordercontract.QuoteField{{Key: "quantity", Type: "integer_step", Min: 250, Max: 2500, Step: 250}, {Key: "region", Type: "select", Options: []string{"US", "PH"}}}
	for _, raw := range []map[string]string{{"quantity": "251", "region": "US"}, {"quantity": "500", "region": "unknown"}, {"quantity": "500", "region": "US", "injected": "bad"}} {
		if _, err := normalizeDirectInputs(fields, raw); err == nil {
			t.Fatalf("invalid inputs accepted: %+v", raw)
		}
	}
	if _, err := normalizeDirectInputs(fields, map[string]string{"quantity": "500", "region": "US"}); err != nil {
		t.Fatal(err)
	}
}

func TestDirectQuoteConditionalBillingInputs(t *testing.T) {
	fields := []ordercontract.QuoteField{
		{Key: "session", Type: "credential"},
		{Key: "billing_address", Type: "select", Options: []string{"Default", "Custom"}, DefaultValue: "Default"},
		{Key: "billing_city", Type: "text", ShowWhen: &ordercontract.QuoteFieldCondition{Key: "billing_address", Value: "Custom"}},
		{Key: "billing_country", Type: "select", Options: []string{"United States"}, DefaultValue: "United States", ShowWhen: &ordercontract.QuoteFieldCondition{Key: "billing_address", Value: "Custom"}},
	}
	for _, tc := range []struct {
		name  string
		raw   map[string]string
		valid bool
		city  string
	}{
		{"default omitted", map[string]string{"session": "synthetic"}, true, ""},
		{"default stale address", map[string]string{"session": "synthetic", "billing_address": "Default", "billing_city": "stale", "billing_country": "invalid"}, true, ""},
		{"custom complete", map[string]string{"session": "synthetic", "billing_address": "Custom", "billing_city": "Portland"}, true, "Portland"},
		{"custom missing", map[string]string{"session": "synthetic", "billing_address": "Custom"}, false, ""},
		{"invalid selector", map[string]string{"session": "synthetic", "billing_address": "Other"}, false, ""},
		{"invalid country", map[string]string{"session": "synthetic", "billing_address": "Custom", "billing_city": "Portland", "billing_country": "Other"}, false, ""},
		{"unknown input", map[string]string{"session": "synthetic", "unknown": "x"}, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := normalizeDirectInputs(fields, tc.raw)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v, error=%v", tc.valid, err)
			}
			if !tc.valid {
				return
			}
			if out["billing_city"] != tc.city {
				t.Fatal("hidden address forwarded or custom address lost")
			}
			if tc.city == "" {
				if _, ok := out["billing_country"]; ok {
					t.Fatal("hidden country forwarded")
				}
			} else if out["billing_country"] != "United States" {
				t.Fatal("default country lost")
			}
		})
	}
	fields[1].ShowWhen = &ordercontract.QuoteFieldCondition{Key: "billing_country", Value: "United States"}
	if _, err := normalizeDirectInputs(fields, map[string]string{"session": "synthetic"}); err == nil {
		t.Fatal("cyclic conditions accepted")
	}
}

func TestDirectQuotePricesUpgradePlansAndPreservesOrdinaryRetail(t *testing.T) {
	for _, tc := range []struct{ tier, want string }{
		{"plus", "76.80"}, {"100", "106.80"}, {"200", "116.80"}, {"500", "196.80"}, {"", "150.00"},
	} {
		t.Run("tier="+tc.tier, func(t *testing.T) {
			g := &quoteGatewayFake{expires: time.Now().Add(5 * time.Minute), rate: "6.68"}
			o := &quoteOrderFake{}
			s := NewDirectQuoteService(g, o, strings.Repeat("test-only-", 8))
			input := ordercontract.DirectQuoteInput{UpgradeTier: tc.tier, Consent: true, Inputs: map[string]string{"session": "synthetic"}}
			if tc.tier == "" {
				input.SKUCode = "chatgpt-plus-us-code"
			}
			r, err := s.Create(context.Background(), 10, input)
			if err != nil {
				t.Fatal(err)
			}
			status, err := s.Status(context.Background(), 10, r.Ticket)
			if err != nil || status.Amount != tc.want || status.Currency != "CNY" {
				t.Fatalf("unexpected customer quote: %+v %v", status, err)
			}
			if _, err := s.Order(context.Background(), 10, r.Ticket, "127.0.0.1"); err != nil || o.calls != 1 || o.binding.Retail != tc.want {
				t.Fatalf("order differs from quoted amount: binding=%+v err=%v", o.binding, err)
			}
		})
	}
}

func TestDirectQuoteDisplaysEligibilityAndBlocksUnquotedOrders(t *testing.T) {
	ctx := context.Background()
	gateway := &quoteGatewayFake{expires: time.Now().Add(5 * time.Minute)}
	orders := &quoteOrderFake{}
	service := NewDirectQuoteService(gateway, orders, strings.Repeat("test-only-", 8))
	started, err := service.Create(ctx, 10, ordercontract.DirectQuoteInput{SKUCode: "chatgpt-plus-us-code", Consent: true, Inputs: map[string]string{"session": "synthetic-value"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"pending", "declined", "expired"} {
		gateway.status = state
		result, err := service.Status(ctx, 10, started.Ticket)
		if err != nil || result.Status != state || result.Amount != "" || result.AccountMask != "" || result.EligibilitySummary != "" {
			t.Fatalf("unexpected %s result: %+v %v", state, result, err)
		}
		if state == "declined" && result.DeclineCode != "quote_blocked_region" {
			t.Fatal("known rejection reason not returned")
		}
		if _, err := service.Order(ctx, 10, started.Ticket, "127.0.0.1"); err == nil {
			t.Fatalf("unexpected order for %s quote", state)
		}
	}
	gateway.status = "quoted"
	result, err := service.Status(ctx, 10, started.Ticket)
	if err != nil || result.Amount != "150.00" || result.AccountMask != "a***@example.test" || result.EligibilitySummary != "Eligible for this synthetic offer" {
		t.Fatalf("unexpected quoted result: %+v %v", result, err)
	}
	if orders.calls != 0 || gateway.binds != 0 {
		t.Fatal("unquoted order was created")
	}
	if _, err := service.Order(ctx, 10, started.Ticket, "127.0.0.1"); err != nil || orders.calls != 1 {
		t.Fatalf("valid quote could not create order: %v", err)
	}
}

type teamAccessFake struct{ allowedTeam, allowedUser uint }

func (f teamAccessFake) CheckPurchaseAccess(_ context.Context, teamID, uid uint) error {
	if teamID != f.allowedTeam || uid != f.allowedUser {
		return teamcontract.ErrForbidden
	}
	return nil
}
func TestDirectQuoteTeamIsVerifiedAndSignedToActor(t *testing.T) {
	g := &quoteGatewayFake{expires: time.Now().Add(5 * time.Minute)}
	o := &quoteOrderFake{}
	s := NewDirectQuoteService(g, o, strings.Repeat("test-only-", 8))
	s.SetTeamAccess(teamAccessFake{7, 10})
	input := ordercontract.DirectQuoteInput{AccountTeamID: 8, SKUCode: "chatgpt-plus-us-code", Consent: true, Inputs: map[string]string{"session": "synthetic-sensitive-value"}}
	if _, e := s.Create(context.Background(), 10, input); !errors.Is(e, teamcontract.ErrForbidden) || g.received != nil {
		t.Fatalf("unverified team reached upstream: %v", e)
	}
	input.AccountTeamID = 7
	r, e := s.Create(context.Background(), 10, input)
	if e != nil {
		t.Fatal(e)
	}
	parts := strings.Split(unsealForTest(t, s, r.Ticket), ".")
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims map[string]any
	if e = json.Unmarshal(payload, &claims); e != nil {
		t.Fatal(e)
	}
	claims["account_team_id"] = 8
	changed, _ := json.Marshal(claims)
	parts[1] = base64.RawURLEncoding.EncodeToString(changed)
	if _, e = s.Order(context.Background(), 10, resealForTest(t, s, strings.Join(parts, ".")), "127.0.0.1"); e == nil || o.calls != 0 {
		t.Fatal("unsigned team retarget accepted")
	}
	if _, e = s.Order(context.Background(), 10, r.Ticket, "127.0.0.1"); e != nil {
		t.Fatal(e)
	}
	if o.binding.AccountTeamID != 7 || o.binding.UserID != 10 {
		t.Fatalf("lost team/actor binding %+v", o.binding)
	}
}

func unsealForTest(t *testing.T, s *DirectQuoteService, ticket string) string {
	t.Helper()
	signed, err := s.openTicket(ticket)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func TestDirectQuoteOpaqueAndBoundedLegacyTickets(t *testing.T) {
	ctx := context.Background()
	g := &quoteGatewayFake{expires: time.Now().Add(5 * time.Minute)}
	s := NewDirectQuoteService(g, &quoteOrderFake{}, strings.Repeat("test-only-", 8))
	r, err := s.Create(ctx, 10, ordercontract.DirectQuoteInput{SKUCode: "chatgpt-plus-us-code", Consent: true, Inputs: map[string]string{"session": "synthetic-sensitive-value"}})
	if err != nil {
		t.Fatal(err)
	}
	opaque, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(r.Ticket, ticketPrefix))
	if err != nil || strings.Contains(string(opaque), "synthetic-request") || strings.Contains(string(opaque), "connection_id") {
		t.Fatal("supplier metadata visible in ticket")
	}
	signed := unsealForTest(t, s, r.Ticket)
	second, err := s.sealTicket(signed)
	if err != nil || second == r.Ticket {
		t.Fatal("missing nonce randomization")
	}
	s.legacyIssuedBefore = time.Now()
	if _, err = s.Status(ctx, 10, signed); err != nil {
		t.Fatal("in-flight quote unavailable", err)
	}
	if _, err = s.Status(ctx, 11, signed); err == nil {
		t.Fatal("legacy buyer mismatch")
	}
	if _, err = s.Status(ctx, 10, signed+"x"); err == nil {
		t.Fatal("legacy signature mismatch")
	}
	s.legacyIssuedBefore = time.Now().Add(-ticketTTL - time.Second)
	if _, err = s.Status(ctx, 10, signed); err == nil {
		t.Fatal("legacy transition window not enforced")
	}
	if _, err = s.Status(ctx, 10, r.Ticket); err != nil {
		t.Fatal("envelope wrongly expired", err)
	}
}

func resealForTest(t *testing.T, s *DirectQuoteService, signed string) string {
	t.Helper()
	ticket, err := s.sealTicket(signed)
	if err != nil {
		t.Fatal(err)
	}
	return ticket
}
