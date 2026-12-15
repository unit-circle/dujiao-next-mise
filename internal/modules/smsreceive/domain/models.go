package domain

import "time"

type Settings struct {
	ID                  uint   `gorm:"primaryKey"`
	Enabled             bool   `gorm:"not null"`
	APIKeyEncrypted     string `gorm:"type:text;not null" json:"-"`
	CostPerUse          string `gorm:"type:varchar(40);not null"`
	SMSPoolKeyEncrypted string `gorm:"type:text;not null;default:''" json:"-"`
	SMSPoolExchangeRate string `gorm:"type:varchar(40);not null;default:''"`
	SMSPoolMarkupCNY    string `gorm:"type:varchar(40);not null;default:''"`
	SMSPoolEnabled      bool   `gorm:"not null;default:false"`
	UpdatedAt           time.Time
}

func (Settings) TableName() string { return "sms_receive_settings" }

type Offer struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	ProductID uint      `gorm:"not null;uniqueIndex:idx_sms_receive_offer,priority:1" json:"product_id"`
	SKUID     uint      `gorm:"column:sku_id;not null;uniqueIndex:idx_sms_receive_offer,priority:2" json:"sku_id"`
	Uses      int       `gorm:"not null" json:"uses"`
	Mode      string    `gorm:"type:varchar(16);not null" json:"mode"`
	Enabled   bool      `gorm:"not null" json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (Offer) TableName() string { return "sms_receive_offers" }

// Account is a per-user transaction lock; balances are derived from grants.
type Account struct {
	UserID    uint `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt time.Time
}

func (Account) TableName() string { return "sms_receive_accounts" }

type Grant struct {
	ID           uint   `gorm:"primaryKey"`
	Source       string `gorm:"type:varchar(160);not null;uniqueIndex"`
	UserID       uint   `gorm:"not null;index"`
	OrderID      uint   `gorm:"not null;index"`
	Uses         int    `gorm:"not null"`
	ReservedUses int    `gorm:"not null"`
	ChargedUses  int    `gorm:"not null"`
	FrozenUses   int    `gorm:"not null;default:0"`
	RefundedUses int    `gorm:"not null;default:0"`
	Revoked      bool   `gorm:"not null"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (Grant) TableName() string { return "sms_receive_grants" }

type Delivery struct {
	ID        uint   `gorm:"primaryKey"`
	OrderID   uint   `gorm:"not null;uniqueIndex"`
	UserID    uint   `gorm:"not null"`
	Mode      string `gorm:"type:varchar(16);not null"`
	Uses      int    `gorm:"not null"`
	Revoked   bool   `gorm:"not null"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (Delivery) TableName() string { return "sms_receive_deliveries" }

type Card struct {
	ID             uint   `gorm:"primaryKey"`
	CodeHash       string `gorm:"type:varchar(64);not null;uniqueIndex" json:"-"`
	CodeEncrypted  string `gorm:"type:text;not null" json:"-"`
	CodeMasked     string `gorm:"type:varchar(40);not null"`
	Name           string `gorm:"type:varchar(120);not null"`
	Uses           int    `gorm:"not null"`
	FrozenUses     int    `gorm:"not null;default:0"`
	RefundedUses   int    `gorm:"not null;default:0"`
	VoidedUses     int    `gorm:"not null;default:0"`
	Status         string `gorm:"type:varchar(16);not null;index"`
	OrderID        uint   `gorm:"not null;index"`
	RedeemedUserID uint   `gorm:"not null;index"`
	ExpiresAt      *time.Time
	RedeemedAt     *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (Card) TableName() string { return "sms_receive_cards" }

type Lease struct {
	ID                  string  `gorm:"type:varchar(36);primaryKey"`
	UserID              uint    `gorm:"not null;index"`
	GrantID             uint    `gorm:"not null;index"`
	RequestKey          string  `gorm:"type:varchar(64);not null;uniqueIndex" json:"-"`
	ProviderJobID       *string `gorm:"type:varchar(128);uniqueIndex" json:"-"`
	Status              string  `gorm:"type:varchar(24);not null;index"`
	Phone               string  `gorm:"type:varchar(40);not null"`
	PhoneReady          bool    `gorm:"not null"`
	SMSCode             string  `gorm:"type:varchar(512);not null"`
	HadSMS              bool    `gorm:"not null"`
	CodeReceivedAt      *time.Time
	ExpiresAt           *time.Time
	QuotaCharged        *bool
	AccountingState     string `gorm:"type:varchar(16);not null"`
	CanChange           bool   `gorm:"not null"`
	CanRelease          bool   `gorm:"not null"`
	LeaseGeneration     *int64
	ExecutionGeneration *int64
	PendingAction       string `gorm:"type:varchar(16);not null"`
	OperationID         string `gorm:"type:varchar(36);not null" json:"-"`
	Error               string `gorm:"type:varchar(80);not null"`
	CostPerUse          string `gorm:"type:varchar(40);not null"`
	NextRefreshAt       time.Time
	RefreshLockUntil    *time.Time
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

func (Lease) TableName() string { return "sms_receive_leases" }

// Operation preserves the same provider idempotency key across retries/restarts.
type Operation struct {
	ID                  string `gorm:"type:varchar(36);primaryKey"`
	LeaseID             string `gorm:"type:varchar(36);not null;index"`
	UserID              uint   `gorm:"not null;index"`
	RequestKey          string `gorm:"type:varchar(64);not null;uniqueIndex" json:"-"`
	ProviderKey         string `gorm:"type:varchar(80);not null;uniqueIndex" json:"-"`
	Action              string `gorm:"type:varchar(16);not null"`
	State               string `gorm:"type:varchar(16);not null"`
	Uncertain           bool   `gorm:"not null"`
	LeaseGeneration     *int64
	ExecutionGeneration *int64
	LockedUntil         *time.Time
	NextAttemptAt       time.Time
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

func (Operation) TableName() string { return "sms_receive_operations" }

type Log struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	Reference string    `gorm:"type:varchar(180);not null;uniqueIndex" json:"reference"`
	UserID    uint      `gorm:"not null;index" json:"user_id"`
	AdminID   uint      `gorm:"not null;default:0" json:"admin_id,omitempty"`
	CardID    uint      `gorm:"not null;default:0" json:"card_id,omitempty"`
	OrderID   uint      `gorm:"not null;index" json:"order_id"`
	LeaseID   string    `gorm:"type:varchar(36);not null;index" json:"lease_id"`
	Kind      string    `gorm:"type:varchar(40);not null" json:"kind"`
	Uses      int       `gorm:"not null" json:"uses"`
	CreatedAt time.Time `json:"created_at"`
}

func (Log) TableName() string { return "sms_receive_logs" }

func MigrationModels() []any {
	return []any{&Settings{}, &Offer{}, &Account{}, &Grant{}, &Delivery{}, &Card{}, &Lease{}, &Operation{}, &Log{}, &Capacity{}, &Allocation{}, &RefundReservation{}, &RefundPart{}, &NumberQuote{}, &NumberOrder{}}
}
