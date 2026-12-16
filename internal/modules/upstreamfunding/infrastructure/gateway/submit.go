package gateway

import (
	"context"
	"errors"
	"strconv"

	"github.com/shopspring/decimal"
)

var ErrWithdrawalReceipt = errors.New("invalid withdrawal receipt")

func (g Client) WithdrawalsEnabled() bool { return g.Active && g.Keys.Key != "" }

func (g Client) PolygonQuote(ctx context.Context, net decimal.Decimal) (string, decimal.Decimal, error) {
	network, fee, err := g.WithdrawalTerms(ctx, net)
	return network.Chain, fee, err
}

// Only a definitive exchange refusal permits releasing a withdrawal without a receipt.
func ConfirmedRejection(e *BalanceError) bool {
	if e.Status >= 500 {
		return false
	}
	switch e.Code {
	case "50101", "50102", "50105", "50110", "50111", "50113", "50119", "50120", "50121", "51000", "58203", "58204", "58205", "58206", "58207", "58209", "58210", "58214", "58217", "58219", "58222", "58229", "58230", "58350", "58355":
		return true
	}
	return false
}

func WithdrawalIssue(err error) string {
	var diag *BalanceError
	if !errors.As(err, &diag) {
		return "wd:response"
	}
	if diag.Code != "" {
		return "wd:" + diag.Code
	}
	if diag.Status != 0 {
		return "wd:HTTP " + strconv.Itoa(diag.Status)
	}
	return "wd:" + diag.Kind
}

func (e *BalanceError) WithdrawalFailure() (issue string, definitive bool) {
	return WithdrawalIssue(e), ConfirmedRejection(e)
}

func (g Client) SubmitWithdrawal(ctx context.Context, clientID, address, chain, net string) (string, error) {
	return g.submitAsset(ctx, clientID, address, chain, net, "USDT")
}
func (g Client) submitAsset(ctx context.Context, clientID, address, chain, net, asset string) (string, error) {
	var rows []struct{ WdID, ClientID string }
	err := g.OKX(ctx, "/api/v5/asset/withdrawal", map[string]string{
		"ccy": asset, "dest": "4", "amt": net, "chain": chain, "toAddr": address, "clientId": clientID,
	}, &rows)
	if err != nil {
		return "", err
	}
	if len(rows) != 1 || rows[0].WdID == "" || rows[0].ClientID != clientID {
		return "", ErrWithdrawalReceipt
	}
	return rows[0].WdID, nil
}
