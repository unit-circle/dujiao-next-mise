package domain

import (
	"github.com/shopspring/decimal"
	"strings"
	"time"

	siteconnectiondomain "github.com/dujiao-next/internal/modules/siteconnection/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/misequote"
	"github.com/dujiao-next/internal/shared/money"
)

const PayloadPreviewMaxLines = 100

// Order 是采购上下文的聚合根。
type Order struct {
	DirectClosure               *misequote.Closure `gorm:"-" json:"direct_closure,omitempty"`
	ID                          uint               `gorm:"primarykey" json:"id"`
	ConnectionID                uint               `gorm:"index;not null" json:"connection_id"`
	LocalOrderID                uint               `gorm:"index;not null" json:"local_order_id"`
	LocalOrderNo                string             `gorm:"type:varchar(64);index" json:"local_order_no"`
	UpstreamOrderID             uint               `json:"-"`
	UpstreamOrderNo             string             `gorm:"type:varchar(64);index" json:"upstream_order_no,omitempty"`
	Status                      string             `gorm:"type:varchar(20);not null;default:'pending';index" json:"status"`
	UpstreamAmount              money.Amount       `gorm:"type:decimal(20,2);not null;default:0" json:"upstream_amount"`
	UpstreamCurrency            string             `gorm:"type:varchar(10);not null;default:''" json:"upstream_currency"`
	UpstreamExchangeRate        decimal.Decimal    `gorm:"type:decimal(16,6);not null;default:0" json:"upstream_exchange_rate"` // 冻结成交汇率；0 表示历史未知
	UpstreamLocalAmount         *string            `gorm:"-" json:"upstream_local_amount"`
	UpstreamRefundedLocalAmount *string            `gorm:"-" json:"upstream_refunded_local_amount"`
	LocalSellAmount             money.Amount       `gorm:"type:decimal(20,2);not null;default:0" json:"local_sell_amount"`
	Currency                    string             `gorm:"type:varchar(10);not null" json:"currency"`
	ErrorMessage                string             `gorm:"type:text" json:"error_message,omitempty"`
	RetryCount                  int                `gorm:"not null;default:0" json:"retry_count"`
	NextRetryAt                 *time.Time         `gorm:"index" json:"next_retry_at,omitempty"`
	UpstreamPayload             string             `gorm:"type:text" json:"upstream_payload,omitempty"`
	UpstreamPayloadLineCount    int                `gorm:"-" json:"upstream_payload_line_count"`
	TraceID                     string             `gorm:"type:varchar(64);index" json:"trace_id"`
	CreatedAt                   time.Time          `gorm:"index" json:"created_at"`
	UpdatedAt                   time.Time          `gorm:"index" json:"updated_at"`
	DeletedAt                   *time.Time         `gorm:"index" json:"-"`
	SupplierRefundState         string             `gorm:"type:varchar(20);not null;default:''" json:"supplier_refund_state,omitempty"`
	SupplierRefundOrderStatus   string             `gorm:"type:varchar(20);not null;default:''" json:"-"`
	SupplierRefundUntil         *time.Time         `json:"supplier_refund_until,omitempty"`
	SupplierRefundClosedAt      *time.Time         `json:"supplier_refund_closed_at,omitempty"`
	SupplierRefundCheckedAt     *time.Time         `json:"-"`
	SupplierRefundAttemptedAt   *time.Time         `json:"-"`
	SupplierRefundRequestKey    string             `gorm:"type:varchar(200);not null;default:''" json:"-"`

	Connection             *siteconnectiondomain.Connection `gorm:"foreignKey:ConnectionID" json:"connection,omitempty"`
	LocalOrder             *LocalOrder                      `gorm:"-" json:"local_order,omitempty"`
	LocalOrderReference    *LocalOrderReference             `gorm:"foreignKey:LocalOrderID;references:ID;constraint:fk_procurement_orders_local_order,OnUpdate:NO ACTION,OnDelete:NO ACTION" json:"-"`
	ParentOrderNo          string                           `gorm:"-" json:"parent_order_no,omitempty"`
	UpstreamRefundRecords  []jsonmap.JSON                   `gorm:"-" json:"upstream_refund_records,omitempty"`
	UpstreamRefundedAmount string                           `gorm:"-" json:"upstream_refunded_amount,omitempty"`
}

// LocalOrderReference only carries cross-context relationship metadata for
// schema migration. Procurement application code consumes LocalOrder snapshots.
type LocalOrderReference struct {
	ID uint `gorm:"primarykey"`
}

func (LocalOrderReference) TableName() string { return "orders" }

func (Order) TableName() string { return "procurement_orders" }

func (o *Order) TruncateUpstreamPayload(maxLines int) {
	if o == nil || o.UpstreamPayload == "" {
		return
	}
	lines := strings.Split(o.UpstreamPayload, "\n")
	o.UpstreamPayloadLineCount = len(lines)
	if len(lines) > maxLines {
		o.UpstreamPayload = strings.Join(lines[:maxLines], "\n")
	}
}

// LocalOrder 是采购应用读取的订单最小快照，同时保持管理端所需的 JSON 形状。
type LocalOrder struct {
	DirectClosure  *misequote.Closure `json:"-"`
	ID             uint               `json:"id"`
	OrderNo        string             `json:"order_no"`
	ParentID       *uint              `json:"parent_id,omitempty"`
	UserID         uint               `json:"user_id,omitempty"`
	GuestEmail     string             `json:"guest_email,omitempty"`
	Status         string             `json:"status"`
	Currency       string             `json:"currency"`
	TotalAmount    money.Amount       `json:"total_amount"`
	RefundedAmount money.Amount       `json:"refunded_amount"`
	Items          []LocalOrderItem   `json:"items,omitempty"`
	Children       []LocalOrder       `json:"children,omitempty"`
}

type LocalOrderItem struct {
	ProductID                uint         `json:"product_id"`
	SKUID                    uint         `json:"sku_id"`
	Title                    jsonmap.JSON `json:"title"`
	SKUSnapshot              jsonmap.JSON `json:"sku_snapshot"`
	CostPrice                money.Amount `json:"cost_price"`
	Quantity                 int          `json:"quantity"`
	TotalPrice               money.Amount `json:"total_price"`
	FulfillmentType          string       `json:"fulfillment_type"`
	ManualFormSubmissionJSON jsonmap.JSON `json:"manual_form_submission"`
}

// Never guess historical FX from today's settings. Legacy cross-currency rows
// require an explicitly audited snapshot backfill.
func (order *Order) FillLocalAmounts() {
	if order != nil && order.LocalOrder != nil {
		order.DirectClosure = order.LocalOrder.DirectClosure
	}
	if order == nil {
		return
	}
	order.UpstreamLocalAmount = nil
	order.UpstreamRefundedLocalAmount = nil
	rate := order.UpstreamExchangeRate
	if strings.EqualFold(order.UpstreamCurrency, order.Currency) && order.Currency != "" {
		rate = decimal.NewFromInt(1)
	}
	if rate.IsPositive() {
		amount := order.UpstreamAmount.Decimal.Mul(rate).Round(2).StringFixed(2)
		order.UpstreamLocalAmount = &amount
	}
	refund, err := decimal.NewFromString(order.UpstreamRefundedAmount)
	if strings.TrimSpace(order.UpstreamRefundedAmount) == "" || (err == nil && refund.IsZero()) {
		zero := "0.00"
		order.UpstreamRefundedLocalAmount = &zero
	} else if err == nil && refund.IsPositive() && rate.IsPositive() {
		amount := refund.Mul(rate).Round(2).StringFixed(2)
		order.UpstreamRefundedLocalAmount = &amount
	}
}
