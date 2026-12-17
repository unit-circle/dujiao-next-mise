package domain

import "time"

// BitgetPayout is a transfer FROM the UTA funding account. BitgetWithdrawal tracks OKX outbound transfers.
type BitgetPayout struct {
	Deposit      *AnyshDeposit `gorm:"-" json:"-"`
	ID           string        `gorm:"primaryKey;size:32" json:"id"`
	ConnectionID uint          `gorm:"index" json:"-"`
	Slot         *uint         `gorm:"uniqueIndex" json:"-"`
	AdminID      uint          `json:"-"`
	Revision     uint          `json:"-"`
	Binding      string        `json:"binding"`
	Label        string        `json:"label"`
	Address      string        `json:"address"`
	Asset        string        `json:"asset"`
	Chain        string        `json:"chain"`
	Contract     string        `json:"contract"`
	Amount       string        `json:"amount"`
	Fee          string        `json:"fee"`
	State        string        `json:"state"`
	Code         string        `json:"code,omitempty"`
	RemoteID     string        `json:"remote_id,omitempty"`
	TxID         string        `json:"tx_id,omitempty"`
	ActualFee    string        `json:"actual_fee,omitempty"`
	CheckedAt    *time.Time    `json:"checked_at,omitempty"`
	NextCheck    *time.Time    `gorm:"index" json:"-"`
	Attempt      uint          `json:"-"`
	Expires      time.Time     `json:"expires"`
	CreatedAt    time.Time     `json:"created_at"`
}

const BitgetBook = "preview:bitget"

type ExchangeRoute struct {
	Chain      string `json:"chain"`
	Contract   string `json:"contract"`
	Deposit    bool   `json:"deposit"`
	Withdraw   bool   `json:"withdraw"`
	Minimum    string `json:"minimum"`
	Fee        string `json:"fee"`
	DepositMin string `json:"deposit_min"`
	Scale      int    `json:"scale"`
	Step       string `json:"step"`
}
