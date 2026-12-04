package contract

import (
	"context"
	"errors"
	"github.com/dujiao-next/internal/modules/aftersales/domain"
	sms "github.com/dujiao-next/internal/modules/smsreceive/contract"
	"time"
)

var (
	ErrInvalid    = errors.New("aftersales invalid")
	ErrNotFound   = errors.New("aftersales not found")
	ErrConflict   = errors.New("aftersales state changed")
	ErrIneligible = errors.New("aftersales ineligible")
	ErrFunds      = errors.New("aftersales insufficient wallet funds")
)

type Order struct {
	ID, UserID                                              uint
	OrderNo, ParentOrderNo, Currency, Total, Refunded, Kind string
	Paid, Leaf                                              bool
	Deadline                                                *time.Time
}
type Supplier struct {
	Supported, Eligible, Confirmed, Declined bool
	State                                    string
	Deadline                                 *time.Time
	ProcurementID                            uint
	ProviderOrderID                          string
}
type Orders interface {
	Read(context.Context, string, uint) (*Order, error)
	ReadID(context.Context, uint) (*Order, error)
	Credit(context.Context, *domain.Request) (uint, error)
	Supplier(context.Context, uint) (*Supplier, error)
	RequestSupplier(context.Context, uint, string) (*Supplier, error)
}
type SMS interface {
	RefundEligibility(context.Context, uint, uint) (*sms.RefundEligibility, error)
	FreezeRefund(context.Context, sms.RefundFreezeInput) (*sms.RefundHold, error)
	ReleaseRefund(context.Context, string) (*sms.RefundHold, error)
	ApproveRefund(context.Context, string) (*sms.RefundHold, error)
}
type CashBalance struct {
	UserID                                  uint
	Balance, Frozen, Currency, Withdrawable string
}
type Movement struct {
	UserID, OrderID, AdminID                                    uint
	Amount, Before, After, Currency, Reference, Kind, Direction string
	At                                                          time.Time
}
type CashLedger interface {
	Lock(uint, string) (*CashBalance, error)
	Save(*CashBalance, time.Time) error
	Record(Movement) error
}
type Filter struct {
	Page, PageSize  int
	OrderNo, Status string
	UserID          uint
}
type Store interface {
	WithinTransaction(func(Store) error) error
	Get(uint, bool) (*domain.Request, error)
	ByKey(string) (*domain.Request, error)
	Latest(uint) (*domain.Request, error)
	Create(*domain.Request) error
	SaveCase(*domain.Request) error
	Audit(*domain.Audit) error
	List(Filter) ([]domain.Request, int64, error)
	Pending(time.Time, int) ([]domain.Request, error)
	Claim(uint, string, time.Time, time.Time) (bool, error)
	Release(uint, string, time.Time) error
	Cash() CashLedger
}
type Option struct {
	ParentOrderNo    string          `json:"-"`
	ProcurementID    uint            `json:"-"`
	ProviderOrderID  string          `json:"-"`
	OrderID          uint            `json:"order_id"`
	OrderNo          string          `json:"order_no"`
	Kind             string          `json:"kind"`
	Eligible         bool            `json:"eligible"`
	Reason           string          `json:"reason"`
	Deadline         *time.Time      `json:"deadline"`
	RefundableAmount string          `json:"refundable_amount"`
	Currency         string          `json:"currency"`
	RefundedUses     int             `json:"-"`
	TotalUses        int             `json:"total_uses"`
	UnusedUses       int             `json:"unused_uses"`
	Request          *domain.Request `json:"request,omitempty"`
}
type CreateInput struct {
	Reason    string `json:"reason"`
	RequestID string `json:"request_id"`
}
type ReviewInput struct {
	Action string `json:"action"`
	Note   string `json:"note"`
}
type CashInput struct {
	Action          string `json:"action"`
	Channel         string `json:"channel"`
	Recipient       string `json:"recipient"`
	PayoutReference string `json:"payout_reference"`
	Note            string `json:"note"`
}
