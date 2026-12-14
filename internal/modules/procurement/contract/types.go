package contract

import (
	"context"
	"time"

	procurementdomain "github.com/dujiao-next/internal/modules/procurement/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

type ListFilter struct {
	ConnectionID    uint
	Status          string
	LocalOrderNo    string
	UpstreamOrderNo string
	CreatedFrom     *time.Time
	CreatedTo       *time.Time
	Page            int
	PageSize        int
}

type Fulfillment struct {
	Type         string
	Status       string
	Payload      string
	DeliveryData jsonmap.JSON
	DeliveredAt  *time.Time
}

type CreateOrderRequest struct {
	SKUID             uint
	Quantity          int
	ManualFormData    jsonmap.JSON
	DownstreamOrderNo string
	TraceID           string
	CallbackURL       string
}

type CreateOrderResult struct {
	OK           bool
	OrderID      uint
	OrderNo      string
	Status       string
	Amount       string
	Currency     string
	ErrorCode    string
	ErrorMessage string
}

type UpstreamOrder struct {
	OrderID        uint
	OrderNo        string
	Status         string
	Amount         string
	RefundedAmount string
	Currency       string
	Fulfillment    *Fulfillment
	RefundRecords  []jsonmap.JSON
	RefundState    string
	RefundUntil    *time.Time
	RefundClosedAt *time.Time
}

// SupplierRefundStatus contains no upstream cost, credentials or delivered codes.
// AdminReferences is deliberately excluded from ordinary JSON serialization.
type SupplierRefundStatus struct {
	Supported       bool                      `json:"supported"`
	Eligible        bool                      `json:"eligible"`
	State           string                    `json:"state"`
	OrderStatus     string                    `json:"order_status"`
	RefundUntil     *time.Time                `json:"refund_until,omitempty"`
	RefundClosedAt  *time.Time                `json:"refund_closed_at,omitempty"`
	Confirmed       bool                      `json:"confirmed"`
	Uncertain       bool                      `json:"uncertain"`
	Attempted       bool                      `json:"attempted"`
	AdminReferences *SupplierRefundReferences `json:"-"`
}

type SupplierRefundReferences struct {
	ProcurementOrderID uint   `json:"procurement_order_id"`
	ConnectionID       uint   `json:"connection_id"`
	UpstreamOrderNo    string `json:"upstream_order_no"`
}

type SupplierRefundUseCase interface {
	GetSupplierRefund(context.Context, uint) (*SupplierRefundStatus, error)
	RequestSupplierRefund(context.Context, uint, string) (*SupplierRefundStatus, error)
}

// SupplierRefundOrder is internal trusted transport metadata, never a user DTO.
type SupplierRefundOrder struct {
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

type SupplierRefundConnection interface {
	GetSupplierRefund(context.Context, uint) (*SupplierRefundOrder, error)
	RequestSupplierRefund(context.Context, uint, string) (*SupplierRefundOrder, error)
}

type UpstreamConnection interface {
	CallbackURL() string
	RetryMax() int
	RetryIntervals() string
	CreateOrder(ctx context.Context, request CreateOrderRequest) (*CreateOrderResult, error)
	GetOrder(ctx context.Context, orderID uint) (*UpstreamOrder, error)
	CancelOrder(ctx context.Context, orderID uint) error
}

// UseCase 是支付、HTTP、上游回调与 Worker 共享的正式采购应用契约。
type UseCase interface {
	CreateForOrder(orderID uint) error
	SubmitToUpstream(procurementOrderID uint) error
	PollUpstreamStatus(procurementOrderID uint) error
	SyncAcceptedOrders()
	HandleUpstreamCallback(procurementOrderID uint, upstreamStatus string, fulfillment *Fulfillment) error
	GetByID(id uint) (*procurementdomain.Order, error)
	GetByLocalOrderNo(localOrderNo string) (*procurementdomain.Order, error)
	List(filter ListFilter) ([]procurementdomain.Order, int64, error)
	StatsByStatus(filter ListFilter) (map[string]int64, error)
	FillParentOrderNo(order *procurementdomain.Order)
	RetryManual(id uint) error
	CancelManual(id uint) error
}
