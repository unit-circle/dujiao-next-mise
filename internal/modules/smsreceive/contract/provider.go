package contract

import (
	"context"
	"time"
)

// Provider is implemented only by a server-side, fixed-origin SMS client.
// None of its operations may run inside a database transaction.
type Provider interface {
	Me(context.Context) (*ProviderAccount, error)
	Create(context.Context, string) (*ProviderLease, error)
	Get(context.Context, string) (*ProviderLease, error)
	Change(context.Context, string, string, ControlRequest) (*ProviderLease, error)
	Release(context.Context, string, string, ControlRequest) (*ProviderLease, error)
}

type ProviderAccount struct {
	AvailableUses *int `json:"available_uses,omitempty"`
	RemainingUses *int `json:"remaining_uses,omitempty"`
	ReservedUses  *int `json:"reserved_uses,omitempty"`
}

type ControlRequest struct {
	LeaseGeneration     *int64
	ExecutionGeneration *int64
}

type ProviderLease struct {
	JobID               string
	Status              string
	PhoneNumber         string
	PhoneReady          bool
	SMSCode             string
	CodeReceivedAt      *time.Time
	ExpiresAt           *time.Time
	QuotaCharged        *bool
	Pending             bool
	CanRelease          *bool
	CanChange           *bool
	LeaseGeneration     *int64
	ExecutionGeneration *int64
	// SettlementFinal is true only for a documented, definitive receipt proving
	// that the provider cannot charge this lease later. A terminal status alone
	// is insufficient. Missing fields must leave this false.
	SettlementFinal   bool
	RetryAfterSeconds int
}

// ProviderError contains only sanitized, non-sensitive error identifiers.
type ProviderError struct {
	Code              string
	HTTPStatus        int
	RetryAfterSeconds int
	Pending           bool
}

func (e *ProviderError) Error() string { return "sms provider: " + e.Code }
