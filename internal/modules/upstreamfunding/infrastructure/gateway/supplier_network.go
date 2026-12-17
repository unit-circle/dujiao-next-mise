package gateway

import (
	"context"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/shopspring/decimal"
	"strings"
)

func CashierNetwork(chain string) string {
	switch strings.ToLower(chain) {
	case "", "usdt-polygon", "usdt-polygon (usdt0)":
		return "polygon"
	case "usdt-bsc", "usdt-bnb smart chain", "usdt-bnb chain", "usdt-bep20":
		return "binance"
	}
	return ""
}

func (g Client) InvoiceForChain(ctx context.Context, id, chain string) (Invoice, error) {
	name := CashierNetwork(chain)
	if name == "" {
		return Invoice{}, termsFailure("chain")
	}
	return g.invoice(ctx, id, false, true, name)
}

// Match both the network and the asset contract before offering a route.
func (g Client) SupplierRoutes(ctx context.Context) ([]TermsReport, error) {
	rows, err := g.supplierRows(ctx)
	if err != nil {
		return nil, err
	}
	out := []TermsReport{}
	for _, r := range rows {
		report, _, _ := r.validateAsset(nil, "USDT", r.Chain, r.CtAddr)
		out = append(out, report)
	}
	return out, nil
}
func (g Client) supplierRows(ctx context.Context) ([]network, error) {
	var cfg struct {
		Code int `json:"status_code"`
		Data struct {
			Assets []struct {
				Network string
				Tokens  []string
				Details map[string]struct {
					Contract string `json:"contract_address"`
				} `json:"token_details"`
			} `json:"supported_assets"`
		}
	}
	if err := g.Request(ctx, CashierOrigin, "/payments/gmpay/v1/config", nil, "", &cfg); err != nil {
		return nil, err
	}
	if cfg.Code != 200 {
		return nil, termsFailure("data")
	}
	var rows []network
	if err := g.OKX(ctx, currencyPath, nil, &rows); err != nil {
		return nil, err
	}
	out := []network{}
	for _, r := range rows {
		name := CashierNetwork(r.Chain)
		if r.Ccy != "USDT" || r.Chain == "" || name == "" {
			continue
		}
		expected := PolygonUSDT
		if name == "binance" {
			expected = d.BSCUSDT
		}
		_, _, err := r.validateAsset(nil, "USDT", r.Chain, expected)
		if err != nil {
			continue
		}
		matches := 0
		for _, a := range cfg.Data.Assets {
			if a.Network == name && strings.EqualFold(a.Details["USDT"].Contract, expected) {
				for _, token := range a.Tokens {
					if token == "USDT" {
						matches++
					}
				}
			}
		}
		if matches == 1 {
			out = append(out, r)
		}
	}
	return out, nil
}

func (g Client) SupplierTerms(ctx context.Context, chain string, net decimal.Decimal) (network, decimal.Decimal, error) {
	if chain == "" || strings.EqualFold(chain, "USDT-Polygon") {
		return g.WithdrawalTerms(ctx, net)
	}
	routes, err := g.supplierRows(ctx)
	if err != nil {
		return network{}, decimal.Zero, err
	}
	for _, r := range routes {
		if r.Chain == chain {
			_, fee, e := r.validateAsset(&net, "USDT", chain, r.CtAddr)
			return r, fee, e
		}
	}
	return network{}, decimal.Zero, termsFailure("chain")
}
