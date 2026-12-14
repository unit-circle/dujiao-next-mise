package upstreamgateway

import (
	"context"
	"errors"
	"fmt"

	procurementcontract "github.com/dujiao-next/internal/modules/procurement/contract"
	siteconnectiondomain "github.com/dujiao-next/internal/modules/siteconnection/domain"
	"github.com/dujiao-next/internal/upstream"
)

type Provider interface {
	GetByID(id uint) (*siteconnectiondomain.Connection, error)
	GetAdapter(connection *siteconnectiondomain.Connection) (upstream.Adapter, error)
}

type Gateway struct {
	provider Provider
}

var _ procurementcontract.ConnectionProvider = (*Gateway)(nil)

func New(provider Provider) *Gateway {
	if provider == nil {
		panic("procurement upstream gateway: provider is nil")
	}
	return &Gateway{provider: provider}
}

func (g *Gateway) Open(connectionID uint) (procurementcontract.UpstreamConnection, error) {
	connection, err := g.provider.GetByID(connectionID)
	if err != nil || connection == nil {
		return nil, err
	}
	adapter, err := g.provider.GetAdapter(connection)
	if err != nil {
		return nil, err
	}
	return &session{connection: connection, adapter: adapter}, nil
}

type session struct {
	connection *siteconnectiondomain.Connection
	adapter    upstream.Adapter
}

func (g *Gateway) ProcurementExchangeRate(connectionID uint) (string, error) {
	conn, err := g.provider.GetByID(connectionID)
	if err != nil {
		return "", err
	}
	if conn == nil {
		return "", procurementcontract.ErrNotFound
	}
	if conn.Protocol == "misebako" {
		if conn.MiseCNYRate.IsPositive() {
			return conn.MiseCNYRate.String(), nil
		}
		return "6.68", nil
	}
	if conn.ExchangeRate.IsPositive() {
		return conn.ExchangeRate.String(), nil
	}
	return "1", nil
}

var _ procurementcontract.UpstreamConnection = (*session)(nil)

func (s *session) CallbackURL() string    { return s.connection.CallbackURL }
func (s *session) RetryMax() int          { return s.connection.RetryMax }
func (s *session) RetryIntervals() string { return s.connection.RetryIntervals }

func (s *session) CreateOrder(ctx context.Context, request procurementcontract.CreateOrderRequest) (*procurementcontract.CreateOrderResult, error) {
	result, err := s.adapter.CreateOrder(ctx, upstream.CreateUpstreamOrderReq{
		SKUID: request.SKUID, Quantity: request.Quantity, ManualFormData: request.ManualFormData,
		DownstreamOrderNo: request.DownstreamOrderNo, TraceID: request.TraceID, CallbackURL: request.CallbackURL,
	})
	if err != nil {
		return nil, err
	}
	return &procurementcontract.CreateOrderResult{
		OK: result.OK, OrderID: result.OrderID, OrderNo: result.OrderNo,
		Status: result.Status, Amount: result.Amount, Currency: result.Currency,
		ErrorCode: result.ErrorCode, ErrorMessage: result.ErrorMessage,
	}, nil
}

func (s *session) GetOrder(ctx context.Context, orderID uint) (*procurementcontract.UpstreamOrder, error) {
	detail, err := s.adapter.GetOrder(ctx, orderID)
	if err != nil {
		return nil, err
	}
	result := &procurementcontract.UpstreamOrder{
		OrderID: detail.OrderID, OrderNo: detail.OrderNo, Status: detail.Status,
		Amount: detail.Amount, RefundedAmount: detail.RefundedAmount,
		Currency: detail.Currency, RefundRecords: detail.RefundRecords,
		RefundState: detail.RefundState, RefundUntil: detail.RefundUntil, RefundClosedAt: detail.RefundClosedAt,
	}
	if detail.Fulfillment != nil {
		result.Fulfillment = fromUpstreamFulfillment(detail.Fulfillment)
	}
	return result, nil
}

func (s *session) GetSupplierRefund(ctx context.Context, id uint) (*procurementcontract.SupplierRefundOrder, error) {
	a, ok := s.adapter.(upstream.SupplierRefundAdapter)
	if !ok {
		return nil, procurementcontract.ErrSupplierRefundUnsupported
	}
	detail, err := a.GetSupplierRefund(ctx, id)
	if err != nil {
		return nil, err
	}
	return mapSupplierRefund(detail), nil
}

func (s *session) RequestSupplierRefund(ctx context.Context, id uint, key string) (*procurementcontract.SupplierRefundOrder, error) {
	a, ok := s.adapter.(upstream.SupplierRefundAdapter)
	if !ok {
		return nil, procurementcontract.ErrSupplierRefundUnsupported
	}
	detail, err := a.RequestSupplierRefund(ctx, id, key)
	if err != nil {
		return nil, err
	}
	return mapSupplierRefund(detail), nil
}

func mapSupplierRefund(d *upstream.SupplierRefundDetail) *procurementcontract.SupplierRefundOrder {
	if d == nil {
		return nil
	}
	return &procurementcontract.SupplierRefundOrder{QuoteID: d.QuoteID, SKU: d.SKU, TotalMinor: d.TotalMinor,
		Currency: d.Currency, Quantity: d.Quantity, ClosureReason: d.ClosureReason, OrderID: d.OrderID, OrderNo: d.OrderNo,
		State: d.State, OrderStatus: d.OrderStatus, FulfillmentMode: d.FulfillmentMode, External: d.External,
		RefundUntil: d.RefundUntil, RefundClosedAt: d.RefundClosedAt}
}

func (s *session) CancelOrder(ctx context.Context, orderID uint) error {
	err := s.adapter.CancelOrder(ctx, orderID)
	if errors.Is(err, upstream.ErrUpstreamCancelNotAllowed) {
		return fmt.Errorf("%w: %v", procurementcontract.ErrUpstreamCancelRefused, err)
	}
	return err
}

func fromUpstreamFulfillment(value *upstream.UpstreamFulfillment) *procurementcontract.Fulfillment {
	if value == nil {
		return nil
	}
	return &procurementcontract.Fulfillment{
		Type: value.Type, Status: value.Status, Payload: value.Payload,
		DeliveryData: value.DeliveryData, DeliveredAt: value.DeliveredAt,
	}
}
