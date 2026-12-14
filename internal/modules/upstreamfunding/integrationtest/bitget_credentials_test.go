package integrationtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/stretchr/testify/require"
)

func TestBitgetReaderCredentialsRemainIndependentOfWithdrawals(t *testing.T) {
	f := newFundingHTTPFixture(t)
	original := f.configure(t, false)
	const hash = "0xd76bd110a554c9847e6872e474b20f7447a7b6eac5c6e98c88811d51d7cbb9e6"
	const address = "e9933c376cf31308dd7f150f1094057087d10e3c"
	const topic = "0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef"
	blockHash := "0x" + strings.Repeat("a", 64)
	rejected := false
	http.DefaultTransport = fundingMockTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host {
		case "bopenapi.bgwapi.io":
			require.Equal(t, "/bgw-pro/chain/public/getDetail", req.URL.Path)
			if rejected {
				return replyJSON(map[string]any{"code": 4001, "message": "mock-private-value"})
			}
			require.Equal(t, "mock-reader-key", req.Header.Get("x-api-key"))
			return replyJSON(map[string]any{"txid": hash, "status": 1})
		case "polygon.drpc.org":
			var body struct{ Method string }
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			var data any
			switch body.Method {
			case "eth_chainId":
				data = "0x89"
			case "eth_getBlockByNumber":
				data = map[string]string{"number": "0x10", "hash": blockHash, "timestamp": "0x65000000"}
			case "eth_getTransactionReceipt":
				log := map[string]any{"address": d.PolygonUSDT, "blockHash": blockHash, "transactionHash": hash, "logIndex": "0x21", "data": fmt.Sprintf("0x%064x", 1000000), "topics": []string{topic, "0x" + strings.Repeat("0", 64), "0x" + strings.Repeat("0", 24) + address}}
				data = map[string]any{"transactionHash": hash, "blockHash": blockHash, "blockNumber": "0x10", "status": "0x1", "logs": []any{log}}
			default:
				t.Fatalf("unexpected chain method %s", body.Method)
			}
			return replyJSON(map[string]any{"jsonrpc": "2.0", "id": 1, "result": data})
		default:
			t.Fatalf("unexpected provider %s", req.URL.Host)
		}
		return nil, nil
	})
	const path = "/bitget/credentials"
	payload := map[string]any{"key": "mock-reader-key", "secret": "mock-private-value", "revision": original.Revision}
	require.Zero(t, f.request(t, http.MethodPut, path, payload).Code)
	saved, err := f.store.FundingPolicy(f.id)
	require.NoError(t, err)
	require.NotEmpty(t, saved.BitgetSecrets)
	require.NotContains(t, saved.BitgetSecrets, "mock-")
	require.Equal(t, original.Revision, saved.Revision)
	require.Equal(t, original.Secrets, saved.Secrets)
	require.Equal(t, original.Address, saved.Address)
	require.Zero(t, f.request(t, http.MethodPut, path, map[string]any{"revision": original.Revision}).Code)
	rejected = true
	denied := f.request(t, http.MethodPut, path, payload)
	require.NotZero(t, denied.Code)
	require.NotContains(t, denied.Message, "mock-")
	still, err := f.store.FundingPolicy(f.id)
	require.NoError(t, err)
	require.Equal(t, saved.BitgetSecrets, still.BitgetSecrets)
	// An OKX config write started before the reader save preserves its new credential.
	require.NoError(t, f.store.SaveFundingPolicy(original))
	latest, err := f.store.FundingPolicy(f.id)
	require.NoError(t, err)
	require.Equal(t, saved.BitgetSecrets, latest.BitgetSecrets)
	require.ErrorIs(t, f.store.SaveBitgetCredentials(original, "obsolete"), d.ErrFundingConflict)
	view := f.request(t, http.MethodGet, "", nil)
	require.Zero(t, view.Code)
	require.Contains(t, string(view.Data), `"bitget_configured":true`)
	require.NotContains(t, string(view.Data), "mock-")
	require.NotContains(t, string(view.Data), saved.BitgetSecrets)
}
