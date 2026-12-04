package guestclaimdomain

import "time"

// Challenge binds a single-use proof of mailbox ownership to its requesting
// account and storefront. Only a salted digest of the code is persisted.
type Challenge struct {
	Slot       string `gorm:"primaryKey;size:64"`
	UserID     uint   `gorm:"not null;index"`
	TenantID   uint   `gorm:"not null"`
	Email      string `gorm:"size:254;not null"`
	Nonce      string `gorm:"size:64;not null"`
	Digest     string `gorm:"size:64;not null" json:"-"`
	Attempts   int    `gorm:"not null;default:0"`
	SentAt     time.Time
	ExpiresAt  time.Time
	ConsumedAt *time.Time
}

func (Challenge) TableName() string { return "guest_order_claim_challenges" }
