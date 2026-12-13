package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/shopspring/decimal"
)

const polygonRPC = "https://polygon.drpc.org"
const transferTopic = "0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef"

type rpcLog struct {
	Address, Data, LogIndex, BlockHash, TransactionHash string
	Topics                                              []string
	Removed                                             bool
}

type rpcReceipt struct {
	TransactionHash, BlockHash, BlockNumber, Status string
	Logs                                            []rpcLog
}

type rpcBlock struct{ Hash, Number, Timestamp string }

func (r *BitgetReader) polygonCall(ctx context.Context, method string, params []any, out any) error {
	payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, polygonRPC, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	raw, err := r.read(req, "polygon")
	if err != nil {
		return err
	}
	var resp struct {
		JSONRPC string
		ID      int
		Result  json.RawMessage
		Error   *struct{ Code int }
	}
	if json.Unmarshal(raw, &resp) != nil || resp.JSONRPC != "2.0" || resp.ID != 1 || resp.Error != nil || len(resp.Result) == 0 || json.Unmarshal(resp.Result, out) != nil {
		return &BitgetReadError{Service: "polygon"}
	}
	return nil
}

func hexQuantity(s string) (uint64, bool) {
	if len(s) < 3 || !strings.HasPrefix(s, "0x") || (len(s) > 3 && s[2] == '0') {
		return 0, false
	}
	n, err := strconv.ParseUint(s[2:], 16, 64)
	return n, err == nil
}

func (r *BitgetReader) polygonReceipt(ctx context.Context, hash, address string) (*d.WalletTransaction, error) {
	bad := &BitgetReadError{Service: "polygon"}
	var chain string
	if err := r.polygonCall(ctx, "eth_chainId", []any{}, &chain); err != nil {
		return nil, err
	}
	if chain != "0x89" {
		return nil, bad
	}
	var receipt *rpcReceipt
	if err := r.polygonCall(ctx, "eth_getTransactionReceipt", []any{hash}, &receipt); err != nil {
		return nil, err
	}
	if receipt == nil {
		return nil, nil
	}
	height, ok := hexQuantity(receipt.BlockNumber)
	if !ok || !txHashPattern.MatchString(receipt.BlockHash) || !strings.EqualFold(receipt.TransactionHash, hash) || (receipt.Status != "0x0" && receipt.Status != "0x1") {
		return nil, bad
	}
	var finalized *rpcBlock
	if err := r.polygonCall(ctx, "eth_getBlockByNumber", []any{"finalized", false}, &finalized); err != nil {
		return nil, err
	}
	if finalized == nil {
		return nil, bad
	}
	fh, ok := hexQuantity(finalized.Number)
	if !ok || !txHashPattern.MatchString(finalized.Hash) || (height == fh && !strings.EqualFold(receipt.BlockHash, finalized.Hash)) {
		return nil, bad
	}
	if height > fh {
		return nil, nil
	}
	var block *rpcBlock
	if err := r.polygonCall(ctx, "eth_getBlockByNumber", []any{receipt.BlockNumber, false}, &block); err != nil {
		return nil, err
	}
	if block == nil || !strings.EqualFold(block.Hash, receipt.BlockHash) || block.Number != receipt.BlockNumber {
		return nil, bad
	}
	stamp, ok := hexQuantity(block.Timestamp)
	if !ok || stamp == 0 || stamp > 253402300799 {
		return nil, bad
	}
	tx := &d.WalletTransaction{TxID: strings.ToLower(hash), Chain: "polygon", Status: "failed", At: time.Unix(int64(stamp), 0).UTC()}
	if receipt.Status == "0x0" {
		return tx, nil
	}
	tx.Status = "success"
	if receipt.Logs == nil {
		return nil, bad
	}
	toTopic := "0x" + strings.Repeat("0", 24) + strings.ToLower(address[2:])
	for _, log := range receipt.Logs {
		if !strings.EqualFold(log.Address, d.PolygonUSDT) || len(log.Topics) != 3 || !strings.EqualFold(log.Topics[0], transferTopic) || !strings.EqualFold(log.Topics[2], toTopic) {
			continue
		}
		_, ok := hexQuantity(log.LogIndex)
		if !ok || log.Removed || !strings.EqualFold(log.TransactionHash, hash) || !strings.EqualFold(log.BlockHash, block.Hash) || !txHashPattern.MatchString(log.Data) {
			return nil, bad
		}
		amount, _ := new(big.Int).SetString(log.Data[2:], 16)
		tx.Transfers = append(tx.Transfers, d.WalletTransfer{Kind: "transfer", Contract: d.PolygonUSDT, To: address, Amount: decimal.NewFromBigInt(amount, -6).String(), LogIndex: log.LogIndex})
	}
	return tx, nil
}

// TestConnection looks up a public, finalized transfer independently of merchant orders.
func (r *BitgetReader) TestConnection(ctx context.Context) error {
	const hash = "0xd76bd110a554c9847e6872e474b20f7447a7b6eac5c6e98c88811d51d7cbb9e6"
	const recipient = "0xe9933c376cf31308dd7f150f1094057087d10e3c"
	tx, err := r.PolygonTransaction(ctx, hash, recipient)
	if err != nil {
		return err
	}
	if tx != nil && tx.Status == "success" {
		for _, move := range tx.Transfers {
			if move.LogIndex == "0x21" && move.Amount == "1" {
				return nil
			}
		}
	}
	return &BitgetReadError{Service: "polygon"}
}
