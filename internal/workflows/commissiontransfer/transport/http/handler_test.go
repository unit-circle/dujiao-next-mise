package commissionhttp

import (
	"context"
	"encoding/json"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/contract"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/domain"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"strings"
	"testing"
)

type serviceStub struct {
	calls int
	actor contract.Actor
	input contract.Input
}

func (s *serviceStub) Summary(context.Context, contract.Actor) (*contract.Summary, error) {
	return &contract.Summary{Currency: "CNY"}, nil
}
func (s *serviceStub) Transfer(_ context.Context, a contract.Actor, input contract.Input) (*domain.Receipt, error) {
	s.calls++
	s.actor = a
	s.input = input
	return &domain.Receipt{UserID: a.UserID, Currency: "CNY"}, nil
}
func TestCommissionTransferHTTPRejectsPayerOverrideAndTrailingJSON(t *testing.T) {
	for _, body := range []string{`{"request_id":"valid_request_0001","payer_id":42}`, `{"request_id":"valid_request_0001","user_id":42}`, `{"request_id":"valid_request_0001"}{"amount":"10"}`, strings.Repeat(" ", 4097) + `{}`} {
		t.Run(fmtTestName(body), func(t *testing.T) {
			service := &serviceStub{}
			response := requestTransfer(service, body)
			require.Equal(t, float64(400), response["status_code"])
			require.Zero(t, service.calls)
		})
	}
	service := &serviceStub{}
	response := requestTransfer(service, `{"request_id":"valid_request_0001","amount":"10.00"}`)
	require.Equal(t, float64(0), response["status_code"])
	require.Equal(t, 1, service.calls)
	require.Equal(t, uint(7), service.actor.UserID)
	require.Equal(t, "synthetic", service.actor.Token)
	require.Equal(t, "10.00", service.input.Amount)
}
func fmtTestName(body string) string {
	if len(body) > 70 {
		return "oversized"
	}
	return body
}
func requestTransfer(service *serviceStub, body string) map[string]any {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("user_id", uint(7)); c.Next() })
	New(service).Register(router, func(c *gin.Context) { c.Next() })
	req := httptest.NewRequest("POST", "/me/wallet/commission-transfer", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer synthetic")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	var result map[string]any
	_ = json.Unmarshal(res.Body.Bytes(), &result)
	return result
}
