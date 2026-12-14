package upstream

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type miseQuote struct {
	ID        string    `json:"id"`
	SKUID     string    `json:"skuId"`
	Title     string    `json:"title"`
	Quantity  int       `json:"quantity"`
	UnitMinor string    `json:"unitMinor"`
	Total     string    `json:"total"`
	Currency  string    `json:"currency"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type miseOrder struct {
	Reason          string     `json:"reason"`
	ID              string     `json:"id"`
	QuoteID         string     `json:"quoteId"`
	SKUID           string     `json:"skuId"`
	Quantity        int        `json:"quantity"`
	Total           string     `json:"total"`
	Currency        string     `json:"currency"`
	Status          string     `json:"status"`
	FulfillmentMode string     `json:"fulfillmentMode"`
	External        bool       `json:"external"`
	RefundState     string     `json:"refundState"`
	RefundUntil     *time.Time `json:"refundUntil"`
	RefundClosedAt  *time.Time `json:"refundClosedAt"`
}

func miseUUID(id string) bool { _, err := uuid.Parse(id); return err == nil }

// This key matches the deployed integration and is stable across process restarts.
func miseOrderKey(connection uint, orderNo string) string {
	return fmt.Sprintf("dujiao-%x", sha256.Sum256([]byte(fmt.Sprintf("%d/%s", connection, orderNo))))
}

func (m *MisebakoAdapter) quoteFor(ctx context.Context, key, sku string, quantity int) (string, error) {
	old, err := m.refs.SupplierRefByKey(m.connection, "quote", key)
	if err != nil {
		return "", err
	}
	if old != "" {
		if !miseUUID(old) {
			return "", errors.New("invalid stored Misebako quote")
		}
		return old, nil
	}
	catalog, err := m.catalog(ctx)
	if err != nil {
		return "", err
	}
	var offer *miseOffer
	for i := range catalog.Items {
		if catalog.Items[i].ID == sku {
			offer = &catalog.Items[i]
			break
		}
	}
	if offer == nil || offer.PricingMode != "FIXED" || offer.UnitMinor == nil || offer.PriceUnavailable || offer.Capabilities.QuoteEndpoint != "/quotes" {
		return "", ErrUpstreamProductUnavailable
	}
	if quantity < max(1, offer.Capabilities.MinQuantity) || quantity > offer.Capabilities.MaxQuantity {
		return "", errors.New("invalid Misebako quantity")
	}
	var q miseQuote
	if err = m.request(ctx, http.MethodPost, "/quotes", "", map[string]any{"skuId": sku, "quantity": quantity}, &q); err != nil {
		return "", err
	}
	if !miseUUID(q.ID) || q.SKUID != sku || q.Quantity != quantity || q.Currency != catalog.Currency || !q.ExpiresAt.After(time.Now()) {
		return "", errors.New("Misebako quote does not match request")
	}
	unit, err := decimal.NewFromString(*offer.UnitMinor)
	if err != nil {
		return "", err
	}
	if q.UnitMinor != *offer.UnitMinor || q.Total != unit.Mul(decimal.NewFromInt(int64(quantity))).StringFixed(0) {
		return "", errors.New("Misebako quote price changed")
	}
	if _, err = miseAmount(q.Total, q.Currency); err != nil {
		return "", err
	}
	// Concurrent retries may produce different free quotes. Persist one winner
	// before any purchase, so every order attempt uses exactly the same body.
	_, winner, err := m.refs.EnsureSupplierRef(m.connection, "quote", key, q.ID)
	return winner, err
}

func (m *MisebakoAdapter) CreateOrder(ctx context.Context, req CreateUpstreamOrderReq) (*CreateUpstreamOrderResp, error) {
	invalid := func() (*CreateUpstreamOrderResp, error) {
		return &CreateUpstreamOrderResp{ErrorCode: "invalid_request"}, nil
	}
	if req.SKUID == 0 || req.Quantity < 1 || req.Quantity > 100 || strings.TrimSpace(req.DownstreamOrderNo) == "" {
		return invalid()
	}
	sku, err := m.refs.SupplierRefByID(m.connection, "sku", req.SKUID)
	if err != nil {
		return nil, err
	}
	if sku == "" {
		return invalid()
	}
	key := miseOrderKey(m.connection, req.DownstreamOrderNo)
	var quote string
	if raw, ok := req.ManualFormData["mise_quote_id"]; ok {
		quote, _ = raw.(string)
		// Only an authenticated, server-bound quote is accepted; browser-provided
		// manual fields cannot authorize a provider purchase.
		bound, readErr := m.refs.SupplierRefByKey(m.connection, "bound_quote", quote)
		if readErr != nil {
			return nil, readErr
		}
		if !miseUUID(quote) || bound != req.DownstreamOrderNo || req.Quantity != 1 {
			return invalid()
		}
	} else {
		quote, err = m.quoteFor(ctx, key, sku, req.Quantity)
		if err != nil {
			return nil, err
		}
	}
	var order miseOrder
	if err = m.request(ctx, http.MethodPost, "/orders", key, map[string]string{"quoteId": quote}, &order); err != nil {
		var apiErr *miseError
		if errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500 && apiErr.Status != 408 && apiErr.Status != 429 {
			return &CreateUpstreamOrderResp{ErrorCode: "invalid_request", ErrorMessage: apiErr.Error()}, nil
		}
		return nil, err
	}
	if !miseUUID(order.ID) || order.QuoteID != quote || order.SKUID != sku || order.Quantity != req.Quantity {
		return nil, errors.New("Misebako order does not match request")
	}
	amount, err := miseAmount(order.Total, order.Currency)
	if err != nil {
		return nil, err
	}
	id, err := m.reference("order", order.ID)
	if err != nil {
		return nil, err
	}
	status, err := miseStatus(order.Status)
	if err != nil {
		return nil, err
	}
	return &CreateUpstreamOrderResp{OK: true, OrderID: id, OrderNo: order.ID, Status: status, Amount: amount, Currency: order.Currency}, nil
}

func miseStatus(status string) (string, error) {
	switch status {
	case "PENDING", "WAITING":
		return "fulfilling", nil
	case "DELIVERED":
		return "delivered", nil
	case "RELEASED":
		return "canceled", nil
	case "REFUNDED":
		return "refunded", nil
	}
	return "", errors.New("unknown Misebako order status")
}

func (m *MisebakoAdapter) GetOrder(ctx context.Context, id uint) (*UpstreamOrderDetail, error) {
	uuid, err := m.refs.SupplierRefByID(m.connection, "order", id)
	if err != nil {
		return nil, err
	}
	if !miseUUID(uuid) {
		return nil, errors.New("unknown Misebako order")
	}
	var order miseOrder
	if err = m.request(ctx, http.MethodGet, "/orders/"+uuid, "", nil, &order); err != nil {
		return nil, err
	}
	if order.ID != uuid {
		return nil, errors.New("Misebako order ID mismatch")
	}
	status, err := miseStatus(order.Status)
	if err != nil {
		return nil, err
	}
	amount, err := miseAmount(order.Total, order.Currency)
	if err != nil {
		return nil, err
	}
	detail := &UpstreamOrderDetail{OrderID: id, OrderNo: uuid, Status: status, Amount: amount, Currency: order.Currency}
	detail.RefundState, detail.RefundUntil, detail.RefundClosedAt = order.RefundState, order.RefundUntil, order.RefundClosedAt
	if status == "refunded" {
		detail.RefundedAmount = amount
	}
	if status == "delivered" {
		if order.FulfillmentMode == "REDEEM_CODE" {
			var delivery struct {
				OrderID string   `json:"orderId"`
				Items   []string `json:"items"`
			}
			if err = m.request(ctx, http.MethodGet, "/orders/"+uuid+"/delivery", "", nil, &delivery); err != nil {
				return nil, err
			}
			if delivery.OrderID != uuid || len(delivery.Items) == 0 {
				return nil, errors.New("incomplete Misebako delivery")
			}
			detail.Fulfillment = &UpstreamFulfillment{Type: "auto", Status: "delivered", Payload: strings.Join(delivery.Items, "\n")}
		} else if order.FulfillmentMode == "DIRECT" || order.FulfillmentMode == "MANUAL" {
			detail.Fulfillment = &UpstreamFulfillment{Type: "manual", Status: "delivered"}
		} else {
			return nil, errors.New("unknown Misebako fulfillment mode")
		}
	}
	return detail, nil
}

func (m *MisebakoAdapter) CancelOrder(ctx context.Context, id uint) error {
	uuid, err := m.refs.SupplierRefByID(m.connection, "order", id)
	if err != nil {
		return err
	}
	if !miseUUID(uuid) {
		return errors.New("unknown Misebako order")
	}
	var result struct {
		ID              string `json:"id"`
		Status          string `json:"status"`
		CancelRequested bool   `json:"cancelRequested"`
	}
	if err = m.request(ctx, http.MethodPost, "/orders/"+uuid+"/cancel", "", nil, &result); err != nil {
		var apiErr *miseError
		if errors.As(err, &apiErr) && apiErr.Status == 409 {
			return ErrUpstreamCancelNotAllowed
		}
		return err
	}
	// A cancellation request is not proof of a completed cancellation/refund.
	if result.ID != uuid {
		return errors.New("Misebako cancellation ID mismatch")
	}
	if result.Status != "RELEASED" && result.Status != "REFUNDED" {
		return errors.New("Misebako cancellation awaiting confirmation")
	}
	return nil
}
