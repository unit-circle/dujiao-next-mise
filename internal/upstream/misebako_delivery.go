package upstream

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/dujiao-next/internal/shared/misequote"
)

type MiseInputUpdate struct {
	FieldKey string `json:"fieldKey"`
	Label    string `json:"label,omitempty"`
	Hint     string `json:"hint,omitempty"`
	Reason   string `json:"reason,omitempty"`
}
type MiseDirectDelivery struct {
	ID              string           `json:"id"`
	QuoteID         string           `json:"quoteId"`
	Status          string           `json:"status"`
	FulfillmentMode string           `json:"fulfillmentMode"`
	NeedsInput      *MiseInputUpdate `json:"needsInput,omitempty"`
	InputUpdate     *MiseInputUpdate `json:"inputUpdate,omitempty"`
}

var miseFieldPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

func (m *MisebakoAdapter) DirectDelivery(ctx context.Context, id, quoteID string) (*MiseDirectDelivery, error) {
	if !miseUUID(id) || !miseUUID(quoteID) {
		return nil, errors.New("invalid direct order")
	}
	var d MiseDirectDelivery
	if err := m.request(ctx, http.MethodGet, "/orders/"+id+"?locale=zh-CN", "", nil, &d); err != nil {
		return nil, err
	}
	if d.ID != id || d.QuoteID != quoteID || d.FulfillmentMode != "DIRECT" {
		return nil, errors.New("direct order mismatch")
	}
	if _, err := miseStatus(d.Status); err != nil {
		return nil, err
	}
	if d.Status != "PENDING" && d.Status != "WAITING" {
		d.NeedsInput = nil
		d.InputUpdate = nil
	}
	return &d, nil
}

func (m *MisebakoAdapter) UpdateDirectInput(ctx context.Context, id, quoteID, field, value string) (*MiseDirectDelivery, error) {
	if field == misequote.CodexCreditsInput || !miseFieldPattern.MatchString(field) || strings.TrimSpace(value) == "" || len(value) > 131072 {
		return nil, errors.New("invalid direct input")
	}
	d, err := m.DirectDelivery(ctx, id, quoteID)
	if err != nil {
		return nil, err
	}
	allowed := (d.NeedsInput != nil && d.NeedsInput.FieldKey == field) || (d.InputUpdate != nil && d.InputUpdate.FieldKey == field)
	if !allowed {
		return nil, errors.New("input replacement unavailable")
	}
	var result MiseDirectDelivery
	if err = m.request(ctx, http.MethodPost, "/orders/"+id+"/credentials", "", map[string]string{"fieldKey": field, "value": value}, &result); err != nil {
		return nil, err
	}
	if result.ID != id || result.QuoteID != quoteID {
		return nil, errors.New("input update order mismatch")
	}
	// Only the same order is updated; no quote or purchase call is made here.
	return m.DirectDelivery(ctx, id, quoteID)
}
