package integrationtest

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	gw "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gateway"
	"github.com/stretchr/testify/require"
)

func TestSaveBalanceDiagnostics(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		want   []string
	}{
		{"ip", 401, `{"code":"50110","msg":"Your IP 2001:db8::7 is not included. PRIVATE"}`, []string{"50110", "2001:db8::7", "401"}},
		{"passphrase", 401, `{"code":"50105","msg":"PRIVATE"}`, []string{"50105", "Passphrase"}},
		{"key", 200, `{"code":"50119","msg":"PRIVATE"}`, []string{"50119", "API Key"}},
		{"unexpected", 403, "<html>PRIVATE</html>", []string{"403"}},
		{"timeout", 0, "", []string{"超时"}},
		{"malformed", 200, `{"code":"0","data":[3]}`, []string{"数据"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFundingHTTPFixture(t)
			http.DefaultTransport = fundingMockTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != "GET" || r.URL.RequestURI() != "/api/v5/asset/balances?ccy=USDT" {
					t.Fatal(r.Method, r.URL)
				}
				if test.status == 0 {
					return nil, context.DeadlineExceeded
				}
				return &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader(test.body)), Header: make(http.Header)}, nil
			})
			result := f.request(t, http.MethodPut, "", gw.Credentials{Key: "mock-key", Secret: "mock-secret", Passphrase: "mock-pass"})
			require.NotZero(t, result.Code)
			msg := result.Message
			for _, want := range test.want {
				if !strings.Contains(msg, want) {
					t.Fatalf("missing %s in %s", want, msg)
				}
			}
			if strings.Contains(msg, "PRIVATE") || strings.Contains(msg, "mock-") {
				t.Fatal("reflected sensitive text")
			}
			p, e := f.store.FundingPolicy(f.id)
			if e != nil || p.Secrets != "" {
				t.Fatal("failed connection persisted")
			}
		})
	}
}
