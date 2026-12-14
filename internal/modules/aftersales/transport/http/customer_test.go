package aftersaleshttp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/modules/aftersales/contract"
	"github.com/dujiao-next/internal/modules/aftersales/domain"
)

func TestCustomerAfterSalesExcludesInternalDetails(t *testing.T) {
	r := &domain.Request{OrderNo: "LOCAL-01", Kind: "supplier", AdminNote: "private", UpstreamStatus: "private", Status: "upstream_pending", ProviderOrderID: "private"}
	opts := &contract.Option{Reason: "supplier_ineligible", Kind: "supplier", ProviderOrderID: "private", Request: r}
	for _, item := range []any{customerRequest(r), customerOptions(opts)} {
		raw, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		for _, marker := range []string{"private", "supplier", "upstream", "admin_note", "provider_order_id"} {
			if strings.Contains(string(raw), marker) {
				t.Errorf("exposed %q: %s", marker, raw)
			}
		}
		if !strings.Contains(string(raw), "confirming") || !strings.Contains(string(raw), "LOCAL-01") {
			t.Fatal("missing public status")
		}
	}
	if view(r).ProviderOrderID != "private" || r.Status != "upstream_pending" {
		t.Fatal("admin record changed")
	}
}
