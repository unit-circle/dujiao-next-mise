package domain

import "time"

// AnyshDeposit is observational. Its result must never change withdrawal or accounting state.
type AnyshDeposit struct {
	ID           string     `gorm:"primaryKey;size:32" json:"id"`
	ConnectionID uint       `gorm:"index" json:"-"`
	Source       string     `json:"source"`
	Label        string     `json:"label"`
	Asset        string     `json:"asset"`
	Chain        string     `json:"chain"`
	Address      string     `json:"address"`
	Contract     string     `json:"-"`
	Amount       string     `json:"amount"`
	WalletHash   string     `json:"-"`
	Currency     string     `json:"currency"`
	Baseline     string     `json:"baseline"`
	Balance      string     `json:"balance"`
	Change       string     `json:"change"`
	Outcome      string     `json:"outcome"`
	Evidence     string     `json:"evidence"`
	TxID         string     `json:"tx_id"`
	Overlap      bool       `json:"overlap"`
	Diverged     bool       `json:"-"`
	StartedAt    time.Time  `json:"started_at"`
	CheckedAt    *time.Time `json:"checked_at"`
	BalanceAt    *time.Time `json:"balance_at"`
	ChainAt      *time.Time `json:"chain_at"`
	NextCheck    *time.Time `gorm:"index" json:"-"`
	ClosedAt     *time.Time `json:"closed_at,omitempty"`
	Version      uint       `json:"-"`
}

func (b EVMBinding) Deposit(source, amount string) *AnyshDeposit {
	if !b.Anysh {
		return nil
	}
	return &AnyshDeposit{Source: source, ConnectionID: b.ConnectionID, Label: b.Label, Asset: b.Asset, Chain: b.Chain, Address: b.Address, Contract: b.Contract, Amount: amount, Outcome: "pending", Evidence: "pending"}
}
