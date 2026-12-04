package domain

import (
	"github.com/dujiao-next/internal/shared/money"
	"time"
)

const (
	AwaitingEmail = "awaiting_email"
	Pending       = "pending"
	Reviewing     = "reviewing"
	Paid          = "paid"
	Rejected      = "rejected"
	Canceled      = "canceled"
)

// Withdrawal retains the quoted fee and destination. Only email confirmation
// moves available funds to the frozen balance; settlement consumes frozen funds.
type Withdrawal struct {
	ID              uint         `gorm:"primarykey" json:"id"`
	UserID          uint         `gorm:"not null;index;uniqueIndex:idx_wallet_withdraw_request" json:"user_id"`
	RequestID       string       `gorm:"size:64;not null;uniqueIndex:idx_wallet_withdraw_request" json:"request_id"`
	Status          string       `gorm:"size:24;not null;index" json:"status"`
	Amount          money.Amount `gorm:"type:decimal(20,2);not null" json:"amount"`
	Fee             money.Amount `gorm:"type:decimal(20,2);not null" json:"fee"`
	Debit           money.Amount `gorm:"type:decimal(20,2);not null" json:"debit"`
	Payout          money.Amount `gorm:"type:decimal(20,2);not null" json:"payout"`
	Currency        string       `gorm:"size:16;not null" json:"currency"`
	Channel         string       `gorm:"size:32;not null" json:"channel"`
	Recipient       string       `gorm:"size:200" json:"recipient"`
	ReceiptID       uint         `gorm:"not null;default:0" json:"receipt_id"`
	PolicyHash      string       `gorm:"size:64;not null" json:"-"`
	PolicyJSON      string       `gorm:"type:text;not null" json:"policy_snapshot"`
	Email           string       `gorm:"size:255;not null" json:"-"`
	CodeHash        string       `gorm:"size:64" json:"-"`
	CodeExpiresAt   *time.Time   `json:"-"`
	CodeAttempts    int          `gorm:"not null;default:0" json:"-"`
	EmailSentAt     *time.Time   `json:"-"`
	ConfirmedAt     *time.Time   `json:"confirmed_at"`
	LockedBy        uint         `gorm:"not null;default:0" json:"locked_by"`
	LockedAt        *time.Time   `json:"locked_at"`
	ReviewedSources bool         `gorm:"not null;default:false" json:"reviewed_sources"`
	PayoutReference string       `gorm:"size:200" json:"payout_reference"`
	AdminNote       string       `gorm:"size:500" json:"admin_note"`
	SettledBy       uint         `gorm:"not null;default:0" json:"settled_by"`
	SettledAt       *time.Time   `json:"settled_at"`
	CreatedAt       time.Time    `gorm:"index" json:"created_at"`
	UpdatedAt       time.Time    `json:"updated_at"`
}

func (Withdrawal) TableName() string { return "wallet_withdrawals" }

// Receipt content is deliberately stored outside the public upload system.
type Receipt struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	UserID    uint      `gorm:"not null;index" json:"-"`
	Content   []byte    `gorm:"type:bytea;not null" json:"-"`
	MIME      string    `gorm:"size:32;not null" json:"mime"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
}

func (Receipt) TableName() string { return "wallet_withdrawal_receipts" }

// UserState serializes email throttling and alert preferences per wallet owner.
type UserState struct {
	UserID                 uint         `gorm:"primarykey;autoIncrement:false" json:"-"`
	LastCodeSentAt         *time.Time   `json:"-"`
	AlertEnabled           bool         `gorm:"not null;default:false" json:"enabled"`
	AlertThreshold         money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"threshold"`
	AlertArmed             bool         `gorm:"not null;default:true" json:"-"`
	AlertLastAttemptAt     *time.Time   `json:"-"`
	AlertLastSentAt        *time.Time   `json:"last_sent_at"`
	AlertLastTransactionID uint         `gorm:"not null;default:0" json:"-"`
	UpdatedAt              time.Time    `json:"-"`
}

func (UserState) TableName() string { return "wallet_user_states" }
