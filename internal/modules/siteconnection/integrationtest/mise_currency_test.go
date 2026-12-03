package siteconnection_test

import (
	"errors"
	"testing"

	siteconnectionapp "github.com/dujiao-next/internal/modules/siteconnection/application"
	siteconnectioncontract "github.com/dujiao-next/internal/modules/siteconnection/contract"
	"github.com/shopspring/decimal"
)

func TestMiseCostFXSettingDoesNotRepriceRetail(t *testing.T) {
	repo := &siteConnectionRepoStub{conn: newReapplyTestConn()}
	repo.conn.Protocol = "misebako"
	repo.conn.MiseCNYRate = decimal.RequireFromString("6.68")
	svc := siteconnectionapp.NewService(repo, "test-secret-key", t.TempDir())
	reapplier := &fakeMarkupReapplier{}
	svc.SetMarkupReapplier(reapplier)
	rate := 7.1
	conn, err := svc.Update(7, siteconnectionapp.UpdateInput{MiseCNYRate: &rate})
	if err != nil {
		t.Fatal(err)
	}
	if conn.MiseCNYRate.String() != "7.1" || conn.ExchangeRate.String() != "1" || len(reapplier.calls) != 0 || len(reapplier.localCalls) != 0 {
		t.Fatalf("cost FX update affected catalog pricing: %#v", conn)
	}
	for _, invalid := range []float64{0, -1, 1000001, 0.0000001, 6.1234567} {
		if _, err := svc.Update(7, siteconnectionapp.UpdateInput{MiseCNYRate: &invalid}); !errors.Is(err, siteconnectioncontract.ErrInvalid) {
			t.Fatalf("rate %v accepted: %v", invalid, err)
		}
	}
}
