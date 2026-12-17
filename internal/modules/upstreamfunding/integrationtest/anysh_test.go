package integrationtest

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAnyshBalanceOnly(t *testing.T) {
	f := newFundingHTTPFixture(t)
	p := f.configure(t, false)
	seen := map[string]bool{}
	mode := "ok"
	http.DefaultTransport = fundingMockTransport(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "GET", r.Method)
		require.Equal(t, "https://card.anysh.cc/api/v1/external/wallet", r.URL.String())
		require.Equal(t, "demoID", r.Header.Get("X-API-Key"))
		nonce := r.Header.Get("X-API-Nonce")
		require.False(t, seen[nonce])
		require.GreaterOrEqual(t, len(nonce), 16)
		seen[nonce] = true
		ts := r.Header.Get("X-API-Timestamp")
		n, err := strconv.ParseInt(ts, 10, 64)
		require.NoError(t, err)
		require.WithinDuration(t, time.Now(), time.Unix(n, 0), 5*time.Second)
		m := hmac.New(sha256.New, []byte("test-only-secret"))
		m.Write([]byte("GET\n/api/v1/external/wallet\n" + ts + "\n" + nonce + "\ne3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"))
		require.Equal(t, hex.EncodeToString(m.Sum(nil)), r.Header.Get("X-API-Signature"))
		res, err := replyJSON(map[string]string{"balance": "128.500", "currency": "USD", "extra": "private"})
		switch mode {
		case "redirect":
			res.StatusCode = 302
			res.Header.Set("Location", "https://example.invalid")
		case "bad":
			return replyJSON(map[string]any{"balance": 12.8, "currency": "USD"})
		case "reject":
			res.StatusCode = 403
		}
		return res, err
	})
	path := "/anysh/credentials"
	keys := map[string]any{"key": "demoID", "secret": "test-only-secret", "revision": p.Revision}
	require.NotZero(t, f.request(t, "GET", "/anysh/wallet", nil).Code)
	result := f.request(t, "PUT", path, keys)
	require.Zero(t, result.Code, result.Message)
	require.JSONEq(t, `{"balance":"128.500","currency":"USD"}`, string(result.Data))
	require.NotZero(t, f.request(t, "PUT", path, keys).Code)
	stored, err := f.store.FundingPolicy(f.id)
	require.NoError(t, err)
	require.Equal(t, p.Secrets, stored.Secrets)
	require.NotEmpty(t, stored.AnyshSecrets)
	require.NotContains(t, stored.AnyshSecrets, "test-only-secret")
	view := string(f.request(t, "GET", "", nil).Data)
	require.Contains(t, view, `"anysh_configured":true`)
	require.NotContains(t, view, stored.AnyshSecrets)
	require.NotContains(t, view, "demoID")
	require.Zero(t, f.request(t, "GET", "/anysh/wallet", nil).Code)
	require.Len(t, seen, 2)
	keys["revision"] = stored.Revision
	for _, mode = range []string{"bad", "reject", "redirect"} {
		failed := f.request(t, "PUT", path, keys)
		require.NotZero(t, failed.Code)
		require.False(t, strings.Contains(failed.Message, "private"))
		again, e := f.store.FundingPolicy(f.id)
		require.NoError(t, e)
		require.Equal(t, stored.AnyshSecrets, again.AnyshSecrets)
	}
}
