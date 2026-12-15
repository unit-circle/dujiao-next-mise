package domain

import "time"

type NumberQuote struct {
	ID           string    `gorm:"primaryKey;type:varchar(36)" json:"id"`
	UserID       uint      `gorm:"not null;index" json:"-"`
	CountryID    int       `json:"country_id"`
	CountryName  string    `json:"country_name"`
	CountryCode  string    `json:"country_code"`
	PoolID       int       `json:"-"`
	CostUSD      string    `json:"-"`
	ExchangeRate string    `json:"-"`
	MarkupCNY    string    `json:"-"`
	PriceCNY     string    `json:"price_cny"`
	ExpiresAt    time.Time `gorm:"index" json:"expires_at"`
	CreatedAt    time.Time `json:"created_at"`
}

func (NumberQuote) TableName() string { return "sms_number_quotes" }

type NumberOrder struct {
	ActualCostUSD     string     `json:"-"`
	ProviderStatus    string     `json:"-"`
	ProviderCheckedAt *time.Time `json:"-"`
	ProviderError     string     `json:"-"`
	PaymentMethod     string     `json:"payment_method"`
	CommerceOrderNo   string     `gorm:"index" json:"commerce_order_no,omitempty"`
	PaymentExpiresAt  *time.Time `json:"payment_expires_at,omitempty"`
	PaymentSynced     bool       `json:"-"`
	ID                string     `gorm:"primaryKey;type:varchar(36)" json:"id"`
	UserID            uint       `gorm:"not null;index" json:"user_id"`
	QuoteID           string     `gorm:"type:varchar(36);not null;uniqueIndex" json:"quote_id"`
	CountryID         int        `json:"country_id"`
	CountryName       string     `json:"country_name"`
	CountryCode       string     `json:"country_code"`
	PoolID            int        `json:"-"`
	CostUSD           string     `json:"-"`
	PriceCNY          string     `json:"price_cny"`
	ProviderID        string     `gorm:"index" json:"-"`
	Status            string     `gorm:"type:varchar(30);index" json:"status"`
	Phone             string     `json:"phone"`
	SMSCode           string     `json:"sms_code"`
	FullSMS           string     `json:"full_sms"`
	ExpiresAt         *time.Time `json:"expires_at"`
	CancelRequested   bool       `json:"cancel_requested"`
	AttemptedAt       *time.Time `json:"-"`
	BusyUntil         time.Time  `json:"-"`
	NextPollAt        time.Time  `gorm:"index" json:"-"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

func (NumberOrder) TableName() string { return "sms_number_orders" }
