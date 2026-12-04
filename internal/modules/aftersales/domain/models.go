package domain

import "time"

// Request is a durable, operator-reviewed saga. The active-order uniqueness
// constraint prevents two different client request IDs refunding the same item.
type Request struct {
	ID                 uint       `gorm:"primaryKey" json:"id"`
	RequestKey         string     `gorm:"type:varchar(100);not null;uniqueIndex" json:"-"`
	ActiveOrderID      *uint      `gorm:"uniqueIndex" json:"-"`
	OrderID            uint       `gorm:"not null;index" json:"order_id"`
	OrderNo            string     `gorm:"type:varchar(100);not null;index" json:"order_no"`
	ParentOrderNo      string     `gorm:"type:varchar(100);not null;default:'';index" json:"-"`
	UserID             uint       `gorm:"not null;index" json:"-"`
	WalletUserID       uint       `gorm:"not null;default:0" json:"-"`
	Kind               string     `gorm:"type:varchar(20);not null" json:"kind"`
	Status             string     `gorm:"type:varchar(32);not null;index" json:"status"`
	RequestedAmount    string     `gorm:"type:varchar(40);not null" json:"requested_amount"`
	ApprovedAmount     string     `gorm:"type:varchar(40);not null;default:'0.00'" json:"approved_amount"`
	Currency           string     `gorm:"type:varchar(8);not null" json:"currency"`
	Uses               int        `gorm:"not null;default:0" json:"uses"`
	RefundedUsesBefore int        `gorm:"not null;default:0" json:"-"`
	TotalUses          int        `gorm:"not null;default:0" json:"total_uses"`
	Reason             string     `gorm:"type:varchar(1000);not null" json:"reason"`
	AdminNote          string     `gorm:"type:varchar(1000);not null;default:''" json:"admin_note"`
	ApprovedBy         uint       `gorm:"not null;default:0" json:"-"`
	UpstreamStatus     string     `gorm:"type:varchar(40);not null;default:''" json:"upstream_status"`
	Deadline           *time.Time `json:"deadline"`
	CashStatus         string     `gorm:"type:varchar(16);not null;default:'none'" json:"cash_status"`
	CashAmount         string     `gorm:"type:varchar(40);not null;default:'0.00'" json:"cash_amount"`
	CashChannel        string     `gorm:"type:varchar(16);not null;default:''" json:"cash_channel"`
	CashRecipient      string     `gorm:"type:varchar(300);not null;default:''" json:"-"`
	PayoutReference    string     `gorm:"type:varchar(200);not null;default:''" json:"-"`
	CashAttempt        uint       `gorm:"not null;default:0" json:"-"`
	ProcurementID      uint       `gorm:"not null;default:0;index" json:"-"`
	ProviderOrderID    string     `gorm:"type:varchar(180);not null;default:'';index" json:"-"`
	CashAdmin          uint       `gorm:"not null;default:0" json:"-"`
	LockToken          string     `gorm:"type:varchar(40);not null;default:''" json:"-"`
	LockedUntil        *time.Time `json:"-"`
	NextAttemptAt      time.Time  `gorm:"index" json:"-"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

func (Request) TableName() string { return "aftersales_requests" }

type Audit struct {
	ID        uint   `gorm:"primaryKey"`
	RequestID uint   `gorm:"not null;index"`
	AdminID   uint   `gorm:"not null"`
	Action    string `gorm:"type:varchar(40);not null"`
	Note      string `gorm:"type:varchar(1000);not null"`
	CreatedAt time.Time
}

func (Audit) TableName() string { return "aftersales_audits" }
