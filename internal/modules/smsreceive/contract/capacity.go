package contract

import (
	"context"
	"errors"
	"time"
)

var (
	ErrCapacity            = errors.New("sms receive sales capacity exhausted")
	ErrCapacityUnavailable = errors.New("sms receive sales capacity unavailable")
)

// CapacityOrder contains immutable SKU snapshots and is used inside the order transaction.
type CapacityOrder struct {
	OrderID   uint
	UserID    uint
	Items     []PaidItem
	ExpiresAt *time.Time
	Paid      bool
}

type CapacityOrderReader interface {
	ReadCapacityOrders(context.Context) ([]CapacityOrder, error)
}

// SalesTransaction must be backed by the caller's transaction, never a new transaction.
type SalesTransaction interface {
	ReserveOrder(CapacityOrder) error
	ReleaseOrder(uint) error
	CommitOrder(uint) error
}

type CapacityView struct {
	AvailableUses     int        `json:"available_uses"`
	HeldUses          int        `json:"held_uses"`
	CommittedUses     int        `json:"committed_uses"`
	ProviderRemaining int        `json:"provider_remaining"`
	ProviderAvailable int        `json:"provider_available"`
	ProviderReserved  int        `json:"provider_reserved"`
	SyncedAt          *time.Time `json:"synced_at"`
	Ready             bool       `json:"ready"`
	BlockedReason     string     `json:"blocked_reason"`
}

type RefundFreezeInput struct {
	RequestKey string
	OrderID    uint
	UserID     uint
	Uses       int
}

type RefundEligibility struct {
	TotalUses     int    `json:"total_uses"`
	AvailableUses int    `json:"available_uses"`
	RefundedUses  int    `json:"refunded_uses"`
	FrozenUses    int    `json:"frozen_uses"`
	BlockedReason string `json:"blocked_reason"`
}

type RefundHold struct {
	RequestKey             string `json:"request_key"`
	OrderID                uint   `json:"order_id"`
	UserID                 uint   `json:"user_id"`
	Uses                   int    `json:"uses"`
	TotalUses              int    `json:"total_uses"`
	PreviouslyRefundedUses int    `json:"previously_refunded_uses"`
	State                  string `json:"state"`
}
