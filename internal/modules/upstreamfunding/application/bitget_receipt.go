package application

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
)

// These ports can only look up existing transfers.
type ExchangeReceiptReader interface {
	WithdrawalReceipt(context.Context, string) (*d.WithdrawalReceipt, error)
}

type WalletReceiptReader interface {
	PolygonTransaction(ctx context.Context, txID, address string) (*d.WalletTransaction, error)
}

var polygonTxID = regexp.MustCompile("^0x[0-9a-fA-F]{64}$")

func (s *BitgetService) CheckReceipt(ctx context.Context, conn uint, exchange ExchangeReceiptReader, wallet WalletReceiptReader, key string) (d.BitgetWithdrawal, error) {
	row, err := s.bitgetOrder(conn, key)
	if err != nil || row.ReceiptState == "received" {
		return row, err
	}
	switch row.State {
	case "submitting", "sent", "completed":
	default:
		return row, nil
	}
	claimed, err := s.db.ClaimBitgetCheck(row, time.Now().UTC())
	if err != nil || !claimed {
		return row, err
	}
	from := row.State
	row.ReceiptAttempt++
	row.ReceiptState = "pending"
	proofs, lookupErr := readWalletReceipt(ctx, &row, exchange, wallet, s.Deposits)
	checked := time.Now().UTC()
	row.ReceiptCheckedAt = &checked
	if lookupErr != nil {
		row.ReceiptState = "check_failed"
	}
	for _, proof := range proofs {
		row.ReceiptState, row.ReceivedAmount, row.ReceiptProof = "received", row.Net, &proof
		row.NextReceiptCheck = nil
		err = s.db.FinishBitgetCheck(row, from)
		if !errors.Is(err, d.ErrProofClaimed) {
			return s.checkedRow(conn, key, err)
		}
	}
	if len(proofs) > 0 {
		row.ReceiptState, row.ReceivedAmount, row.ReceivedAt, row.ReceiptProof = "mismatch", "", nil, nil
	}
	row.NextReceiptCheck = nextReceiptCheck(row, checked)
	if err = s.db.FinishBitgetCheck(row, from); err != nil {
		return s.checkedRow(conn, key, err)
	}
	saved, err := s.bitgetOrder(conn, key)
	if err == nil {
		err = lookupErr
	}
	return saved, err
}

func (s *BitgetService) checkedRow(conn uint, key string, err error) (d.BitgetWithdrawal, error) {
	if err != nil && !errors.Is(err, d.ErrFundingConflict) {
		return d.BitgetWithdrawal{}, err
	}
	return s.bitgetOrder(conn, key)
}

func readWalletReceipt(ctx context.Context, row *d.BitgetWithdrawal, exchange ExchangeReceiptReader, wallet WalletReceiptReader, deposits ...ExchangeDeposits) ([]string, error) {
	if !row.ToExchange && row.BindingID != "" && !row.CanCheckPolygon() && row.State == "completed" {
		row.ReceiptState = "exchange_only"
		return nil, nil
	}
	if !row.ToExchange && row.State == "completed" && wallet == nil {
		row.ReceiptState = "unconfigured"
		return nil, nil
	}
	if row.State != "completed" || row.WithdrawalID == "" || row.OKXState != "2" || !polygonTxID.MatchString(row.TxID) {
		if exchange == nil || row.ClientID == "" {
			return nil, errors.New("missing exchange receipt lookup")
		}
		receipt, err := exchange.WithdrawalReceipt(ctx, row.ClientID)
		if err != nil {
			return nil, err
		}
		if receipt == nil {
			if row.State == "submitting" && row.Issue == "" {
				row.Issue = "no_record"
			}
			return nil, nil
		}
		if receipt.WdID == "" || (row.WithdrawalID != "" && row.WithdrawalID != receipt.WdID) ||
			(row.State == "completed" && (row.WithdrawalID == "" || receipt.State != "2")) {
			return nil, errors.New("exchange receipt mismatch")
		}
		if row.BindingID == "" && receipt.State == "2" {
			if receipt.Amt != "" {
				n, e := d.ParseAmount(receipt.Amt, 6)
				if e != nil || n.String() != row.Net {
					return nil, errors.New("wallet amount mismatch")
				}
			}
			if receipt.Ccy != "" && receipt.Ccy != "USDT" || receipt.Chain != "" && !strings.EqualFold(receipt.Chain, row.Chain) || receipt.To != "" && !strings.EqualFold(receipt.To, row.Address) {
				return nil, errors.New("wallet destination mismatch")
			}
		}
		if row.BindingID != "" && receipt.State == "2" {
			amt, parseErr := d.ParseAmount(receipt.Amt, 18)
			if parseErr != nil || amt.String() != row.Net || receipt.Ccy != row.Asset || receipt.Chain != row.Chain || !strings.EqualFold(receipt.To, row.Address) {
				return nil, errors.New("exchange transfer mismatch")
			}
		}
		row.WithdrawalID, row.OKXState, row.Issue = receipt.WdID, receipt.State, ""
		if polygonTxID.MatchString(receipt.TxID) {
			row.TxID = strings.ToLower(receipt.TxID)
		} else {
			row.TxID = ""
		}
		switch receipt.State {
		case "-1", "-2":
			row.State, row.Slot, row.ReceiptState = "failed", nil, "not_sent"
			if receipt.State == "-2" {
				row.State = "cancelled"
			}
			return nil, nil
		case "2":
			row.State, row.Slot = "completed", nil
		default:
			row.State = "sent"
			return nil, nil
		}
	}
	return readDestination(ctx, row, wallet, deposits...)
}

func readDestination(ctx context.Context, row *d.BitgetWithdrawal, wallet WalletReceiptReader, deposits ...ExchangeDeposits) ([]string, error) {
	if row.ToExchange {
		if len(deposits) == 0 || deposits[0] == nil {
			row.ReceiptState = "unconfigured"
			return nil, nil
		}
		if !polygonTxID.MatchString(row.TxID) {
			return nil, nil
		}
		state, at, err := deposits[0].Deposit(ctx, *row)
		if err != nil {
			return nil, err
		}
		row.ReceiptState = state
		if state != "received" {
			return nil, nil
		}
		row.ReceivedAt = &at
		return []string{"bitget:" + strings.ToLower(row.TxID)}, nil
	}
	if row.BindingID != "" && !row.CanCheckPolygon() {
		row.ReceiptState = "exchange_only"
		return nil, nil
	}
	if wallet == nil {
		row.ReceiptState = "unconfigured"
		return nil, nil
	}
	if row.TxID == "" {
		return nil, nil
	}
	tx, err := wallet.PolygonTransaction(ctx, row.TxID, row.Address)
	if err != nil || tx == nil {
		return nil, err
	}
	if !strings.EqualFold(tx.TxID, row.TxID) || tx.Chain != "polygon" || !row.CanCheckPolygon() {
		row.ReceiptState = "mismatch"
		return nil, nil
	}
	switch tx.Status {
	case "failed":
		row.ReceiptState = "failed"
		return nil, nil
	case "success":
	case "pending":
		return nil, nil
	default:
		return nil, errors.New("unrecognized wallet transaction status")
	}
	proofs := matchingWalletLogs(*row, tx)
	if len(proofs) == 0 {
		row.ReceiptState = "mismatch"
	} else if !tx.At.IsZero() {
		at := tx.At.UTC()
		row.ReceivedAt = &at
	}
	return proofs, nil
}

func matchingWalletLogs(row d.BitgetWithdrawal, tx *d.WalletTransaction) []string {
	net, err := d.ParseAmount(row.Net, 6)
	if err != nil || !d.PolygonRecipient(row.Address) || (!tx.At.IsZero() && tx.At.Before(row.CreatedAt.Add(-2*time.Minute))) {
		return nil
	}
	var proofs []string
	for _, move := range tx.Transfers {
		if move.Kind != "transfer" || !strings.EqualFold(move.Contract, d.PolygonUSDT) || !strings.EqualFold(move.To, row.Address) {
			continue
		}
		amount, err := d.ParseAmount(move.Amount, 6)
		if err != nil || !amount.Equal(net) {
			continue
		}
		raw, base := move.LogIndex, 10
		if strings.HasPrefix(raw, "0x") {
			raw, base = raw[2:], 16
		}
		index, err := strconv.ParseUint(raw, base, 32)
		if err == nil {
			proofs = append(proofs, strings.ToLower(row.TxID)+":"+strconv.FormatUint(index, 10))
		}
	}
	return proofs
}

func nextReceiptCheck(row d.BitgetWithdrawal, now time.Time) *time.Time {
	switch row.ReceiptState {
	case "received", "mismatch", "failed", "not_sent", "exchange_only":
		return nil
	}
	delay := 30 * time.Second
	for n := uint(1); n < row.ReceiptAttempt && delay < 15*time.Minute; n++ {
		delay *= 2
	}
	delay = min(delay, 15*time.Minute)
	if now.Sub(row.CreatedAt) > 7*24*time.Hour {
		delay = 24 * time.Hour
	} else if now.Sub(row.CreatedAt) > 24*time.Hour {
		delay = time.Hour
	}
	next := now.Add(delay)
	return &next
}
