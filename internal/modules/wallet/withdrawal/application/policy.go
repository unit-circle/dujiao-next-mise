package application

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	contract "github.com/dujiao-next/internal/modules/wallet/withdrawal/contract"
	"github.com/shopspring/decimal"
	"slices"
	"strings"
)

var withdrawalChannels = []string{"alipay_qr", "alipay_account", "wechat_qr", "wechat_group"}
var withdrawalSources = []string{"cash_recharge", "cash_refund", "settled_commission"}

// DefaultPolicy describes the owner's rules but deliberately does not enable
// withdrawals until the administrator explicitly confirms the configuration.
func DefaultPolicy() contract.Policy {
	return contract.Policy{Currency: "CNY", MinimumAmount: "20.00", FeeFixed: "0.00", FeePercent: "1.00", FeeMode: "deduct", AllowedSources: append([]string(nil), withdrawalSources...), Channels: append([]string(nil), withdrawalChannels...), SourceReviewMode: "verified_ledger"}
}
func ValidatePolicy(p contract.Policy) error {
	if !p.Enabled {
		return nil
	}
	if !p.RulesConfirmed || p.Currency != "CNY" || p.FeeMode != "deduct" || p.SourceReviewMode != "verified_ledger" {
		return contract.ErrInvalid
	}
	min, e := parseMoney(p.MinimumAmount)
	if e != nil || !min.IsPositive() {
		return contract.ErrInvalid
	}
	flat, e := parseMoney(p.FeeFixed)
	if e != nil || flat.IsNegative() {
		return contract.ErrInvalid
	}
	rate, e := decimal.NewFromString(p.FeePercent)
	if e != nil || rate.IsNegative() || rate.GreaterThanOrEqual(decimal.NewFromInt(100)) || !rate.Equal(rate.Round(4)) {
		return contract.ErrInvalid
	}
	if len(p.AllowedSources) != 3 || len(p.Channels) < 1 || len(p.Channels) > 4 {
		return contract.ErrInvalid
	}
	for _, source := range withdrawalSources {
		if !slices.Contains(p.AllowedSources, source) {
			return contract.ErrInvalid
		}
	}
	seen := map[string]bool{}
	for _, ch := range p.Channels {
		if !slices.Contains(withdrawalChannels, ch) || seen[ch] {
			return contract.ErrInvalid
		}
		seen[ch] = true
	}
	if flat.Add(min.Mul(rate).Div(decimal.NewFromInt(100))).Round(2).GreaterThanOrEqual(min) {
		return contract.ErrInvalid
	}
	return nil
}
func parseMoney(raw string) (decimal.Decimal, error) {
	if raw == "" || raw != strings.TrimSpace(raw) || strings.ContainsAny(raw, "eE+") {
		return decimal.Zero, contract.ErrInvalid
	}
	v, err := decimal.NewFromString(raw)
	if err != nil || v.IsNegative() || !v.Equal(v.Round(2)) || v.GreaterThan(decimal.NewFromInt(1000000000)) {
		return decimal.Zero, contract.ErrInvalid
	}
	return v, nil
}
func policySnapshot(p contract.Policy) (string, string) {
	b, _ := json.Marshal(p)
	sum := sha256.Sum256(b)
	return string(b), hex.EncodeToString(sum[:])
}
