package application

import (
	"context"
	"errors"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
	"time"
)

type observationStore struct {
	row         d.AnyshDeposit
	state, hash string
}

func (r *observationStore) AnyshTransfer(d.AnyshDeposit) (string, string, string, error) {
	return r.state, r.hash, "10", nil
}
func (r *observationStore) SaveAnysh(v d.AnyshDeposit) error { r.row = v; return nil }

func TestAnyshEvidence(t *testing.T) {
	for mode, want := range map[string]string{
		"exact": "likely", "late": "waiting", "overlap": "ambiguous", "extra": "ambiguous", "other_coin": "unsupported",
		"unsupported": "unsupported", "stale": "mismatch", "wrong_address": "mismatch", "wrong_token": "mismatch", "duplicate": "mismatch", "replaced": "changed", "no_snapshot": "noBaseline", "expired": "review", "retry": "unavailable", "no_tx": "pending", "rejected": "failed", "reorg": "checking", "no_rpc": "checking", "reversal": "ambiguous",
	} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			store := &observationStore{state: "completed", hash: "0x" + strings.Repeat("a", 64)}
			var baseline BalanceSampler = func(context.Context) (string, string, string, error) { return "12.50", "USD", "key", nil }
			binding := d.EVMBinding{Asset: "USDC", Address: "address", Contract: "contract"}
			require.Nil(t, baseline.capture(ctx, binding.Deposit("okx", "10"), "ignored"))
			binding.Anysh = true
			v := baseline.capture(ctx, binding.Deposit("okx", "10"), "id")
			at := time.Now().UTC()
			value := "22.50"
			key := "key"
			move := d.WalletTransfer{Kind: "transfer", Amount: "10.00", To: v.Address, Contract: v.Contract}
			switch mode {
			case "late":
				value = "12.5"
			case "extra":
				value = "22.51"
			case "overlap":
				v.Overlap = true
			case "other_coin":
				v.Asset = "ETH"
			case "stale":
				at = at.Add(-24 * time.Hour)
			case "wrong_address":
				move.To = "other"
			case "wrong_token":
				move.Contract = "other"
			case "replaced":
				key = "new"
			case "no_snapshot":
				v.Baseline = ""
			case "expired":
				v.StartedAt = at.Add(-2 * time.Hour)
			case "no_tx":
				store.hash = ""
			case "rejected":
				store.state = "rejected"
			case "reversal":
				v.Change = "10"
				value = "12.50"
			}
			m := DepositMonitor{DB: store, Balance: func(context.Context) (string, string, string, error) {
				if mode == "retry" {
					return "", "", "", errors.New("offline")
				}
				return value, "USD", key, nil
			}, Evidence: func(context.Context, d.AnyshDeposit) (*d.WalletTransaction, error) {
				if mode == "reorg" {
					return nil, nil
				}
				if mode == "no_rpc" {
					return nil, errors.New("offline")
				}
				tx := &d.WalletTransaction{Status: "success", At: at, TxID: store.hash, Transfers: []d.WalletTransfer{move}}
				if mode == "duplicate" {
					tx.Transfers = append(tx.Transfers, move)
				}
				if mode == "unsupported" {
					tx.Status = "unsupported"
				}
				return tx, nil
			}}
			require.NoError(t, m.Check(ctx, *v))
			require.Equal(t, want, store.row.Outcome)
			require.NotEqual(t, store.row.ClosedAt == nil, store.row.NextCheck == nil)
			if mode == "late" {
				value = "22.50"
				m.Evidence = nil // already finalized
				require.NoError(t, m.Check(ctx, store.row))
				require.Equal(t, "likely", store.row.Outcome)
			}
		})
	}
}
