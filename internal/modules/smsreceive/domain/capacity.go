package domain

import "time"

// Capacity is a durable ceiling. Settling a sold use never increases this ceiling.
type Capacity struct {
	ID                uint   `gorm:"primaryKey"`
	Initialized       bool   `gorm:"not null"`
	LimitUses         int    `gorm:"not null"`
	ProviderRemaining int    `gorm:"not null"`
	ProviderAvailable int    `gorm:"not null"`
	ProviderReserved  int    `gorm:"not null"`
	KeyFingerprint    string `gorm:"type:varchar(64);not null"`
	SyncedAt          *time.Time
	SyncToken         string `gorm:"type:varchar(36);not null"`
	SyncUntil         *time.Time
	Error             string `gorm:"type:varchar(80);not null"`
	UpdatedAt         time.Time
}

func (Capacity) TableName() string { return "sms_receive_capacity" }

// Allocation is one promise. held -> committed does not change the amount held
// against capacity. Its returned units are freed only after entitlement revocation.
type Allocation struct {
	ID           uint   `gorm:"primaryKey"`
	Reference    string `gorm:"type:varchar(120);not null;uniqueIndex"`
	OrderID      uint   `gorm:"not null;index"`
	UserID       uint   `gorm:"not null"`
	Uses         int    `gorm:"not null"`
	ReturnedUses int    `gorm:"not null"`
	State        string `gorm:"type:varchar(16);not null;index"`
	ExpiresAt    *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (Allocation) TableName() string { return "sms_receive_allocations" }

type RefundReservation struct {
	ID                     uint   `gorm:"primaryKey"`
	RequestKey             string `gorm:"type:varchar(160);not null;uniqueIndex"`
	OrderID                uint   `gorm:"not null;index"`
	UserID                 uint   `gorm:"not null"`
	Uses                   int    `gorm:"not null"`
	TotalUses              int    `gorm:"not null"`
	PreviouslyRefundedUses int    `gorm:"not null"`
	State                  string `gorm:"type:varchar(16);not null;index"`
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

func (RefundReservation) TableName() string { return "sms_receive_refund_reservations" }

type RefundPart struct {
	ID            uint `gorm:"primaryKey"`
	ReservationID uint `gorm:"not null;index"`
	GrantID       uint `gorm:"not null;index"`
	CardID        uint `gorm:"not null;index"`
	Uses          int  `gorm:"not null"`
}

func (RefundPart) TableName() string { return "sms_receive_refund_parts" }
