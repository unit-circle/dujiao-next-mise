package integrationtest

import (
	"context"
	"errors"
	"net/http"
	"testing"

	gw "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gateway"
	"github.com/stretchr/testify/require"
)

func TestPolygonTermsReadOnly(t *testing.T) {
	f := newFundingHTTPFixture(t)
	require.NotZero(t, f.request(t, http.MethodGet, "/terms", nil).Code)
	p := f.configure(t, false)
	calls := 0
	var result any
	var transportErr error
	status := 200
	http.DefaultTransport = fundingMockTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "https://www.okx.com/api/v5/asset/currencies?ccy=USDT", r.URL.String())
		require.NotEmpty(t, r.Header.Get("OK-ACCESS-SIGN"))
		require.Empty(t, r.Header.Get("Authorization"))
		if transportErr != nil {
			return nil, transportErr
		}
		res, err := replyJSON(result)
		res.StatusCode = status
		return res, err
	})
	for _, invalid := range []string{"-1", "0", "151e9", "0.0000001", "abc"} {
		res := f.request(t, http.MethodGet, "/terms?amount="+invalid, nil)
		require.JSONEq(t, `{"issue":"terms:invalid_amount"}`, string(res.Data))
	}
	require.Zero(t, calls)

	base := map[string]any{"ccy": "USDT", "chain": "USDT-Polygon", "canWd": true, "ctAddr": gw.PolygonUSDT,
		"fee": "0.00350", "feeCcy": "USDT", "burningFeeRate": "0", "minWd": "0.1", "maxWd": "200.00", "wdTickSz": "4"}
	for _, tc := range []struct {
		field        string
		value        any
		amount, want string
	}{
		{"", nil, "", ""}, {"", nil, "151", ""}, {"", nil, "0.1", ""}, {"", nil, "200", ""},
		{"", nil, "0.09", "terms:minimum:0.1"}, {"", nil, "201", "terms:maximum:200"},
		{"", nil, "151.00001", "terms:precision:4"}, {"chain", "USDT-ERC20", "151", "terms:chain"},
		{"canWd", false, "151", "terms:disabled"}, {"canWd", nil, "", "terms:data"},
		{"ctAddr", supplierAddress, "151", "terms:contract"}, {"feeCcy", "POL", "", "terms:fee_currency"},
		{"burningFeeRate", "0.001", "", "terms:burn"}, {"fee", "-1", "", "terms:fee"},
		{"maxWd", "do-not-echo", "", "terms:data"}, {"minWd", "1e99999", "", "terms:data"},
		{"wdTickSz", "19", "", "terms:data"}, {"maxWd", "0.01", "", "terms:data"},
	} {
		row := make(map[string]any)
		for k, v := range base {
			row[k] = v
		}
		if tc.field != "" {
			row[tc.field] = tc.value
		}
		result = map[string]any{"code": "0", "data": []any{map[string]string{"chain": "USDT-TRC20"}, row}}
		path := "/terms"
		if tc.amount != "" {
			path += "?amount=" + tc.amount
		}
		prev := calls
		res := f.request(t, http.MethodGet, path, nil)
		require.Zero(t, res.Code)
		require.Equal(t, prev+1, calls)
		require.NotContains(t, string(res.Data), "do-not-echo")
		require.NotContains(t, string(res.Data), "mock-")
		if tc.want == "" {
			require.JSONEq(t, `{"chain":"USDT-Polygon","fee":"0.0035","minimum":"0.1","maximum":"200","precision":"4"}`, string(res.Data))
		} else {
			require.Contains(t, string(res.Data), `"issue":"`+tc.want+`"`, tc.field)
		}
	}
	for _, tc := range []struct {
		status int
		code   string
		err    error
		want   string
	}{
		{401, "50110", nil, "api:50110"}, {200, "50120", nil, "api:50120"},
		{503, "do-not-echo", nil, "http:503"}, {200, "0", nil, "data"},
		{0, "", context.DeadlineExceeded, "timeout"}, {0, "", errors.New("do-not-echo"), "transport"},
	} {
		status, transportErr = tc.status, tc.err
		result = map[string]any{"code": tc.code, "msg": "do-not-echo 192.0.2.1", "data": "do-not-echo"}
		res := f.request(t, http.MethodGet, "/terms?amount=151", nil)
		require.JSONEq(t, `{"issue":"terms:`+tc.want+`"}`, string(res.Data))
	}
	orders, err := f.store.FundingHistory(f.id)
	require.NoError(t, err)
	require.Empty(t, orders)
	current, err := f.store.FundingPolicy(f.id)
	require.NoError(t, err)
	require.Equal(t, p.Revision, current.Revision)
	require.False(t, current.Enabled)
}
