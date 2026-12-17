package domain

import (
	"errors"
	"strings"
	"time"
)

var ErrProofClaimed = errors.New("wallet transfer already accounted for")

// Each saved destination authorizes only one (account, address, asset, network) tuple.
// OKX independently enforces its address book when the transfer is submitted.
type EVMBinding struct {
	ID           string    `gorm:"primaryKey;size:32" json:"id"`
	ConnectionID uint      `gorm:"index;uniqueIndex:evm_route" json:"-"`
	Account      string    `gorm:"size:64;uniqueIndex:evm_route" json:"-"`
	Address      string    `gorm:"size:42;uniqueIndex:evm_route" json:"address"`
	Asset        string    `gorm:"size:24;uniqueIndex:evm_route" json:"asset"`
	Chain        string    `gorm:"size:96;uniqueIndex:evm_route" json:"chain"`
	Contract     string    `json:"contract"`
	Anysh        bool      `gorm:"not null;default:false" json:"anysh,omitempty"`
	Label        string    `json:"label"`
	CreatedAt    time.Time `json:"created_at"`
}

type EVMNetwork struct {
	Chain     string `json:"chain"`
	Contract  string `json:"contract"`
	Fee       string `json:"fee"`
	Minimum   string `json:"minimum"`
	Maximum   string `json:"maximum"`
	Precision int32  `json:"precision"`
}

// BitgetWithdrawal is a manually confirmed transfer. Empty BindingID indicates legacy Polygon. Its slot is independent
// of supplier funding and remains occupied while OKX might still settle it.
type BitgetWithdrawal struct {
	Deposit           *AnyshDeposit `gorm:"-" json:"-"`
	ToExchange        bool          `json:"to_exchange,omitempty"`
	BindingID         string        `json:"binding_id,omitempty"`
	Asset             string        `json:"asset,omitempty"`
	Contract          string        `json:"contract,omitempty"`
	ID                string        `gorm:"primaryKey;size:32" json:"id"`
	ConnectionID      uint          `gorm:"index" json:"connection_id"`
	Slot              *uint         `gorm:"uniqueIndex" json:"-"`
	Revision          uint          `json:"-"`
	State             string        `json:"state"`
	Net               string        `json:"net"`
	Fee               string        `json:"fee"`
	Total             string        `json:"total"`
	Chain             string        `json:"chain"`
	Address           string        `json:"address"`
	ClientID          string        `gorm:"uniqueIndex;size:32" json:"client_id"`
	WithdrawalID      string        `json:"withdrawal_id,omitempty"`
	OKXState          string        `json:"okx_state,omitempty"`
	TxID              string        `json:"tx_id,omitempty"`
	ReceiptState      string        `json:"receipt_state,omitempty"`
	ReceivedAmount    string        `json:"received_amount,omitempty"`
	ReceivedAt        *time.Time    `json:"received_at,omitempty"`
	ReceiptCheckedAt  *time.Time    `json:"receipt_checked_at,omitempty"`
	NextReceiptCheck  *time.Time    `gorm:"index" json:"-"`
	ReceiptLeaseUntil *time.Time    `json:"-"`
	ReceiptAttempt    uint          `gorm:"default:0" json:"-"`
	ReceiptProof      *string       `gorm:"uniqueIndex;size:100" json:"-"`
	Issue             string        `json:"issue,omitempty"`
	Expires           time.Time     `json:"expires"`
	CreatedAt         time.Time     `json:"created_at"`
	UpdatedAt         time.Time     `json:"updated_at"`
}

// Older direct Wallet orders predate the asset and contract columns.
func (row BitgetWithdrawal) CanCheckPolygon() bool {
	if row.BindingID == "" {
		return strings.EqualFold(row.Chain, "USDT-Polygon")
	}
	return row.Asset == "USDT" && (strings.EqualFold(row.Chain, "USDT-Polygon") || strings.EqualFold(row.Chain, "USDT-Polygon (USDT0)")) && strings.EqualFold(row.Contract, PolygonUSDT)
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
