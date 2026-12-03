package upstream

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestMiseQuoteEligibilityMetadataIsValidatedAndNotStored(t *testing.T) {
	const safeMask = "a***@example.test"
	const safeSummary = "Eligible for the synthetic offer"
	attempts := 0
	adapter, refs := newMiseTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/price-requests/"+testOrderID {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		attempts++
		var output map[string]any
		switch attempts {
		case 1:
			output = map[string]any{"status": "pending"}
		case 2:
			output = map[string]any{"status": "declined", "code": "quote_blocked_region"}
		case 3:
			output = map[string]any{"status": "declined", "code": "sensitive detail: test-only-value"}
		case 4:
			output = map[string]any{"status": "expired"}
		default:
			mask, summary := safeMask, safeSummary
			if attempts == 6 {
				mask, summary = "raw-account@example.test", "Bearer synthetic-test-secret"
			}
			output = map[string]any{"status": "quoted", "quote": map[string]any{
				"id": testQuoteID, "skuId": "test-direct", "quantity": 1, "total": "1234", "currency": "CNY",
				"expiresAt": time.Now().Add(5 * time.Minute).UTC(), "accountMask": mask, "eligibilitySummary": summary,
			}}
		}
		_ = json.NewEncoder(w).Encode(output)
	})

	scenarios := []struct {
		status, code, mask, summary string
	}{
		{"pending", "", "", ""},
		{"declined", "quote_blocked_region", "", ""},
		{"declined", "", "", ""},
		{"expired", "", "", ""},
		{"quoted", "", safeMask, safeSummary},
		{"quoted", "", "", ""},
	}
	for _, scenario := range scenarios {
		result, err := adapter.ReadDirectQuoteRequest(context.Background(), testOrderID)
		if err != nil || result.Status != scenario.status || result.DeclineCode != scenario.code || result.AccountMask != scenario.mask || result.EligibilitySummary != scenario.summary {
			t.Fatalf("unexpected quote result for %s: %+v %v", scenario.status, result, err)
		}
		if (result.Quote != nil) != (scenario.status == "quoted") {
			t.Fatalf("amount present on invalid quote: %+v", result)
		}
	}
	snapshot, err := refs.SupplierRefByKey(3, "direct_quote_snapshot", testQuoteID)
	if err != nil || snapshot == "" || strings.Contains(snapshot, safeMask) ||
		strings.Contains(snapshot, safeSummary) || strings.Contains(snapshot, "raw-account") ||
		strings.Contains(snapshot, "synthetic-test-secret") {
		t.Fatal("eligibility details reached persisted pricing")
	}
}
