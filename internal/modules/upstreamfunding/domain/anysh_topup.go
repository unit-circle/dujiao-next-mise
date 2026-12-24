package domain

import "time"

// Immutable provider identity and a persisted creation key survive process restarts.
// No API credentials or card secrets are stored in this record.
type AnyshTopup struct {
	ID              string    `gorm:"primaryKey;size:32" json:"id"`
	ConnectionID    uint      `gorm:"index" json:"-"`
	Slot            *uint     `gorm:"uniqueIndex" json:"-"`
	WalletSlot      *string   `gorm:"uniqueIndex;size:64" json:"-"`
	AdminID         uint      `json:"-"`
	Account         string    `json:"-"`
	Wallet          string    `json:"-"`
	Requested       string    `json:"requested"`
	Network         string    `json:"network"`
	InvoiceJSON     string    `json:"-"`
	State           string    `json:"state"`
	Issue           string    `json:"issue,omitempty"`
	Fee             string    `json:"fee"`
	Total           string    `json:"total"`
	QuoteExpires    time.Time `json:"quote_expires"`
	WithdrawalState string    `json:"withdrawal_state"`
	RemoteID        string    `json:"withdrawal_id,omitempty"`
	TxID            string    `json:"tx_id,omitempty"`
	Net             string    `json:"net,omitempty"`
	ActualFee       string    `json:"actual_fee,omitempty"`
	NextCheck       time.Time `gorm:"index" json:"-"`
	Version         uint      `json:"-"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}
