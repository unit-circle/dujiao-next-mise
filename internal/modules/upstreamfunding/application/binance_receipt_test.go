package application

import (
	"context"
	"strings"
	"testing"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/shopspring/decimal"
)

type binanceDestFixture struct {
	t        *testing.T
	original d.BinanceOrder
	amount   string
	status   string
}

func (f binanceDestFixture) VerifyDeposit(context.Context, d.EVMBinding, decimal.Decimal) error {
	f.t.Fatal("receipt check must not start a preview")
	return nil
}
func (f binanceDestFixture) Deposit(_ context.Context, row d.BitgetWithdrawal) (string, time.Time, error) {
	if !f.original.ToExchange || row.TxID != f.original.TxID || row.Asset != "USDT" || row.Address != f.original.Address || row.Chain != "USDT-Plasma" || row.Net != "9.9" {
		f.t.Fatal("wrong recipient or network")
	}
	return f.status, time.Now().UTC(), nil
}
func (f binanceDestFixture) PolygonTransaction(_ context.Context, hash, addr string) (*d.WalletTransaction, error) {
	if f.original.ToExchange || f.original.Chain != "MATIC" || hash != f.original.TxID || addr != f.original.Address {
		f.t.Fatal("wrong wallet lookup")
	}
	return &d.WalletTransaction{TxID: hash, Chain: "polygon", Status: "success", At: time.Now().UTC(), Transfers: []d.WalletTransfer{{Kind: "transfer", Contract: d.PolygonUSDT, To: addr, Amount: f.amount, LogIndex: "0x1"}}}, nil
}
func TestBinanceDestinationProof(t *testing.T) {
	for _, tc := range []struct {
		name, chain, amount, status, want string
		exchange                          bool
	}{
		{"wallet", "MATIC", "9.9", "", "received", false},
		{"wrong amount", "MATIC", "10", "", "mismatch", false},
		{"unknown address network", "ETH", "", "", "exchange_only", false},
		{"deposit pending", "XPL", "", "pending", "pending", true},
		{"deposit confirmed", "XPL", "", "received", "received", true},
		{"different deposit", "XPL", "", "mismatch", "mismatch", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := d.BinanceOrder{Binding: "book", State: "completed", Chain: tc.chain, Address: "0x" + strings.Repeat("b", 40), Asset: "USDT", Contract: d.PolygonUSDT, Net: "9.9", Amount: "10", TxID: "0x" + strings.Repeat("c", 64), CreatedAt: time.Now().UTC(), ToExchange: tc.exchange, ReceiptState: "pending"}
			r := binanceDestFixture{t, row, tc.amount, tc.status}
			s := BinanceService{Reader: r, Deposits: r}
			s.checkDestination(t.Context(), &row)
			if row.ReceiptState != tc.want {
				t.Fatalf("got %s, want %s", row.ReceiptState, tc.want)
			}
			if tc.want == "received" {
				if row.ReceiptProof == nil || row.ReceivedAmount != "9.9" || row.ReceivedAt == nil {
					t.Fatal("incomplete receipt")
				}
			} else if row.ReceiptProof != nil || row.ReceivedAmount != "" || row.ReceivedAt != nil {
				t.Fatal("unverified credit")
			}
		})
	}
}
