package application

import (
	"context"
	"strings"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/shopspring/decimal"
)

// Capture only for a tagged binding, before claiming the transfer. Never delay
// an already-confirmed withdrawal indefinitely if the optional reader is down.
type BalanceSampler func(context.Context) (balance, currency, fingerprint string, err error)

func (read BalanceSampler) capture(ctx context.Context, v *d.AnyshDeposit, id string) *d.AnyshDeposit {
	if v == nil {
		return nil
	}
	v.ID = id
	v.StartedAt = time.Now().UTC()
	if read != nil {
		short, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		if n, c, h, err := read(short); err == nil {
			v.Baseline = n
			v.Currency = c
			v.WalletHash = h
		}
	}
	next := time.Now().UTC().Add(30 * time.Second)
	v.NextCheck = &next
	return v
}
func equalDepositAmount(raw, net string) bool {
	n, e := decimal.NewFromString(raw)
	m, f := decimal.NewFromString(net)
	return e == nil && f == nil && n.IsPositive() && n.Equal(m)
}

type DepositStore interface {
	AnyshTransfer(d.AnyshDeposit) (string, string, string, error)
	SaveAnysh(d.AnyshDeposit) error
}
type DepositMonitor struct {
	DB       DepositStore
	Balance  BalanceSampler
	Evidence func(context.Context, d.AnyshDeposit) (*d.WalletTransaction, error)
}

func (s DepositMonitor) Check(ctx context.Context, v d.AnyshDeposit) error {
	if v.ClosedAt != nil {
		return nil
	}
	v.Outcome = s.observe(ctx, &v)
	now := time.Now().UTC()
	v.CheckedAt = &now
	v.NextCheck = nil
	expired := now.Sub(v.StartedAt) >= time.Hour
	if expired && v.Outcome != "failed" && v.Outcome != "ambiguous" && v.Outcome != "mismatch" {
		v.Outcome = "review"
	}
	switch v.Outcome {
	case "likely", "failed", "ambiguous", "mismatch", "review", "changed", "unsupported", "noBaseline":
		v.ClosedAt = &now
	default:
		next := now.Add(30 * time.Second)
		if now.Sub(v.StartedAt) > 10*time.Minute {
			next = now.Add(2 * time.Minute)
		}
		v.NextCheck = &next
	}
	return s.DB.SaveAnysh(v)
}

func (s DepositMonitor) observe(ctx context.Context, v *d.AnyshDeposit) string {
	state, tx, net, err := s.DB.AnyshTransfer(*v)
	if err != nil {
		return "unavailable"
	}
	switch state {
	case "failed", "rejected", "cancelled", "blocked", "expired":
		v.Evidence = "failed"
		return "failed"
	case "completed":
	default:
		return "pending"
	}
	if !polygonTxID.MatchString(tx) || net == "" {
		return "pending"
	}
	if v.TxID != "" && (!strings.EqualFold(v.TxID, tx) || net != v.Amount) {
		return "mismatch"
	}
	v.TxID = tx
	v.Amount = net
	if v.Evidence != "matched" {
		proof, err := s.Evidence(ctx, *v)
		switch {
		case err != nil:
			v.Evidence = "unavailable"
		case proof == nil:
			v.Evidence = "pending"
		case proof.Status == "unsupported":
			v.Evidence = "unsupported"
		case proof.Status != "success" || !strings.EqualFold(proof.TxID, v.TxID) || proof.At.Before(v.StartedAt.Add(-time.Minute)) || proof.At.After(time.Now().Add(time.Minute)):
			v.Evidence = "mismatch"
			return "mismatch"
		default:
			hits := 0
			for _, move := range proof.Transfers {
				if strings.EqualFold(move.Contract, v.Contract) && strings.EqualFold(move.To, v.Address) && equalDepositAmount(move.Amount, net) && move.Kind == "transfer" {
					hits++
				}
			}
			if hits != 1 || len(proof.Transfers) != 1 {
				v.Evidence = "mismatch"
				return "mismatch"
			}
			v.Evidence = "matched"
			v.ChainAt = &proof.At
		}
	}
	if v.Baseline == "" || v.WalletHash == "" || s.Balance == nil {
		if v.Evidence == "pending" || v.Evidence == "unavailable" {
			return "checking"
		}
		return "noBaseline"
	}
	value, currency, hash, err := s.Balance(ctx)
	if err != nil {
		return "unavailable"
	}
	if hash != v.WalletHash || currency != v.Currency {
		return "changed"
	}
	before, e1 := decimal.NewFromString(v.Baseline)
	after, e2 := decimal.NewFromString(value)
	want, e3 := decimal.NewFromString(net)
	if e1 != nil || e2 != nil || e3 != nil || !want.IsPositive() {
		return "review"
	}
	delta := after.Sub(before)
	now := time.Now().UTC()
	if v.Change != "" && v.Change != "0" && v.Change != delta.String() {
		v.Diverged = true
	}
	v.BalanceAt = &now
	v.Balance = value
	v.Change = delta.String()
	// USD is compared at face value for stablecoins only, as an indication.
	comparable := currency == v.Asset || currency == "USD" && (v.Asset == "USDT" || v.Asset == "USDC")
	if !delta.IsZero() && !delta.Equal(want) {
		v.Diverged = true
	}
	if v.Evidence == "pending" || v.Evidence == "unavailable" {
		return "checking"
	}
	if v.Overlap || v.Diverged {
		return "ambiguous"
	}
	if !comparable || v.Evidence == "unsupported" {
		return "unsupported"
	}
	if !delta.Equal(want) {
		return "waiting"
	}
	return "likely"
}
