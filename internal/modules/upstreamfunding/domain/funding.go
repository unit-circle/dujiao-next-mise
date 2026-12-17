package domain

import "time"

// One policy belongs to one upstream connection. Secrets never reach an API response.
type FundingPolicy struct {
	ConnectionID    uint     `gorm:"primaryKey;autoIncrement:false" json:"connection_id"`
	SupplierKeyHash string   `gorm:"uniqueIndex" json:"-"`
	Secrets         string   `json:"-"`
	BinanceSecrets  string   `json:"-"`
	AnyshSecrets    string   `json:"-"`
	PayoutSecrets   string   `json:"-"`
	ExchangeSecrets string   `json:"-"`
	ExchangeAddress string   `json:"exchange_address"`
	BitgetSecrets   string   `json:"-"`
	Address         string   `json:"address"`
	ExtraAddresses  []string `gorm:"serializer:json;type:text" json:"extra_addresses"`
	BitgetAddress   string   `json:"bitget_address"`
	Enabled         bool     `json:"enabled"`
	Threshold       string   `json:"threshold"`
	Target          string   `json:"target"`
	AutoLimit       string   `json:"auto_limit"`
	Revision        uint     `json:"revision"`
}
type FundingOrder struct {
	// Empty source identifies historical and new OKX top-ups.
	Source       string `json:"source,omitempty"`
	BinanceChain string `json:"binance_chain,omitempty"`
	BinanceAdmin uint   `json:"-"`
	Total        string `json:"total,omitempty"`
	TxID         string `json:"tx_id,omitempty"`
	ID           string `gorm:"primaryKey;size:32" json:"id"`
	ConnectionID uint   `gorm:"index" json:"connection_id"`
	// Unique while in flight; NULL releases the slot only on a definitive terminal state.
	Slot           *uint     `gorm:"uniqueIndex" json:"-"`
	ReviewRequired bool      `json:"review_required,omitempty"`
	Automatic      bool      `json:"automatic"`
	State          string    `json:"state"`
	USD            string    `json:"usd"`
	Net            string    `json:"net"`
	Fee            string    `json:"fee"`
	Chain          string    `json:"chain"`
	Address        string    `json:"address"`
	SupplierID     string    `json:"-"`
	TradeID        string    `json:"-"`
	WithdrawalID   string    `json:"withdrawal_id,omitempty"`
	Issue          string    `json:"issue,omitempty"`
	Revision       uint      `json:"-"`
	Expires        time.Time `json:"expires"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}
