package application_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
)

const receiptHash = "0x1122334455667788990011223344556677889900112233445566778899001122"

type exchangeRead func(context.Context, string) (*d.WithdrawalReceipt, error)

func (f exchangeRead) WithdrawalReceipt(ctx context.Context, key string) (*d.WithdrawalReceipt, error) {
	return f(ctx, key)
}

type chainRead func(context.Context, string, string) (*d.WalletTransaction, error)

func (f chainRead) PolygonTransaction(ctx context.Context, hash, addr string) (*d.WalletTransaction, error) {
	return f(ctx, hash, addr)
}

func oldWalletOrder(t *testing.T, f *walletFixture, id string) d.BitgetWithdrawal {
	t.Helper()
	row := d.BitgetWithdrawal{ID: id, ClientID: "W" + id, ConnectionID: 1, State: "completed", Net: "8.5", Chain: "USDT-Polygon", Address: walletAddr, WithdrawalID: "wd" + id}
	if err := f.db.ReserveBitget(&row); err != nil {
		t.Fatal(err)
	}
	return row
}

func okxCompleted(t *testing.T, row d.BitgetWithdrawal) exchangeRead {
	return func(_ context.Context, key string) (*d.WithdrawalReceipt, error) {
		t.Helper()
		if key != row.ClientID {
			t.Fatalf("wrong client reference %q", key)
		}
		return &d.WithdrawalReceipt{WdID: row.WithdrawalID, State: "2", TxID: receiptHash}, nil
	}
}

func transferFixture() d.WalletTransaction {
	return d.WalletTransaction{TxID: receiptHash, Chain: "polygon", Status: "success", At: time.Now().UTC(), Transfers: []d.WalletTransfer{
		{Kind: "transfer", Contract: d.PolygonUSDT, To: walletAddr, Amount: "8.500000", LogIndex: "0x10"},
	}}
}

func TestWalletReceiptNeedsMatchingFinalTransfer(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		change     func(*d.WalletTransaction)
	}{
		{"match", "received", func(*d.WalletTransaction) {}},
		{"wrong-hash", "mismatch", func(tx *d.WalletTransaction) { tx.TxID += "ff" }},
		{"wrong-chain", "mismatch", func(tx *d.WalletTransaction) { tx.Chain = "ethereum" }},
		{"wrong-address", "mismatch", func(tx *d.WalletTransaction) { tx.Transfers[0].To = testAddress }},
		{"wrong-asset", "mismatch", func(tx *d.WalletTransaction) { tx.Transfers[0].Contract = testAddress }},
		{"wrong-amount", "mismatch", func(tx *d.WalletTransaction) { tx.Transfers[0].Amount = "8.500001" }},
		{"approval", "mismatch", func(tx *d.WalletTransaction) { tx.Transfers[0].Kind = "approve" }},
		{"missing-proof", "mismatch", func(tx *d.WalletTransaction) { tx.Transfers[0].LogIndex = "" }},
		{"reverted", "failed", func(tx *d.WalletTransaction) { tx.Status = "failed" }},
		{"unfinalized", "pending", func(tx *d.WalletTransaction) { tx.Status = "pending" }},
		{"old-tx", "mismatch", func(tx *d.WalletTransaction) { tx.At = time.Now().Add(-time.Hour) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, p, _ := bitgetFixture(t)
			old := oldWalletOrder(t, f, "1")
			result, err := f.service.CheckReceipt(t.Context(), p.ConnectionID, okxCompleted(t, old), chainRead(func(_ context.Context, hash, addr string) (*d.WalletTransaction, error) {
				if hash != receiptHash || addr != walletAddr {
					t.Fatal(hash, addr)
				}
				tx := transferFixture()
				tc.change(&tx)
				return &tx, nil
			}), old.ID)
			if err != nil || result.State != "completed" || result.ReceiptState != tc.want || result.TxID != receiptHash || result.OKXState != "2" || result.ReceiptCheckedAt == nil || f.paid.Load() != 0 {
				t.Fatal(result, err)
			}
			if tc.want == "received" {
				if result.ReceivedAmount != "8.5" || result.ReceivedAt == nil || result.ReceiptProof == nil || result.NextReceiptCheck != nil {
					t.Fatal(result)
				}
			} else if result.ReceivedAt != nil || result.ReceiptProof != nil || result.ReceivedAmount != "" {
				t.Fatal(result)
			}
		})
	}
}

func TestWalletReceiptMissingAndMismatchedExchangeEvidence(t *testing.T) {
	f, p, _ := bitgetFixture(t)
	old := oldWalletOrder(t, f, "2")
	wallet := chainRead(func(context.Context, string, string) (*d.WalletTransaction, error) {
		t.Fatal("queried chain without matching OKX receipt")
		return nil, nil
	})
	row, err := f.service.CheckReceipt(t.Context(), p.ConnectionID, nil, nil, old.ID)
	if err != nil || row.ReceiptState != "unconfigured" {
		t.Fatal(row, err)
	}
	row, err = f.service.CheckReceipt(t.Context(), p.ConnectionID, exchangeRead(func(context.Context, string) (*d.WithdrawalReceipt, error) { return nil, nil }), wallet, old.ID)
	if err != nil || row.ReceiptState != "pending" || row.TxID != "" || row.NextReceiptCheck == nil {
		t.Fatal(row, err)
	}
	row, err = f.service.CheckReceipt(t.Context(), p.ConnectionID, exchangeRead(func(context.Context, string) (*d.WithdrawalReceipt, error) {
		return &d.WithdrawalReceipt{WdID: "another-account", State: "2", TxID: receiptHash}, nil
	}), wallet, old.ID)
	if err == nil || row.ReceiptState != "check_failed" || row.TxID != "" || row.WithdrawalID != old.WithdrawalID || row.ReceiptLeaseUntil != nil {
		t.Fatal(row, err)
	}
	row, err = f.service.CheckReceipt(t.Context(), p.ConnectionID, okxCompleted(t, old), chainRead(func(context.Context, string, string) (*d.WalletTransaction, error) { return nil, errors.New("offline") }), old.ID)
	if err == nil || row.ReceiptState != "check_failed" || row.TxID != receiptHash || row.NextReceiptCheck == nil {
		t.Fatal(row, err)
	}
}

func TestWalletReceiptConcurrentAndBatchedWithdrawals(t *testing.T) {
	f, p, _ := bitgetFixture(t)
	first := oldWalletOrder(t, f, "1")
	second := oldWalletOrder(t, f, "2")
	var reads atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	reader := chainRead(func(context.Context, string, string) (*d.WalletTransaction, error) {
		if reads.Add(1) == 1 {
			close(started)
			<-release
		}
		tx := transferFixture()
		return &tx, nil
	})
	done := make(chan error, 1)
	go func() {
		_, err := f.service.CheckReceipt(t.Context(), p.ConnectionID, okxCompleted(t, first), reader, first.ID)
		done <- err
	}()
	<-started
	_, err := f.service.CheckReceipt(t.Context(), p.ConnectionID, okxCompleted(t, first), reader, first.ID)
	close(release)
	if firstErr := <-done; err != nil || firstErr != nil || reads.Load() != 1 {
		t.Fatal(err, firstErr, reads.Load())
	}
	secondRow, err := f.service.CheckReceipt(t.Context(), p.ConnectionID, okxCompleted(t, second), reader, second.ID)
	if err != nil || secondRow.ReceiptState != "mismatch" {
		t.Fatal(secondRow, err)
	}
	// A second distinct Transfer for the same receiver and amount can settle the second withdrawal.
	secondRow, err = f.service.CheckReceipt(t.Context(), p.ConnectionID, nil, chainRead(func(context.Context, string, string) (*d.WalletTransaction, error) {
		tx := transferFixture()
		secondLog := tx.Transfers[0]
		secondLog.LogIndex = "17"
		tx.Transfers = append(tx.Transfers, secondLog)
		return &tx, nil
	}), second.ID)
	if err != nil || secondRow.ReceiptState != "received" || secondRow.ReceiptProof == nil || *secondRow.ReceiptProof != receiptHash+":17" {
		t.Fatal(secondRow, err)
	}
}

func TestWalletReceiptQueueAdvancesPastFirstPage(t *testing.T) {
	f, p, _ := bitgetFixture(t)
	for i := 0; i < 8; i++ {
		oldWalletOrder(t, f, fmt.Sprint(i))
	}
	queue, err := f.db.DueBitgetChecks(time.Now(), 4)
	if err != nil || len(queue) != 0 {
		t.Fatal(queue, err)
	}
	if err = f.db.SaveBitgetCredentials(p, "test"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	first, err := f.db.DueBitgetChecks(now, 4)
	if err != nil || len(first) != 4 {
		t.Fatal(first, err)
	}
	seen := map[string]bool{}
	for _, row := range first {
		seen[row.ID] = true
		if err = f.db.DeferBitgetCheck(row, now); err != nil {
			t.Fatal(err)
		}
	}
	second, err := f.db.DueBitgetChecks(now, 4)
	if err != nil || len(second) != 4 {
		t.Fatal(second, err)
	}
	for _, row := range second {
		if seen[row.ID] {
			t.Fatal("starved next batch", row.ID)
		}
	}
}

func TestAddressBookPolygonBackfill(t *testing.T) {
	f, p, _ := bitgetFixture(t)
	row := d.BitgetWithdrawal{ID: "polygon-book", BindingID: "book", ClientID: "old", ConnectionID: p.ConnectionID, State: "completed", Net: "8.5", Chain: "USDT-Polygon", Asset: "USDT", Contract: d.PolygonUSDT, Address: walletAddr, WithdrawalID: "w1", OKXState: "2", TxID: receiptHash, ReceiptState: "exchange_only"}
	if err := f.db.ReserveBitget(&row); err != nil {
		t.Fatal(err)
	}
	reader := chainRead(func(_ context.Context, hash, addr string) (*d.WalletTransaction, error) {
		if hash != receiptHash || addr != walletAddr {
			t.Fatal("wrong reference")
		}
		tx := transferFixture()
		return &tx, nil
	})
	got, err := f.service.CheckReceipt(t.Context(), p.ConnectionID, nil, reader, row.ID)
	if err != nil || got.ReceiptState != "received" || got.ReceivedAmount != "8.5" || got.ReceiptCheckedAt == nil || got.ReceivedAt == nil {
		t.Fatal(got, err)
	}
}
