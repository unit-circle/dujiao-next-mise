package domain

import (
	"github.com/dujiao-next/internal/shared/money"
	"time"
)

const (
	Pending = "pending"
	Claimed = "claimed"
)

// Credit is a liability created by one verified, unfulfilled guest payment.
// It is not an order total or an inference from a historical refund record.
type Credit struct {
	ID                  uint         `gorm:"primarykey" json:"id"`
	PaymentID           uint         `gorm:"uniqueIndex;not null" json:"payment_id"`
	OrderID             uint         `gorm:"index;not null" json:"order_id"`
	TenantID            uint         `gorm:"index:idx_guest_cash_owner,priority:1;not null;default:0" json:"-"`
	GuestEmail          string       `gorm:"index:idx_guest_cash_owner,priority:2;size:254;not null" json:"-"`
	Amount              money.Amount `gorm:"type:decimal(20,2);not null" json:"amount"`
	Currency            string       `gorm:"size:16;not null" json:"currency"`
	Status              string       `gorm:"index:idx_guest_cash_owner,priority:3;size:16;not null" json:"status"`
	PaymentAmount       money.Amount `gorm:"type:decimal(20,2);not null" json:"-"`
	PaymentCurrency     string       `gorm:"size:16;not null" json:"-"`
	FeeAmount           money.Amount `gorm:"type:decimal(20,2);not null" json:"-"`
	FeePolicy           string       `gorm:"size:32;not null" json:"-"`
	ProviderRef         string       `gorm:"size:255;not null" json:"-"`
	PaymentPaidAt       time.Time    `gorm:"not null" json:"-"`
	EvidenceVersion     uint         `gorm:"not null" json:"-"`
	EvidenceHash        string       `gorm:"size:64;not null" json:"-"`
	ClaimedUserID       uint         `gorm:"index;not null;default:0" json:"-"`
	WalletTransactionID uint         `gorm:"not null;default:0" json:"-"`
	ClaimedAt           *time.Time   `json:"-"`
	CreatedAt           time.Time    `json:"created_at"`
	UpdatedAt           time.Time    `json:"updated_at"`
}

func (Credit) TableName() string { return "guest_cash_credits" }
