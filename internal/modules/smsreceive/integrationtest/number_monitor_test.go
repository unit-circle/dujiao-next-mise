package integrationtest

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"strings"
	"testing"
	"time"
)

func (p *supplier) Recommendation(context.Context) (*contract.Recommendation, error) {
	if p.suggestion == nil {
		return nil, contract.ErrNotFound
	}
	return p.suggestion, nil
}

func TestAutomaticQuoteFollowsUpstreamAndManualCountry(t *testing.T) {
	f := setup(t, "10")
	ctx := context.Background()
	f.p.prices = []contract.NumberPrice{
		{CountryID: 12, PoolID: 7, CostUSD: "0.05"},
		{CountryID: 52, PoolID: 5, CostUSD: "0.15"},
		{CountryID: 53, PoolID: 6, CostUSD: "0.50"},
		{CountryID: 53, PoolID: 4, CostUSD: "0.20"},
	}
	countries, e := f.s.NumberCountries(ctx)
	if e != nil || len(countries) != 3 || countries[2].PriceCNY != "1.36" {
		t.Fatal(countries, e)
	}
	if _, e = f.s.QuoteNumber(ctx, 7, 0); !errors.Is(e, contract.ErrNotFound) {
		t.Fatal("no recommendation must not fall back", e)
	}
	measured := false
	f.p.suggestion = &contract.Recommendation{CountryID: 53, CostUSD: "0.5", Stock: 789, SuccessRate: 76.5, Measured: &measured}
	q, e := f.s.QuoteNumber(ctx, 7, 0)
	if e != nil || q.CountryID != 53 || q.PoolID != 6 || q.PriceCNY != "3.40" || q.SuccessRate == nil || *q.SuccessRate != 76.5 || q.Stock == nil || *q.Stock != 789 || q.RateMeasured == nil || *q.RateMeasured {
		t.Fatal(q, e)
	}
	raw, _ := json.Marshal(q)
	if strings.Contains(string(raw), "cost_usd") || strings.Contains(string(raw), "pool_id") {
		t.Fatal("private fields leaked")
	}
	f.p.suggestion.CostUSD = "0.45"
	if _, e = f.s.QuoteNumber(ctx, 7, 0); !errors.Is(e, contract.ErrNotFound) {
		t.Fatal("changed price accepted", e)
	}
	f.p.suggestion = &contract.Recommendation{CountryID: 12, CostUSD: "0.05", Stock: 1}
	q, e = f.s.QuoteNumber(ctx, 7, 0)
	if e != nil || q.PriceCNY != "0.34" {
		t.Fatal(q, e)
	}
	manual, e := f.s.QuoteNumber(ctx, 7, 53)
	if e != nil || manual.Stock != nil || manual.PriceCNY != "1.36" {
		t.Fatal(manual, e)
	}
	if _, e = f.s.QuoteNumber(ctx, 7, -1); !errors.Is(e, contract.ErrInvalid) {
		t.Fatal(e)
	}
	if f.p.calls.Load() != 0 {
		t.Fatal("unexpected purchase")
	}
	f.balance(t, "10")
}

func TestMonitorMatchesProviderAndChecksWithoutMovingMoney(t *testing.T) {
	f := setup(t, "10")
	o := f.buy(t)
	report, e := f.s.MonitorNumbers(contract.NumberFilter{Search: "upstream-private"})
	if e != nil || report.Total != 1 || report.StatusCounts["waiting"] != 1 {
		t.Fatal(report, e)
	}
	row := report.Items[0]
	if row.ID != o.ID || row.ProviderID != "upstream-private" || row.ActualCostUSD != "0.05" || row.CheckState != "matched" {
		t.Fatal(row)
	}
	userJSON, _ := json.Marshal(o)
	for _, private := range []string{"upstream-private", "actual_cost_usd", "quoted_cost_usd", "provider_status"} {
		if strings.Contains(string(userJSON), private) {
			t.Fatal("private provider data leaked", string(userJSON))
		}
	}
	report, e = f.s.MonitorNumbers(contract.NumberFilter{Search: "wrong"})
	if e != nil || report.Total != 0 {
		t.Fatal(report, e)
	}
	report, e = f.s.MonitorNumbers(contract.NumberFilter{Status: "received"})
	if e != nil || report.Total != 0 {
		t.Fatal(report, e)
	}
	f.now = f.now.Add(31 * time.Second)
	f.p.status = "refunded"
	checked, e := f.s.AdminCheckNumber(context.Background(), 1, o.ID)
	if e != nil || checked.CheckState != "mismatch" || checked.ProviderStatus != "refunded" || checked.Status != "waiting" {
		t.Fatal(checked, e)
	}
	f.balance(t, "9.66")
	if f.p.calls.Load() != 1 || f.p.cancels.Load() != 0 {
		t.Fatal("admin check mutated provider")
	}
	count := f.p.checks.Load()
	if _, e = f.s.AdminCheckNumber(context.Background(), 1, o.ID); e != nil {
		t.Fatal(e)
	}
	if f.p.checks.Load() != count {
		t.Fatal("repeated check not throttled")
	}
	f.now = f.now.Add(11 * time.Second)
	f.p.checkErr = errors.New("fixture transport failure")
	checked, e = f.s.AdminCheckNumber(context.Background(), 1, o.ID)
	if e != nil || checked.CheckState != "unconfirmed" {
		t.Fatal(checked, e)
	}
	if _, e = f.s.AdminCheckNumber(context.Background(), 0, o.ID); !errors.Is(e, contract.ErrInvalid) {
		t.Fatal("missing admin accepted")
	}
	f.p.checkErr = nil
	f.now = f.now.Add(31 * time.Second)
	if _, e = f.s.RefreshNumber(context.Background(), 7, o.ID, false); e != nil {
		t.Fatal(e)
	}
	f.balance(t, "10")
	report, e = f.s.MonitorNumbers(contract.NumberFilter{Status: "refunded"})
	if e != nil || report.Total != 1 || report.Items[0].CheckState != "matched" {
		t.Fatal(report, e)
	}
}

func TestCancellationLockRetriesAndRefundsOnlyOnce(t *testing.T) {
	f := setup(t, "10")
	o := f.buy(t)
	f.p.cancelErr = errors.New("temporarily locked")
	v, e := f.s.RefreshNumber(context.Background(), 7, o.ID, true)
	if e != nil || !v.CancelRequested || v.Status != "waiting" || v.ProviderError == "" {
		t.Fatal(v, e)
	}
	f.balance(t, "9.66")
	f.p.cancelErr = nil
	f.now = f.now.Add(31 * time.Second)
	if e = f.s.ReconcileNumbers(context.Background(), 20); e != nil {
		t.Fatal(e)
	}
	f.balance(t, "10")
	if _, e = f.s.RefreshNumber(context.Background(), 7, o.ID, true); e != nil {
		t.Fatal(e)
	}
	f.balance(t, "10")
	if f.p.cancels.Load() != 2 || f.p.calls.Load() != 1 {
		t.Fatal("extra upstream operations")
	}
}
