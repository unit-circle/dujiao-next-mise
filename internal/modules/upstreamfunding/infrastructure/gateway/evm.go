package gateway

import (
	"context"
	"crypto/sha256"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
)

var assetSymbol = regexp.MustCompile("^[A-Z0-9]{1,24}$")

// OKX currencies exposes exchange-specific names, not an EVM chain ID.
// Match whole network names only. A 0x address alone cannot identify a chain.
var evmNames = func() map[string]bool {
	names := map[string]bool{}
	for _, name := range strings.Split("ERC20|Ethereum|EthereumPoW|Arbitrum One|Arbitrum|Arbitrum Nova|Optimism|OP Mainnet|Base|Polygon|Polygon zkEVM|Polygon (USDT0)|Avalanche C|Avalanche C-Chain|Avalanche C Chain|AVAX C-Chain|BNB Smart Chain|BNB Chain|BSC|BEP20|opBNB|X Layer|XLayer|OKTC|OKT Chain|zkSync Era|Linea|Scroll|Mantle|Plasma|Blast|Sonic|Fantom|Celo|Cronos|Gnosis|Kava EVM|Metis|Mode|Mode Network|Berachain|Core|Kaia|Klaytn|Taiko|Unichain|Uni Chain|Zora|Ink|World Chain|Worldchain|HyperEVM|Sei EVM|Flare|Moonbeam|Moonriver|ApeChain|Boba|Bitlayer|BOB|Chiliz|Conflux eSpace|Gravity Alpha|Katana|Manta Pacific|MegaETH|Merlin|Monad|PulseChain|Ronin|Stable|Tempo|ZetaChain|0G|Abstract|Soneium|Morph|Swellchain|Rootstock|Vana|Story|Immutable zkEVM|Lens|Fraxtal|Sophon|Hemi|Lisk|Zircuit|opBNB Chain|Scroll Mainnet", "|") {
		names[strings.ToLower(name)] = true
	}
	return names
}()

func (g Client) AccountFingerprint() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(g.Keys.Key)))
}
func evmChain(asset, chain string) bool {
	return assetSymbol.MatchString(asset) && strings.HasPrefix(chain, asset+"-") && evmNames[strings.ToLower(strings.TrimPrefix(chain, asset+"-"))]
}
func (g Client) EVMNetworks(ctx context.Context, asset string) ([]d.EVMNetwork, error) {
	if !g.WithdrawalsEnabled() || !assetSymbol.MatchString(asset) {
		return nil, termsFailure("chain")
	}
	var rows []network
	if err := g.OKX(ctx, "/api/v5/asset/currencies?ccy="+asset, nil, &rows); err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, r := range rows {
		if r.Ccy == asset {
			counts[strings.ToLower(r.Chain)]++
		}
	}
	result := []d.EVMNetwork{}
	for _, r := range rows {
		if r.Ccy != asset || !evmChain(asset, r.Chain) || counts[strings.ToLower(r.Chain)] != 1 {
			continue
		}
		contract := strings.ToLower(r.CtAddr)
		if contract != "" && (!d.PolygonAddressPattern.MatchString(contract) || contract == "0x0000000000000000000000000000000000000000") {
			continue
		}
		if strings.EqualFold(r.Chain, "USDT-Polygon") && !strings.EqualFold(contract, d.PolygonUSDT) {
			continue
		}
		if (asset == "USDT" || asset == "USDC") && contract == "" {
			continue
		}
		info, _, err := r.validateAsset(nil, asset, r.Chain, contract)
		if err != nil {
			continue
		}
		prec, _ := strconv.Atoi(info.Precision)
		result = append(result, d.EVMNetwork{Chain: r.Chain, Contract: contract, Fee: info.Fee, Minimum: info.Minimum, Maximum: info.Maximum, Precision: int32(prec)})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Chain < result[j].Chain })
	return result, nil
}
func (g Client) EVMAvailable(ctx context.Context, asset string) (string, error) {
	if !assetSymbol.MatchString(asset) {
		return "", termsFailure("chain")
	}
	var rows []struct{ Ccy, AvailBal string }
	if err := g.OKX(ctx, "/api/v5/asset/balances?ccy="+asset, nil, &rows); err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "0", nil
	}
	if len(rows) == 1 && rows[0].Ccy == asset {
		if n, ok := termNumber(rows[0].AvailBal); ok {
			return n.String(), nil
		}
	}
	return "", &BalanceError{Kind: "response"}
}
func (g Client) SubmitEVM(ctx context.Context, row d.BitgetWithdrawal) (string, error) {
	if row.BindingID == "" || !evmChain(row.Asset, row.Chain) || !d.PolygonRecipient(row.Address) || strings.EqualFold(row.Address, row.Contract) {
		return "", termsFailure("chain")
	}
	return g.submitAsset(ctx, row.ClientID, row.Address, row.Chain, row.Net, row.Asset)
}
