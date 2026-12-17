package domain

import "time"

const (
	BinanceSupplierChain = "USDT-BSC"
	BSCUSDT              = "0x55d398326f99059ff775485246999027b3197955"
)

// A separate, single-use preview. Only its creator may confirm it.
type BinanceOrder struct {
	Deposit          *AnyshDeposit `gorm:"-" json:"-"`
	ID               string        `gorm:"primaryKey;size:32" json:"id"`
	ConnectionID     uint          `gorm:"index" json:"-"`
	Slot             *uint         `gorm:"uniqueIndex" json:"-"`
	AdminID          uint          `json:"-"`
	Account          string        `json:"-"`
	Binding          string        `json:"binding"`
	Asset            string        `json:"asset"`
	Chain            string        `json:"chain"`
	Address          string        `json:"address"`
	Label            string        `json:"label"`
	Contract         string        `json:"contract"`
	Amount           string        `json:"amount"`
	Fee              string        `json:"fee"`
	State            string        `json:"state"`
	RejectCode       int           `json:"reject_code,omitempty"`
	RemoteID         string        `json:"remote_id,omitempty"`
	ToExchange       bool          `json:"to_exchange,omitempty"`
	Net              string        `json:"net,omitempty"`
	ActualFee        string        `json:"actual_fee,omitempty"`
	ReceiptState     string        `json:"receipt_state,omitempty"`
	ReceiptCheckedAt *time.Time    `json:"receipt_checked_at,omitempty"`
	ReceivedAt       *time.Time    `json:"received_at,omitempty"`
	ReceivedAmount   string        `json:"received_amount,omitempty"`
	ReceiptProof     *string       `gorm:"uniqueIndex;size:100" json:"-"`
	NextCheck        *time.Time    `gorm:"index" json:"-"`
	CheckAttempt     uint          `gorm:"default:0" json:"-"`
	TxID             string        `json:"tx_id,omitempty"`
	Expires          time.Time     `json:"expires"`
	CreatedAt        time.Time     `json:"created_at"`
	UpdatedAt        time.Time     `json:"updated_at"`
}

// Only deterministic pre-execution errors may release the withdrawal slot.
type BinanceRejection struct{ Code int }

func (e *BinanceRejection) Error() string { return "bn_rejected" }

type BinanceNetwork struct {
	Chain    string `json:"chain"`
	Contract string `json:"contract"`
	Minimum  string `json:"minimum"`
	Maximum  string `json:"maximum"`
	Step     string `json:"step"`
	Fee      string `json:"fee"`
}

func (row BinanceOrder) Matches(b EVMBinding) bool {
	return row.Binding == b.ID && row.Address == b.Address && row.Label == b.Label && row.Asset == b.Asset && row.Chain == b.Chain && row.Contract == b.Contract
}
