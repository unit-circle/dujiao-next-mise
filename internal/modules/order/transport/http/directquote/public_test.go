package directquotehttp

import (
	"encoding/json"
	"strings"
	"testing"

	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
)

func TestPublicQuotesAndDeliveryExposeOnlyCustomerFields(t *testing.T) {
	fields, ok := publicFields([]ordercontract.QuoteField{{Key: "billing_name", Label: "Name", Description: "Go to https://private.example.test", Type: "text"}})
	if !ok || len(fields) != 1 || fields[0].Label != "Name" || fields[0].Description != "" {
		t.Fatal("public fields unsafe")
	}
	rawQuote := &ordercontract.DirectQuoteResult{SKU: "private", Status: "quoted", Title: "GetCodex Plus", Amount: "120.00", Currency: "CNY", EligibilitySummary: "GetCodex Plus #FA3722A1", AccountMask: "a***@example.test"}
	quote := publicQuote(rawQuote)
	if quote.Amount != "120.00" || quote.Currency != "CNY" || quote.AccountMask != "a***@example.test" {
		t.Fatal("lost public quote fields")
	}
	rawDelivery := &ordercontract.DirectDelivery{Available: true, Status: "WAITING", NeedsInput: &ordercontract.DirectInputUpdate{FieldKey: "billing_name", Label: "Name", Reason: "private", Hint: "https://private.example.test"}}
	delivery := publicDelivery(rawDelivery)
	if delivery.NeedsInput == nil || delivery.NeedsInput.Label != "Name" {
		t.Fatal("lost public delivery fields")
	}
	rawDelivery.Status = "RELEASED"
	if closed := publicDelivery(rawDelivery); closed.NeedsInput != nil || closed.Status != "RELEASED" {
		t.Fatal("closed order requested input")
	}
	out, err := json.Marshal([]any{quote, delivery})
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"private", "FA3722A1", "GetCodex", "sku", "title", "reason", "hint", "http:"} {
		if strings.Contains(string(out), marker) {
			t.Errorf("exposed %q: %s", marker, out)
		}
	}
}
