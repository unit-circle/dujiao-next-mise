package upstream

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// SupplierRefundAdapter is optional: cancellation and supplier refunds have
// different semantics. Reading this metadata never retrieves delivered codes.
type SupplierRefundAdapter interface {
	GetSupplierRefund(context.Context, uint) (*SupplierRefundDetail, error)
	RequestSupplierRefund(context.Context, uint, string) (*SupplierRefundDetail, error)
}

type SupplierRefundDetail struct {
	QuoteID, SKU, TotalMinor, Currency, ClosureReason string
	Quantity                                          int
	OrderID                                           uint
	OrderNo                                           string
	State                                             string
	OrderStatus                                       string
	FulfillmentMode                                   string
	External                                          bool
	RefundUntil                                       *time.Time
	RefundClosedAt                                    *time.Time
}

func (m *MisebakoAdapter) GetSupplierRefund(ctx context.Context, id uint) (*SupplierRefundDetail, error) {
	return m.supplierRefund(ctx, id, "")
}

// The caller must durably claim one attempt before this method. The public
// API does not specify refund retry semantics; never retry POST automatically.
func (m *MisebakoAdapter) RequestSupplierRefund(ctx context.Context, id uint, requestKey string) (*SupplierRefundDetail, error) {
	if strings.TrimSpace(requestKey) == "" || len(requestKey) > 200 {
		return nil, errors.New("invalid supplier refund request key")
	}
	return m.supplierRefund(ctx, id, requestKey)
}

func (m *MisebakoAdapter) supplierRefund(ctx context.Context, id uint, requestKey string) (*SupplierRefundDetail, error) {
	reference, err := m.refs.SupplierRefByID(m.connection, "order", id)
	if err != nil {
		return nil, err
	}
	if !miseUUID(reference) {
		return nil, errors.New("unknown Misebako order")
	}
	path, method, key := "/orders/"+reference, http.MethodGet, ""
	if requestKey != "" {
		path += "/refund"
		method = http.MethodPost
		key = fmt.Sprintf("dujiao-refund-%x", sha256.Sum256([]byte(fmt.Sprintf("%d/%s/%s", m.connection, reference, requestKey))))
	}
	var order miseOrder
	if err := m.request(ctx, method, path, key, nil, &order); err != nil {
		return nil, err
	}
	if order.ID != reference {
		return nil, errors.New("Misebako order ID mismatch")
	}
	if _, err := miseStatus(order.Status); err != nil {
		return nil, err
	}
	switch order.RefundState {
	case "NONE", "REQUESTED", "APPROVED", "DECLINED":
	default:
		return nil, errors.New("unknown Misebako refund state")
	}
	// Never propagate provider text, which may contain account information.
	reason := "undelivered"
	switch strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(order.Reason), "."))) {
	case "this account is not eligible for this product", "account_not_eligible", "account_ineligible", "supplier_account_ineligible":
		reason = "ineligible"
	}
	return &SupplierRefundDetail{QuoteID: order.QuoteID, SKU: order.SKUID, TotalMinor: order.Total,
		Currency: order.Currency, Quantity: order.Quantity, ClosureReason: reason, OrderID: id, OrderNo: reference, State: order.RefundState,
		OrderStatus: order.Status, FulfillmentMode: order.FulfillmentMode, External: order.External,
		RefundUntil: order.RefundUntil, RefundClosedAt: order.RefundClosedAt}, nil
}
