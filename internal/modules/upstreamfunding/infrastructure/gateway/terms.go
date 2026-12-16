package gateway

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
)

const currencyPath = "/api/v5/asset/currencies?ccy=USDT"

type network struct {
	Ccy, Chain, CtAddr, Fee, FeeCcy, MinWd, MaxWd, WdTickSz, BurningFeeRate string
	CanWd                                                                   *bool
	NeedTag                                                                 bool
}

// Only validated numbers and known labels are returned to the administrator.
type TermsReport struct {
	Issue     string `json:"issue,omitempty"`
	Chain     string `json:"chain,omitempty"`
	Fee       string `json:"fee,omitempty"`
	Minimum   string `json:"minimum,omitempty"`
	Maximum   string `json:"maximum,omitempty"`
	Precision string `json:"precision,omitempty"`
}

type termsFailure string

// Keep the original classification for the separate Bitget confirmation flow.
func (termsFailure) Error() string { return "network_limits" }

func TermsIssue(err error) string {
	var reason termsFailure
	if errors.As(err, &reason) {
		return "terms:" + string(reason)
	}
	var diag *BalanceError
	if errors.As(err, &diag) {
		switch {
		case balanceCode.MatchString(diag.Code):
			return "terms:api:" + diag.Code
		case diag.Kind == "timeout":
			return "terms:timeout"
		case diag.Kind == "network":
			return "terms:transport"
		case diag.Status >= 300 && diag.Status <= 599:
			return "terms:http:" + strconv.Itoa(diag.Status)
		}
	}
	return "terms:data"
}

func termNumber(raw string) (decimal.Decimal, bool) {
	if len(raw) == 0 || len(raw) > 48 || strings.Trim(raw, "0123456789.") != "" {
		return decimal.Zero, false
	}
	v, err := decimal.NewFromString(raw)
	return v, err == nil && !v.IsNegative()
}

func (r network) validate(net *decimal.Decimal) (TermsReport, decimal.Decimal, error) {
	return r.validateAsset(net, "USDT", "USDT-Polygon", PolygonUSDT)
}
func (r network) validateAsset(net *decimal.Decimal, asset, chain, contract string) (TermsReport, decimal.Decimal, error) {
	var report TermsReport
	fail := func(reason string) (TermsReport, decimal.Decimal, error) {
		return report, decimal.Zero, termsFailure(reason)
	}
	if r.CanWd == nil {
		return fail("data")
	}
	if !*r.CanWd {
		return fail("disabled")
	}
	if !strings.EqualFold(r.CtAddr, contract) || r.NeedTag {
		return fail("contract")
	}
	if r.FeeCcy != "" && r.FeeCcy != asset {
		return fail("fee_currency")
	}
	if r.BurningFeeRate != "" {
		if burn, ok := termNumber(r.BurningFeeRate); !ok || !burn.IsZero() {
			return fail("burn")
		}
	}
	fee, ok := termNumber(r.Fee)
	if !ok {
		return fail("fee")
	}
	min, minOK := termNumber(r.MinWd)
	max, maxOK := termNumber(r.MaxWd)
	if !minOK || !maxOK || min.GreaterThan(max) {
		return fail("data")
	}
	precision, err := strconv.Atoi(r.WdTickSz)
	if err != nil || precision < 0 || precision > 18 {
		return fail("data")
	}
	report = TermsReport{Chain: chain, Fee: fee.String(), Minimum: min.String(), Maximum: max.String(), Precision: strconv.Itoa(precision)}
	if net != nil {
		switch {
		case !net.IsPositive():
			return fail("invalid_amount")
		case !net.Equal(net.Round(int32(precision))):
			return fail("precision:" + report.Precision)
		case net.LessThan(min):
			return fail("minimum:" + report.Minimum)
		case net.GreaterThan(max):
			return fail("maximum:" + report.Maximum)
		}
	}
	return report, fee, nil
}

func (g Client) polygonTerms(ctx context.Context, net *decimal.Decimal) (network, TermsReport, decimal.Decimal, error) {
	var rows []network
	if err := g.OKX(ctx, currencyPath, nil, &rows); err != nil {
		return network{}, TermsReport{}, decimal.Zero, err
	}
	for _, r := range rows {
		if r.Ccy == "USDT" && strings.EqualFold(r.Chain, "USDT-Polygon") {
			report, fee, err := r.validate(net)
			return r, report, fee, err
		}
	}
	return network{}, TermsReport{}, decimal.Zero, termsFailure("chain")
}

// CheckWithdrawalTerms only queries currencies. No cashier or withdrawal is created.
func (g Client) CheckWithdrawalTerms(ctx context.Context, net *decimal.Decimal) TermsReport {
	_, report, _, err := g.polygonTerms(ctx, net)
	if err != nil {
		report.Issue = TermsIssue(err)
	}
	return report
}

func (g Client) WithdrawalTerms(ctx context.Context, net decimal.Decimal) (network, decimal.Decimal, error) {
	r, _, fee, err := g.polygonTerms(ctx, &net)
	if err != nil {
		return network{}, decimal.Zero, err
	}
	return r, fee, nil
}
