package contract

import (
	"errors"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	guestcashdomain "github.com/dujiao-next/internal/modules/wallet/guestcash/domain"
	"github.com/dujiao-next/internal/shared/money"
	"time"
)

var (
	ErrInvalid     = errors.New("guest cash evidence invalid")
	ErrUnsupported = errors.New("guest cash evidence requires manual review")
	ErrConflict    = errors.New("guest cash settlement conflict")
)

type Scope struct {
	UserID, TenantID uint
	Email            string
}
type Summary struct {
	Amount   money.Amount `json:"amount"`
	Currency string       `json:"currency"`
	Entries  int64        `json:"entries"`
}
type ClaimResult struct {
	Amount   money.Amount `json:"amount"`
	Currency string       `json:"currency"`
	Entries  int64        `json:"entries"`
}

// Evidence is passed only by the verified callback while its order and payment
// are locked. No HTTP request can supply these fields directly.
type Evidence struct {
	PaymentID, OrderID, TenantID, OrderUserID, TeamID                 uint
	GuestEmail, Status, ExceptionCode, OrderCurrency, PaymentCurrency string
	PaymentAmount, FeeAmount, CoveredAmount, RequiredAmount           money.Amount
	FeePolicy, ProviderRef                                            string
	PaidAt                                                            time.Time
	HasExchangeSnapshot                                               bool
}

type Repository interface {
	Insert(*guestcashdomain.Credit) (bool, error)
	ByPayment(uint) (*guestcashdomain.Credit, error)
	Pending(Scope, []uint, bool) ([]guestcashdomain.Credit, error)
	MarkClaimed(id, userID, transactionID uint, now time.Time) error
}
type Recorder interface {
	Record(Repository, Evidence, time.Time) (bool, error)
}
type WalletCreditor interface {
	CreditInTransaction(walletcontract.Transaction, walletcontract.CreditInput) (*walletdomain.Account, *walletdomain.Transaction, error)
}
