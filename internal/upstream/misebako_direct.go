package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/dujiao-next/internal/shared/misequote"
)

// Customer credentials exist only in the outgoing HTTPS request, never in refs.
func (m *MisebakoAdapter) CreateDirectQuoteRequest(ctx context.Context, sku string, inputs map[string]string) (string, time.Time, error) {
	if sku == "" || len(inputs) == 0 || len(inputs) > 24 {
		return "", time.Time{}, errors.New("invalid Misebako quote inputs")
	}
	var selection *misequote.CodexSelection
	if sku == misequote.CodexCustomSKU {
		credits, err := misequote.ParseCodexCredits(inputs[misequote.CodexCreditsInput])
		if err != nil || !misequote.ValidateCodexSelection(sku, credits) {
			return "", time.Time{}, errors.New("invalid custom Codex credits")
		}
		selection = &misequote.CodexSelection{Credits: credits, Pricing: misequote.NewCodexPricing()}
	}
	var result struct {
		ID        string    `json:"id"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	err := m.request(ctx, http.MethodPost, "/price-requests", "", map[string]any{"skuId": sku, "quantity": 1, "inputs": inputs}, &result)
	if err != nil {
		return "", time.Time{}, err
	}
	if !miseUUID(result.ID) || !result.ExpiresAt.After(time.Now()) {
		return "", time.Time{}, errors.New("invalid Misebako quote request")
	}
	if selection != nil {
		raw, err := json.Marshal(selection)
		if err != nil {
			return "", time.Time{}, err
		}
		_, stored, err := m.refs.EnsureSupplierRef(m.connection, "direct_codex_request", result.ID, string(raw))
		if err != nil {
			return "", time.Time{}, err
		}
		var saved misequote.CodexSelection
		if json.Unmarshal([]byte(stored), &saved) != nil || !saved.Valid() || saved.Credits != selection.Credits || *saved.Pricing != *selection.Pricing {
			return "", time.Time{}, errors.New("invalid custom Codex request snapshot")
		}
	}
	return result.ID, result.ExpiresAt, nil
}

func (m *MisebakoAdapter) ReadDirectQuoteRequest(ctx context.Context, id string) (*misequote.DirectQuoteStatus, error) {
	if !miseUUID(id) {
		return nil, errors.New("invalid Misebako quote request ID")
	}
	var result struct {
		Status string `json:"status"`
		Code   string `json:"code"`
		Quote  *struct {
			miseQuote
			AccountMask        string `json:"accountMask"`
			EligibilitySummary string `json:"eligibilitySummary"`
		} `json:"quote"`
	}
	if err := m.request(ctx, http.MethodGet, "/price-requests/"+id, "", nil, &result); err != nil {
		return nil, err
	}
	switch result.Status {
	case "pending", "expired":
		return &misequote.DirectQuoteStatus{Status: result.Status}, nil
	case "declined":
		return &misequote.DirectQuoteStatus{Status: result.Status, DeclineCode: misequote.PublicDeclineCode(result.Code)}, nil
	case "quoted":
	default:
		return nil, errors.New("unknown Misebako quote status")
	}
	q := result.Quote
	if q == nil || !miseUUID(q.ID) || q.Quantity != 1 || q.SKUID == "" {
		return nil, errors.New("invalid Misebako direct quote")
	}
	if !q.ExpiresAt.After(time.Now()) {
		return &misequote.DirectQuoteStatus{Status: "expired"}, nil
	}
	if _, err := miseAmount(q.Total, q.Currency); err != nil {
		return nil, err
	}
	var selection *misequote.CodexSelection
	if q.SKUID == misequote.CodexCustomSKU {
		stored, err := m.refs.SupplierRefByKey(m.connection, "direct_codex_request", id)
		if err != nil {
			return nil, err
		}
		selection = &misequote.CodexSelection{}
		if json.Unmarshal([]byte(stored), selection) != nil || !selection.Valid() || q.Currency != "USD" {
			return nil, errors.New("missing or invalid custom Codex request snapshot")
		}
	}
	status := &misequote.DirectQuoteStatus{
		Status:             "quoted",
		AccountMask:        misequote.PublicAccountMask(q.AccountMask),
		EligibilitySummary: misequote.PublicEligibilitySummary(q.EligibilitySummary),
	}
	stored, err := m.refs.SupplierRefByKey(m.connection, "direct_quote_snapshot", q.ID)
	if err != nil {
		return nil, err
	}
	if stored != "" {
		var snapshot misequote.Quote
		if json.Unmarshal([]byte(stored), &snapshot) != nil || snapshot.ConnectionID != m.connection || snapshot.ID != q.ID || snapshot.SKU != q.SKUID || snapshot.Total != q.Total || snapshot.Currency != q.Currency {
			return nil, errors.New("invalid direct quote snapshot")
		}
		if !matchesCodexSelection(snapshot, selection) {
			return nil, errors.New("custom Codex quote snapshot changed")
		}
		if !snapshot.ExpiresAt.After(time.Now()) {
			return &misequote.DirectQuoteStatus{Status: "expired"}, nil
		}
		status.Quote = &snapshot
		return status, nil
	}
	rate, fxExpiry := "", q.ExpiresAt
	if selection != nil {
		rate = selection.Pricing.CNYRate
	} else {
		rate, fxExpiry, err = m.cnyRate(ctx, q.Currency)
		if err != nil {
			return nil, err
		}
	}
	expiry := q.ExpiresAt
	if fxExpiry.Before(expiry) {
		expiry = fxExpiry
	}
	quote := misequote.Quote{ConnectionID: m.connection, ID: q.ID, SKU: q.SKUID, Title: q.Title, Currency: q.Currency, Total: q.Total, ExpiresAt: expiry, CNYRate: rate}
	if selection != nil {
		quote.CodexCredits = selection.Credits
		quote.CodexPricing = selection.Pricing
	}
	raw, err := json.Marshal(quote)
	if err != nil {
		return nil, err
	}
	_, snapshot, err := m.refs.EnsureSupplierRef(m.connection, "direct_quote_snapshot", q.ID, string(raw))
	if err != nil {
		return nil, err
	}
	if json.Unmarshal([]byte(snapshot), &quote) != nil || quote.ID != q.ID || quote.SKU != q.SKUID || quote.Total != q.Total || quote.Currency != q.Currency {
		return nil, errors.New("invalid direct quote snapshot")
	}
	if !matchesCodexSelection(quote, selection) {
		return nil, errors.New("custom Codex quote snapshot changed")
	}
	if !quote.ExpiresAt.After(time.Now()) {
		return &misequote.DirectQuoteStatus{Status: "expired"}, nil
	}
	status.Quote = &quote
	return status, nil
}

func matchesCodexSelection(q misequote.Quote, selection *misequote.CodexSelection) bool {
	return selection == nil || q.CodexCredits == selection.Credits && q.CodexPricing.Valid() &&
		*q.CodexPricing == *selection.Pricing && q.CNYRate == selection.Pricing.CNYRate
}

func (m *MisebakoAdapter) ReadDirectQuote(ctx context.Context, id string) (*misequote.Quote, error) {
	r, err := m.ReadDirectQuoteRequest(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.Status != "quoted" || r.Quote == nil {
		return nil, errors.New("Misebako quote is not ready")
	}
	return r.Quote, nil
}

func (m *MisebakoAdapter) DirectOfferFields(ctx context.Context, sku string) (json.RawMessage, error) {
	catalog, err := m.catalog(ctx)
	if err != nil {
		return nil, err
	}
	for _, o := range catalog.Items {
		if o.ID == sku && o.FulfillmentMode == "DIRECT" && o.Capabilities.QuoteEndpoint == "/price-requests" && !o.PriceUnavailable {
			return o.QuoteFields, nil
		}
	}
	return nil, ErrUpstreamProductUnavailable
}
