package contract

import (
	"context"
	"errors"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	domain "github.com/dujiao-next/internal/modules/wallet/withdrawal/domain"
	"github.com/dujiao-next/internal/shared/money"
	"time"
)

var (
	ErrDisabled = errors.New("wallet withdrawal disabled")
	ErrInvalid  = errors.New("wallet withdrawal invalid")
	ErrNotFound = errors.New("wallet withdrawal not found")
	ErrConflict = errors.New("wallet withdrawal state conflict")
	ErrFunds    = errors.New("wallet withdrawal insufficient funds")
	ErrCode     = errors.New("wallet withdrawal verification code invalid")
	ErrEmail    = errors.New("wallet verified email required")
	ErrRate     = errors.New("wallet withdrawal rate limited")
	ErrMail     = errors.New("wallet withdrawal email unavailable")
)

type Policy struct {
	Enabled          bool     `json:"enabled"`
	RulesConfirmed   bool     `json:"rules_confirmed"`
	Currency         string   `json:"currency"`
	MinimumAmount    string   `json:"minimum_amount"`
	FeeFixed         string   `json:"fee_fixed"`
	FeePercent       string   `json:"fee_percent"`
	FeeMode          string   `json:"fee_mode"`
	AllowedSources   []string `json:"allowed_sources"`
	Channels         []string `json:"channels"`
	SourceReviewMode string   `json:"source_review_mode"`
}
type PolicyReader interface {
	ReadWithdrawalPolicy(context.Context) (Policy, error)
}
type PolicyWriter interface {
	SaveWithdrawalPolicy(context.Context, Policy) error
}
type Contact struct {
	Email, Locale    string
	Verified, Active bool
}
type Contacts interface {
	WalletContact(context.Context, uint) (Contact, error)
}

// Implementations resolve the shop brand. No caller-supplied recipient is used.
type Messenger interface {
	SendWalletWithdrawalCode(context.Context, uint, string, string, string) error
	SendWalletLowBalance(context.Context, uint, string, string, string, string, string) error
}
type Repository interface {
	Find(uint) (*domain.Withdrawal, error)
	FindForUpdate(uint) (*domain.Withdrawal, error)
	FindRequest(uint, string) (*domain.Withdrawal, error)
	List(uint, int, int) ([]domain.Withdrawal, int64, error)
	Create(*domain.Withdrawal) error
	Save(*domain.Withdrawal) error
	StateForUpdate(uint) (*domain.UserState, error)
	State(uint) (*domain.UserState, error)
	SaveState(*domain.UserState) error
	AlertUsers(uint, int) ([]uint, error)
	CreateReceipt(*domain.Receipt) error
	Receipt(uint) (*domain.Receipt, error)
	CountReceipts(uint, time.Time) (int64, error)
	CountOpen(uint) (int64, error)
	FundingTransactions(uint) ([]walletdomain.Transaction, error)
	FundingOrders(uint) (map[uint]FundingOrder, error)
}

// FundingOrder is a read-only payment snapshot used to prove refund provenance.
type FundingOrder struct {
	ID               uint
	ParentID         *uint
	TotalAmount      money.Amount
	WalletPaidAmount money.Amount
	OnlinePaidAmount money.Amount
	PaidAt           *time.Time
}
type Transaction interface {
	Wallets() wallet.Repository
	Withdrawals() Repository
}
type Store interface {
	Repository
	WithinWithdrawal(func(Transaction) error) error
}
type ApplyInput struct {
	RequestID string `json:"request_id"`
	Amount    string `json:"amount"`
	Channel   string `json:"channel"`
	Recipient string `json:"recipient"`
	ReceiptID uint   `json:"receipt_id"`
}
type ReviewInput struct {
	Action          string `json:"action"`
	SourceReviewed  bool   `json:"source_reviewed"`
	Note            string `json:"note"`
	PayoutReference string `json:"payout_reference"`
}

type Summary struct {
	Available       money.Amount `json:"available_balance"`
	Frozen          money.Amount `json:"frozen_balance"`
	Total           money.Amount `json:"total_balance"`
	Withdrawable    money.Amount `json:"withdrawable_balance"`
	SourcesVerified bool         `json:"sources_verified"`
	Policy          Policy       `json:"policy"`
}
type ListResult struct {
	Items   []domain.Withdrawal `json:"items"`
	Total   int64               `json:"total"`
	Summary *Summary            `json:"summary,omitempty"`
}

const MaxReceiptBytes = 2 * 1024 * 1024
