package domain

import (
	"errors"
	"regexp"
	"strings"

	"github.com/shopspring/decimal"
)

var ErrFundingConflict = errors.New("funding state changed")

const PolygonUSDT = "0xc2132D05D31c914a87C6611C10748AEb04B58e8F"

var PolygonAddressPattern = regexp.MustCompile("^0x[0-9a-fA-F]{40}$")

func PolygonRecipient(address string) bool {
	return PolygonAddressPattern.MatchString(address) && address != "0x0000000000000000000000000000000000000000" && !strings.EqualFold(address, PolygonUSDT)
}

func ParseAmount(v string, precision int32) (decimal.Decimal, error) {
	if len(v) == 0 || len(v) > 20 || strings.Trim(v, "0123456789.") != "" {
		return decimal.Zero, errors.New("amount")
	}
	n, err := decimal.NewFromString(v)
	if err != nil || !n.IsPositive() || !n.Equal(n.Round(precision)) || n.GreaterThan(decimal.NewFromInt(999999999)) {
		return decimal.Zero, errors.New("amount")
	}
	return n, nil
}

type WithdrawalReceipt struct {
	Ccy   string `json:"ccy,omitempty"`
	Chain string `json:"chain,omitempty"`
	Amt   string `json:"amt,omitempty"`
	To    string `json:"to,omitempty"`
	WdID  string `json:"wdId"`
	State string `json:"state"`
	TxID  string `json:"txId,omitempty"`
}
