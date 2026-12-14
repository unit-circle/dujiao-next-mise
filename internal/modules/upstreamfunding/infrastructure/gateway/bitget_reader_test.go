package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

type readerTransport func(*http.Request) (*http.Response, error)

func (f readerTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func readerResponse(body string, status int) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func readerJSON(t *testing.T, value any) *http.Response {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return readerResponse(string(b), http.StatusOK)
}

type chainFixture struct {
	hash, address        string
	walletStatus         int
	chain                string
	receipt              *rpcReceipt
	finalized, canonical *rpcBlock
	calls                []string
}

func newChainFixture(hash, address string) *chainFixture {
	blockHash := "0x" + strings.Repeat("a", 64)
	log := rpcLog{
		Address: PolygonUSDT, BlockHash: blockHash, TransactionHash: hash, LogIndex: "0x21",
		Topics: []string{transferTopic, "0x" + strings.Repeat("0", 64), "0x" + strings.Repeat("0", 24) + strings.ToLower(address[2:])},
		Data:   fmt.Sprintf("0x%064x", 12345678),
	}
	return &chainFixture{hash: hash, address: address, walletStatus: 1, chain: "0x89",
		receipt:   &rpcReceipt{TransactionHash: hash, BlockHash: blockHash, BlockNumber: "0xff", Status: "0x1", Logs: []rpcLog{log}},
		finalized: &rpcBlock{Hash: blockHash, Number: "0xff", Timestamp: "0x42"},
		canonical: &rpcBlock{Hash: blockHash, Number: "0xff", Timestamp: "0x42"},
	}
}

func (f *chainFixture) reader(t *testing.T) *BitgetReader {
	t.Helper()
	keys := BitgetCredentials{Key: "fixture-key", Secret: "fixture-secret"}
	transport := readerTransport(func(req *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		if req.Method != http.MethodPost || req.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("unexpected method or content type for %s", req.URL)
		}
		if req.URL.String() == "https://bopenapi.bgwapi.io/bgw-pro/chain/public/getDetail" {
			f.calls = append(f.calls, "wallet")
			ts := req.Header.Get("x-api-timestamp")
			ms, err := strconv.ParseInt(ts, 10, 64)
			if err != nil || time.Since(time.UnixMilli(ms)).Abs() > time.Minute {
				t.Fatal("invalid timestamp")
			}
			if string(body) != fmt.Sprintf(`{"chain":"matic","txid":%q}`, f.hash) || req.Header.Get("x-api-key") != keys.Key {
				t.Fatal("withdrawal lookup did not sign the expected transaction request")
			}
			// Independently assemble the canonical message from the transmitted body and timestamp.
			content := fmt.Sprintf(`{"apiPath":"/bgw-pro/chain/public/getDetail","body":%q,"x-api-key":"fixture-key","x-api-timestamp":%q}`, string(body), ts)
			mac := hmac.New(sha256.New, []byte(keys.Secret))
			io.WriteString(mac, content)
			if req.Header.Get("x-api-signature") != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
				t.Fatal("signature does not match the wire payload")
			}
			return readerJSON(t, map[string]any{"code": 0, "data": map[string]any{"txid": f.hash, "status": f.walletStatus}}), nil
		}
		if req.URL.String() != "https://polygon.drpc.org" {
			t.Fatalf("unexpected destination %s", req.URL)
		}
		for header := range req.Header {
			if strings.HasPrefix(strings.ToLower(header), "x-api-") || strings.EqualFold(header, "Authorization") {
				t.Fatalf("unexpected credential header %q on Polygon RPC", header)
			}
		}
		if strings.Contains(string(body), keys.Key) || strings.Contains(string(body), keys.Secret) {
			t.Fatal("credential in Polygon RPC payload")
		}
		var rpc struct {
			Method string
			Params []any
		}
		if err := json.Unmarshal(body, &rpc); err != nil {
			t.Fatal(err)
		}
		var result any
		switch rpc.Method {
		case "eth_chainId":
			if len(rpc.Params) != 0 {
				t.Fatalf("unexpected chainId params %v", rpc.Params)
			}
			result = f.chain
		case "eth_getTransactionReceipt":
			if !reflect.DeepEqual(rpc.Params, []any{f.hash}) {
				t.Fatalf("receipt params %v", rpc.Params)
			}
			result = f.receipt
		case "eth_getBlockByNumber":
			switch {
			case reflect.DeepEqual(rpc.Params, []any{"finalized", false}):
				result = f.finalized
			case f.receipt != nil && reflect.DeepEqual(rpc.Params, []any{f.receipt.BlockNumber, false}):
				result = f.canonical
			default:
				t.Fatalf("unexpected block request %v", rpc.Params)
			}
		default:
			t.Fatalf("unexpected RPC %q", rpc.Method)
		}
		f.calls = append(f.calls, rpc.Method)
		return readerJSON(t, map[string]any{"jsonrpc": "2.0", "id": 1, "result": result}), nil
	})
	return NewBitgetReader(&http.Client{Transport: transport}, keys)
}

func TestBitgetWalletFinalizedTransfer(t *testing.T) {
	hash, address := "0x"+strings.Repeat("A1", 32), "0x"+strings.Repeat("92", 20)
	f := newChainFixture(hash, address)
	tx, err := f.reader(t).PolygonTransaction(context.Background(), hash, address)
	if err != nil || tx == nil {
		t.Fatalf("transaction unavailable: %v", err)
	}
	if tx.TxID != strings.ToLower(hash) || tx.Status != "success" || tx.Chain != "polygon" || !tx.At.Equal(time.Unix(0x42, 0)) || len(tx.Transfers) != 1 {
		t.Fatalf("wrong evidence: %+v", tx)
	}
	move := tx.Transfers[0]
	if move.Amount != "12.345678" || move.Contract != PolygonUSDT || move.To != address || move.LogIndex != "0x21" || move.Kind != "transfer" {
		t.Fatalf("wrong transfer: %+v", move)
	}
	want := []string{"wallet", "eth_chainId", "eth_getTransactionReceipt", "eth_getBlockByNumber", "eth_getBlockByNumber"}
	if !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("unexpected request sequence %v", f.calls)
	}
}

func TestBitgetConnectionRequiresKnownTransfer(t *testing.T) {
	const hash = "0xd76bd110a554c9847e6872e474b20f7447a7b6eac5c6e98c88811d51d7cbb9e6"
	const recipient = "0xe9933c376cf31308dd7f150f1094057087d10e3c"
	for _, tc := range []struct {
		name, logIndex string
		rawAmount      int
		wantOK         bool
	}{
		{"known transfer", "0x21", 1000000, true},
		{"other log", "0x22", 1000000, false},
		{"other amount", "0x21", 1000001, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChainFixture(hash, recipient)
			f.receipt.Logs[0].LogIndex = tc.logIndex
			f.receipt.Logs[0].Data = fmt.Sprintf("0x%064x", tc.rawAmount)
			err := f.reader(t).TestConnection(context.Background())
			if (err == nil) != tc.wantOK {
				t.Fatalf("unexpected connection result: %v", err)
			}
		})
	}
}

func TestBitgetWalletFinalityAndEvidence(t *testing.T) {
	hash, address := "0x"+strings.Repeat("d", 64), "0x"+strings.Repeat("6", 40)
	for _, tc := range []struct {
		name, want string
		change     func(*chainFixture)
	}{
		{"wallet pending", "pending", func(f *chainFixture) { f.walletStatus = 0 }},
		{"receipt not indexed", "pending", func(f *chainFixture) { f.receipt = nil }},
		{"block not finalized", "pending", func(f *chainFixture) { f.finalized.Number = "0xfe" }},
		{"finalized block unavailable", "error", func(f *chainFixture) { f.finalized = nil }},
		{"invalid finalized hash", "error", func(f *chainFixture) { f.finalized.Hash = "" }},
		{"finalized block disagrees at receipt height", "error", func(f *chainFixture) { f.finalized.Hash = "0x" + strings.Repeat("b", 64) }},
		{"unexpected chain", "error", func(f *chainFixture) { f.chain = "0x1" }},
		{"receipt for different hash", "error", func(f *chainFixture) { f.receipt.TransactionHash = "0x" + strings.Repeat("e", 64) }},
		{"block reorganization", "error", func(f *chainFixture) { f.canonical.Hash = "0x" + strings.Repeat("b", 64) }},
		{"wrong block height", "error", func(f *chainFixture) { f.canonical.Number = "0xfe" }},
		{"invalid block timestamp", "error", func(f *chainFixture) { f.canonical.Timestamp = "0x0" }},
		{"removed log", "error", func(f *chainFixture) { f.receipt.Logs[0].Removed = true }},
		{"log from different block", "error", func(f *chainFixture) { f.receipt.Logs[0].BlockHash = "0x" + strings.Repeat("c", 64) }},
		{"log from different transaction", "error", func(f *chainFixture) { f.receipt.Logs[0].TransactionHash = "0x" + strings.Repeat("e", 64) }},
		{"truncated amount", "error", func(f *chainFixture) { f.receipt.Logs[0].Data = "0x01" }},
		{"wrong token", "unmatched", func(f *chainFixture) { f.receipt.Logs[0].Address = address }},
		{"wrong recipient", "unmatched", func(f *chainFixture) { f.receipt.Logs[0].Topics[2] = "0x" + strings.Repeat("0", 64) }},
		{"wallet failed chain succeeded", "error", func(f *chainFixture) { f.walletStatus = 2 }},
		{"wallet succeeded chain failed", "error", func(f *chainFixture) { f.receipt.Status = "0x0" }},
		{"finalized failure", "failed", func(f *chainFixture) { f.walletStatus = 2; f.receipt.Status = "0x0" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChainFixture(hash, address)
			tc.change(f)
			tx, err := f.reader(t).PolygonTransaction(context.Background(), hash, address)
			switch tc.want {
			case "error":
				var apiErr *BitgetReadError
				if tx != nil || !errors.As(err, &apiErr) {
					t.Fatalf("unexpected evidence %+v, error %v", tx, err)
				}
			case "pending":
				if tx != nil || err != nil {
					t.Fatalf("unexpected evidence %+v, error %v", tx, err)
				}
			default:
				if err != nil || tx == nil || len(tx.Transfers) != 0 || tx.Status != map[string]string{"unmatched": "success", "failed": "failed"}[tc.want] {
					t.Fatalf("unexpected evidence %+v, error %v", tx, err)
				}
			}
			if f.walletStatus == 0 && len(f.calls) != 1 {
				t.Fatal("pending wallet transaction reached the chain")
			}
		})
	}
}

func TestBitgetWalletRejectsRedirectAndInvalidDetail(t *testing.T) {
	hash, address := "0x"+strings.Repeat("d", 64), "0x"+strings.Repeat("6", 40)
	for _, tc := range []struct {
		name, body, code string
		status           int
	}{
		{"redirect", "", "", http.StatusTemporaryRedirect},
		{"provider code", `{"code":"-401","message":"private provider message"}`, "-401", 200},
		{"non-numeric provider code", `{"code":"private provider message"}`, "", 200},
		{"wrong reference", `{"code":0,"data":{"txid":"unrelated","status":1}}`, "", 200},
		{"invalid status", fmt.Sprintf(`{"txid":%q,"status":9}`, hash), "", 200},
		{"provider failure", fmt.Sprintf(`{"txid":%q,"status":1,"errorMsg":"private provider message"}`, hash), "", 200},
		{"invalid JSON", "private provider message", "", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			reader := NewBitgetReader(&http.Client{Transport: readerTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.String() != "https://bopenapi.bgwapi.io/bgw-pro/chain/public/getDetail" {
					t.Fatalf("unexpected follow-up %s", req.URL)
				}
				resp := readerResponse(tc.body, tc.status)
				if tc.status == http.StatusTemporaryRedirect {
					resp.Header.Set("Location", "https://another-provider.invalid/")
				}
				return resp, nil
			})}, BitgetCredentials{Key: "fixture-key", Secret: "fixture-secret"})
			tx, err := reader.PolygonTransaction(context.Background(), hash, address)
			var apiErr *BitgetReadError
			if calls != 1 || tx != nil || !errors.As(err, &apiErr) || apiErr.Service != "bitget" || apiErr.Code != tc.code || strings.Contains(err.Error(), "private") {
				t.Fatalf("unexpected evidence %+v, error %v", tx, err)
			}
		})
	}
}
