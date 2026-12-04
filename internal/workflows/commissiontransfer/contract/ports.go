package contract

import (
	"context"
	"errors"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/domain"
	"time"
)

var (
	ErrInvalid   = errors.New("invalid commission transfer")
	ErrFunds     = errors.New("insufficient settled CNY commission")
	ErrConflict  = errors.New("commission transfer state conflict")
	ErrForbidden = errors.New("commission transfer requires main account")
)

type Actor struct {
	UserID, ResellerID uint
	Token              string
}
type Input struct {
	RequestID string `json:"request_id"`
	Amount    string `json:"amount,omitempty"`
}
type Summary struct {
	AvailableAmount money.Amount `json:"available_amount"`
	Currency        string       `json:"currency"`
}
type Candidate struct {
	ID     uint
	Amount money.Amount
}
type CreditResult struct {
	ID      uint
	Balance money.Amount
}
type Transaction interface {
	FindRequest(uint, string) (*domain.Receipt, error)
	Available(uint) ([]Candidate, error)
	Consume(Candidate, money.Amount, string, time.Time) error
	Credit(uint, money.Amount, string) (*CreditResult, error)
	SaveReceipt(*domain.Receipt) error
}
type Runner interface {
	AvailableAmount(context.Context, uint) (money.Amount, error)
	WithinTransfer(context.Context, uint, func(Transaction) error) error
}
type Authorizer interface {
	AuthorizeCommissionTransfer(context.Context, Actor, bool) error
}
