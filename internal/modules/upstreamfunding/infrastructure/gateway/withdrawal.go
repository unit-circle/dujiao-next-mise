package gateway

import (
	"context"
	"errors"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/shopspring/decimal"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const withdrawalHistory = "/api/v5/asset/withdrawal-history?clientId="

func (g Client) MatchesActiveSupplier(keyHash string) bool {
	return g.Active && g.SupplierKeyHash() == keyHash
}

func (g Client) CashierClosed(ctx context.Context, tradeID string) (bool, error) {
	var checkout struct {
		Code int `json:"status_code"`
		Data struct{ Status int }
	}
	err := g.Request(ctx, CashierOrigin, "/pay/check-status/"+tradeID, nil, "", &checkout)
	return checkout.Code == 200 && checkout.Data.Status == 3, err
}

func (g Client) WithdrawalPermission(ctx context.Context) string {
	var cfg []struct{ Perm string }
	if err := g.OKX(ctx, "/api/v5/account/config", nil, &cfg); err != nil || len(cfg) != 1 || cfg[0].Perm == "" {
		return "unknown"
	}
	for _, v := range strings.Split(cfg[0].Perm, ",") {
		if strings.TrimSpace(v) == "withdraw" {
			return "present"
		}
	}
	return "absent"
}

func withdrawalPath(path string) bool {
	return path == "/api/v5/asset/withdrawal" || strings.HasPrefix(path, "/api/v5/asset/withdrawal-history?")
}

func (g Client) WithdrawalReceipt(ctx context.Context, id string) (*d.WithdrawalReceipt, error) {
	var rows []struct {
		d.WithdrawalReceipt
		ClientID string
	}
	if err := g.OKX(ctx, withdrawalHistory+url.QueryEscape(id), nil, &rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	for _, r := range rows {
		if r.ClientID == id && r.WdID != "" && r.State != "" {
			return &r.WithdrawalReceipt, nil
		}
	}
	return nil, errors.New("invalid withdrawal history response")
}

// Search from shortly before creation, including withdrawals that omitted clientId.
// A saturated time range cannot prove absence and prevents release.
func (g Client) HasAmountSince(ctx context.Context, since time.Time, net, fee decimal.Decimal) (bool, error) {
	var rows []struct{ Ccy, Amt, Ts string }
	start := since.Add(-10 * time.Minute).UnixMilli()
	path := "/api/v5/asset/withdrawal-history?ccy=USDT&limit=100&before=" + strconv.FormatInt(start-1, 10)
	if err := g.OKX(ctx, path, nil, &rows); err != nil {
		return false, err
	}
	for _, r := range rows {
		stamp, err := strconv.ParseInt(r.Ts, 10, 64)
		if err != nil || r.Ccy != "USDT" || stamp < start {
			return false, errors.New("invalid withdrawal history range")
		}
		amount, err := decimal.NewFromString(r.Amt)
		if err != nil || !amount.IsPositive() {
			return false, errors.New("invalid withdrawal amount")
		}
		if amount.Equal(net) || amount.Equal(net.Add(fee)) {
			return true, nil
		}
	}
	if len(rows) >= 100 {
		return false, errors.New("withdrawal history exceeds one page")
	}
	return false, nil
}
