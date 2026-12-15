package contract

import (
	"context"
	"errors"
	"time"
)

var (
	ErrInvalid       = errors.New("sms receive invalid")
	ErrDisabled      = errors.New("sms receive disabled")
	ErrNotFound      = errors.New("sms receive not found")
	ErrNoUses        = errors.New("sms receive no available uses")
	ErrUsed          = errors.New("sms receive code already used")
	ErrExpired       = errors.New("sms receive code expired")
	ErrQuoteExpired  = errors.New("sms number quote expired")
	ErrBusy          = errors.New("sms receive operation pending")
	ErrUpstream      = errors.New("sms receive upstream unavailable")
	ErrConflict      = errors.New("sms receive conflict")
	ErrRefundBlocked = errors.New("sms receive revoke unused delivery before refund")
	ErrCardOrder     = errors.New("sms receive order card requires aftersales")
	ErrCardFrozen    = errors.New("sms receive card refund frozen")
	ErrCardNoUnused  = errors.New("sms receive card has no unused uses")
)

const UpstreamBase = "https://cdk.sms688.cc"

// PaidOrder contains a trusted server-side snapshot, never browser input.
type PaidOrder struct {
	ID       uint
	OrderNo  string
	UserID   uint
	Paid     bool
	Refunded bool
	Items    []PaidItem
}

type PaidItem struct {
	ProductID uint
	SKUID     uint
	Quantity  int
	Uses      int
	Mode      string
}

type OrderReader interface {
	ReadPaidOrder(context.Context, uint) (*PaidOrder, error)
}

type Delivery struct {
	Handled bool     `json:"handled"`
	Mode    string   `json:"mode"`
	Uses    int      `json:"uses"`
	Codes   []string `json:"codes,omitempty"`
	URL     string   `json:"url"`
}

type SettingsView struct {
	Capacity     *CapacityView `json:"capacity,omitempty"`
	Enabled      bool          `json:"enabled"`
	APIKeySet    bool          `json:"api_key_set"`
	CostPerUse   string        `json:"cost_per_use"`
	UpstreamBase string        `json:"upstream_base"`
}

type SettingsInput struct {
	Enabled     bool   `json:"enabled"`
	APIKey      string `json:"api_key"`
	ClearAPIKey bool   `json:"clear_api_key"`
	CostPerUse  string `json:"cost_per_use"`
}

type LeaseView struct {
	ID                string     `json:"id"`
	Phone             string     `json:"phone"`
	Status            string     `json:"status"`
	SMSCode           string     `json:"sms_code"`
	ExpiresAt         *time.Time `json:"expires_at"`
	CreatedAt         time.Time  `json:"created_at"`
	CanChange         bool       `json:"can_change"`
	CanRelease        bool       `json:"can_release"`
	PendingAction     string     `json:"pending_action"`
	QuotaCharged      *bool      `json:"quota_charged"`
	Error             string     `json:"error"`
	RetryAfterSeconds int        `json:"retry_after_seconds"`
}

type AccountView struct {
	Enabled       bool        `json:"enabled"`
	AvailableUses int         `json:"available_uses"`
	ReservedUses  int         `json:"reserved_uses"`
	TotalUses     int         `json:"total_uses"`
	ChargedUses   int         `json:"charged_uses"`
	FrozenUses    int         `json:"frozen_uses"`
	RefundedUses  int         `json:"refunded_uses"`
	Leases        []LeaseView `json:"leases"`
}

type GenerateCardsInput struct {
	Name      string     `json:"name"`
	Uses      int        `json:"uses"`
	Quantity  int        `json:"quantity"`
	ExpiresAt *time.Time `json:"expires_at"`
}

type CardView struct {
	ID             uint       `json:"id"`
	Name           string     `json:"name"`
	Code           string     `json:"code,omitempty"`
	CodeMasked     string     `json:"code_masked"`
	Uses           int        `json:"uses"`
	TotalUses      int        `json:"total_uses"`
	AvailableUses  int        `json:"available_uses"`
	ChargedUses    int        `json:"charged_uses"`
	ReservedUses   int        `json:"reserved_uses"`
	VoidedUses     int        `json:"voided_uses"`
	FrozenUses     int        `json:"frozen_uses"`
	RefundedUses   int        `json:"refunded_uses"`
	CanVoid        bool       `json:"can_void"`
	VoidReason     string     `json:"void_reason"`
	Status         string     `json:"status"`
	OrderID        uint       `json:"order_id,omitempty"`
	RedeemedUserID uint       `json:"redeemed_user_id,omitempty"`
	ExpiresAt      *time.Time `json:"expires_at"`
	RedeemedAt     *time.Time `json:"redeemed_at"`
	CreatedAt      time.Time  `json:"created_at"`
}

type ListFilter struct {
	Page     int
	PageSize int
	UserID   uint
	Status   string
}
