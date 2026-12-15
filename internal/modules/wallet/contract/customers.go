package contract

import "github.com/dujiao-next/internal/shared/money"

type BalanceCustomer struct {
	UserID        uint         `json:"user_id"`
	Balance       money.Amount `json:"balance"`
	FrozenBalance money.Amount `json:"frozen_balance"`
	Email         string       `json:"email"`
	DisplayName   string       `json:"display_name"`
}
type BalanceCustomers struct {
	Count    int64             `json:"count"`
	Balance  money.Amount      `json:"balance"`
	Items    []BalanceCustomer `json:"items"`
	Currency string            `json:"currency"`
}
type BalanceCustomerReader interface {
	PositiveBalanceCustomers(int, int) (*BalanceCustomers, error)
}

// ServiceBalanceInput is an immutable service purchase, separate from shop orders.
type ServiceBalanceInput struct {
	UserID    uint
	Reference string
	Amount    money.Amount
	Refund    bool
}

type ServiceBalance interface {
	ChangeServiceBalance(Transaction, ServiceBalanceInput) error
}
