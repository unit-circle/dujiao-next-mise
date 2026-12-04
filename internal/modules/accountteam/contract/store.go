package contract

import (
	"context"
	"errors"
	team "github.com/dujiao-next/internal/modules/accountteam/domain"
	"github.com/dujiao-next/internal/shared/money"
	"time"
)

var (
	ErrForbidden            = errors.New("team forbidden")
	ErrInvalid              = errors.New("team invalid input")
	ErrRecentAuthentication = errors.New("team recent authentication required")
	ErrMemberExists         = errors.New("team member exists")
	ErrInvitationExpired    = errors.New("team invitation expired")
	ErrLimitExceeded        = errors.New("team purchase limit exceeded")
	ErrConflict             = errors.New("team changed concurrently")
)

type Account struct {
	ID               uint
	Email, Name      string
	Verified, Active bool
}
type Directory interface {
	ByID(uint) (*Account, error)
	ByEmail(string) (*Account, error)
}
type Authorizer interface {
	RequireRecent(context.Context, uint, uint, string) error
}

type PurchaseAccess interface {
	CheckPurchaseAccess(context.Context, uint, uint) error
}
type WalletReader interface {
	Balance(uint) (money.Amount, error)
}

type InviteInput struct {
	OwnerID, UserID        uint
	Email                  string
	CanPurchase            bool
	SpendLimit             money.Amount
	Currency, InvitationID string
	Now, ExpiresAt         time.Time
}
type MemberPatch struct {
	CanPurchase bool
	SpendLimit  money.Amount
	Enabled     bool
	Version     uint64
}
type Store interface {
	Overview(context.Context, uint, time.Time) (*team.Overview, error)
	CreateTeam(context.Context, uint, string, time.Time) (*team.Team, error)
	Invite(context.Context, InviteInput) (*team.Member, error)
	Accept(context.Context, uint, string, string, time.Time) (*team.Member, error)
	UpdateMember(context.Context, uint, uint, MemberPatch, time.Time) (*team.Member, error)
	PurchaseAccess
	WalletOwner(context.Context, uint, uint) (uint, error)
	OrderWalletOwner(context.Context, uint, string) (uint, error)
}

type ReserveInput struct {
	TeamID, ActorUserID, OrderID uint
	Currency                     string
	Amount                       money.Amount
	Now                          time.Time
}

// OrderStore is constructed with the caller's transaction. Its methods never
// open another transaction or use the global read pool. Only verified database
// memberships may create payer snapshots; HTTP payloads cannot supply payer IDs.
type OrderStore interface {
	ReservePurchase(ReserveInput) (*team.Purchase, error)
	AuthorizePayment(orderID, actorID uint) error
	PayerForOrder(orderID uint) (uint, error)
}
