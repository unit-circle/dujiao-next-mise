package domain

import (
	"github.com/dujiao-next/internal/shared/money"
	"time"
)

// Receipt and the original commission rows are committed with the wallet
// credit. RequestAmount is empty for an all-available transfer.
type Receipt struct {
	ID                  uint         `gorm:"primaryKey" json:"id"`
	UserID              uint         `gorm:"not null;uniqueIndex:idx_commission_transfer_request" json:"-"`
	RequestID           string       `gorm:"size:64;not null;uniqueIndex:idx_commission_transfer_request" json:"-"`
	RequestAmount       string       `gorm:"size:32;not null" json:"-"`
	Amount              money.Amount `gorm:"type:decimal(20,2);not null" json:"amount"`
	Currency            string       `gorm:"size:16;not null" json:"currency"`
	Balance             money.Amount `gorm:"type:decimal(20,2);not null" json:"balance"`
	Reference           string       `gorm:"size:120;not null;uniqueIndex" json:"reference"`
	WalletTransactionID uint         `gorm:"not null;uniqueIndex" json:"wallet_transaction_id"`
	CreatedAt           time.Time    `json:"created_at"`
}

func (Receipt) TableName() string { return "affiliate_wallet_transfers" }
