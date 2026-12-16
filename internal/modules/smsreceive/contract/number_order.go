package contract

import (
	"context"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
	"time"
)

type NumberStore interface {
	WithinNumberTransaction(func(NumberStore) error) error
	LockUser(uint) error
	Settings() (*domain.Settings, error)
	CreateNumberQuote(*domain.NumberQuote) error
	NumberQuote(string, uint) (*domain.NumberQuote, error)
	NumberOrder(string, uint, bool) (*domain.NumberOrder, error)
	NumberOrderByQuote(string, uint) (*domain.NumberOrder, error)
	SaveNumberOrder(*domain.NumberOrder) error
	NumberOrders(uint, int, int) ([]domain.NumberOrder, int64, error)
	DueNumberOrders(time.Time, int) ([]domain.NumberOrder, error)
	HasUnsettledNumberOrders(uint) (bool, error)
	Wallets() wallet.Repository
}

// NumberPayments bridges normal checkout without holding the SMS database transaction.
type NumberPayments interface {
	Ensure(*domain.NumberOrder) (*NumberPayment, error)
	Read(*domain.NumberOrder) (*NumberPayment, error)
	Cancel(*domain.NumberOrder) error
	Refund(*domain.NumberOrder) error
	Deliver(*domain.NumberOrder) error
}

type NumberPayment struct {
	PaidAt                 *time.Time
	OrderNo                string
	Paid, Closed, Refunded bool
}

type NumberPurchase struct {
	ServiceID         int
	PricingMode       string
	CountryID, PoolID int
	MaxPriceUSD, Key  string
}
type NumberResult struct {
	ID, Phone, CostUSD string
	ExpiresAt          time.Time
}
type NumberStatus struct {
	Status, SMSCode, FullSMS string
	ExpiresAt                time.Time
}

type ResendResult struct {
	ID, ChargeUSD string
}
type ResendProvider interface {
	CheckResend(context.Context, string) (string, error)
	Resend(context.Context, string) (*ResendResult, error)
}
type NumberProvider interface {
	Purchase(context.Context, NumberPurchase) (*NumberResult, error)
	Check(context.Context, string) (*NumberStatus, error)
	Cancel(context.Context, string) (string, error)
}

// RejectedPurchase is used only for documented, definitive no-order responses.
type RejectedPurchase struct{ Replay bool }

func (*RejectedPurchase) Error() string { return "number purchase rejected" }
