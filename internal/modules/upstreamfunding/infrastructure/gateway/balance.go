package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
)

const balancePath = "/api/v5/asset/balances?ccy=USDT"

var balanceCode = regexp.MustCompile("^[0-9]{5}$")

// BalanceError contains only fields safe to show an authenticated administrator.
type BalanceError struct {
	Kind, Code, IP string
	Status         int
}

func (e *BalanceError) Error() string { return "OKX balance: " + e.Kind }

func balanceTransportError(err error) error {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return &BalanceError{Kind: "timeout"}
	}
	return &BalanceError{Kind: "network"}
}

var balanceKinds = map[string]string{
	"50101": "environment", "50102": "clock", "50105": "passphrase",
	"50110": "ip", "50111": "key", "50119": "key", "50113": "signature",
	"50120": "permission", "50121": "location",
}

func decodeBalanceResponse(resp *http.Response, out any) error {
	const limit = 256 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return balanceTransportError(err)
	}
	var env struct {
		Code, Msg string
		Data      json.RawMessage
	}
	valid := len(raw) <= limit && json.Unmarshal(raw, &env) == nil
	success := resp.StatusCode >= 200 && resp.StatusCode < 300
	if valid && success && env.Code == "0" && strings.HasPrefix(strings.TrimSpace(string(env.Data)), "[") {
		return json.Unmarshal(raw, out)
	}
	diag := &BalanceError{Kind: "response", Status: resp.StatusCode}
	if valid && balanceCode.MatchString(env.Code) {
		diag.Code = env.Code
		diag.Kind = balanceKinds[env.Code]
		if diag.Kind == "" {
			diag.Kind = "rejected"
		}
		if diag.Kind == "ip" {
			for _, word := range strings.Fields(env.Msg) {
				if ip, e := netip.ParseAddr(strings.Trim(word, "[](){},;。")); e == nil && ip.Zone() == "" {
					diag.IP = ip.String()
					break
				}
			}
		}
	}
	return diag
}
