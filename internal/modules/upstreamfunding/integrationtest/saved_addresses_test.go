package integrationtest

import (
	"encoding/json"
	"net/http"
	"testing"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/stretchr/testify/require"
)

func TestFundingSettingsKeepLegacyAndWalletRecipientsOnReopen(t *testing.T) {
	f := newFundingHTTPFixture(t)
	legacy := f.configure(t, false)
	// No exchange calls (including withdrawals) are needed to re-open or update saved addresses.
	http.DefaultTransport = fundingMockTransport(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected HTTP request updating saved recipients: %s %s", r.Method, r.URL)
		return nil, nil
	})
	read := func() d.FundingPolicy {
		t.Helper()
		result := f.request(t, http.MethodGet, "", nil)
		require.Zero(t, result.Code)
		require.NotContains(t, string(result.Data), legacy.Secrets)
		var data struct{ Settings d.FundingPolicy }
		require.NoError(t, json.Unmarshal(result.Data, &data))
		return data.Settings
	}
	save := func(in map[string]any) int {
		return f.request(t, http.MethodPut, "", in).Code
	}
	const wallet = "0x2222222222222222222222222222222222222222"
	require.Equal(t, supplierAddress, read().Address)
	require.Zero(t, save(map[string]any{"bitget_address": wallet, "revision": legacy.Revision}))
	saved := read()
	require.Equal(t, supplierAddress, saved.Address)
	require.Equal(t, wallet, saved.BitgetAddress)
	// A legacy UI knows only the supplier field. A blank field also keeps the saved value.
	require.Zero(t, save(map[string]any{"address": "", "revision": saved.Revision}))
	reopened := read()
	require.Equal(t, saved.Address, reopened.Address)
	require.Equal(t, wallet, reopened.BitgetAddress)
	require.NotZero(t, save(map[string]any{"bitget_address": "invalid", "revision": reopened.Revision}))
	require.Equal(t, reopened, read())
}
