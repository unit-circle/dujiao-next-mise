package domain

import (
	"errors"
	"time"
)

var ErrProofClaimed = errors.New("wallet transfer already accounted for")

// BitgetWithdrawal is a manually confirmed transfer. Its slot is independent
// of supplier funding and remains occupied while OKX might still settle it.
type BitgetWithdrawal struct {
	ID                string     `gorm:"primaryKey;size:32" json:"id"`
	ConnectionID      uint       `gorm:"index" json:"connection_id"`
	Slot              *uint      `gorm:"uniqueIndex" json:"-"`
	Revision          uint       `json:"-"`
	State             string     `json:"state"`
	Net               string     `json:"net"`
	Fee               string     `json:"fee"`
	Total             string     `json:"total"`
	Chain             string     `json:"chain"`
	Address           string     `json:"address"`
	ClientID          string     `gorm:"uniqueIndex;size:32" json:"client_id"`
	WithdrawalID      string     `json:"withdrawal_id,omitempty"`
	OKXState          string     `json:"okx_state,omitempty"`
	TxID              string     `json:"tx_id,omitempty"`
	ReceiptState      string     `json:"receipt_state,omitempty"`
	ReceivedAmount    string     `json:"received_amount,omitempty"`
	ReceivedAt        *time.Time `json:"received_at,omitempty"`
	ReceiptCheckedAt  *time.Time `json:"receipt_checked_at,omitempty"`
	NextReceiptCheck  *time.Time `gorm:"index" json:"-"`
	ReceiptLeaseUntil *time.Time `json:"-"`
	ReceiptAttempt    uint       `gorm:"default:0" json:"-"`
	ReceiptProof      *string    `gorm:"uniqueIndex;size:100" json:"-"`
	Issue             string     `json:"issue,omitempty"`
	Expires           time.Time  `json:"expires"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

// WalletTransaction represents finalized chain evidence returned by the wallet reader.
type WalletTransaction struct {
	TxID, Chain, Status string
	At                  time.Time
	Transfers           []WalletTransfer
}

type WalletTransfer struct {
	Kind, Contract, To, Amount, LogIndex string
}
