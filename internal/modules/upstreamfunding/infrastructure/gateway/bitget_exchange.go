package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/shopspring/decimal"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ExchangeReader deliberately has no transfer methods. Bitget Wallet uses a different API.
type ExchangeReader struct {
	client *http.Client
	keys   Credentials
}

var exchangeTransport = &http.Transport{DialContext: func(ctx context.Context, _ string, addr string) (net.Conn, error) {
	return (&net.Dialer{Timeout: 6 * time.Second}).DialContext(ctx, "tcp4", addr)
}, IdleConnTimeout: 60 * time.Second, TLSHandshakeTimeout: 6 * time.Second}
var errExchange = errors.New("exchange_read")

func NewExchangeReader(client *http.Client, keys Credentials) *ExchangeReader {
	c := *client
	if c.Transport == nil {
		if _, standard := http.DefaultTransport.(*http.Transport); standard {
			c.Transport = exchangeTransport
		} else {
			c.Transport = http.DefaultTransport
		}
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &ExchangeReader{&c, keys}
}
func (r *ExchangeReader) get(ctx context.Context, path string, q url.Values, out any) error {
	uri := path + "?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, "GET", "https://api.bitget.com"+uri, nil)
	if err != nil {
		return errExchange
	}
	if strings.HasPrefix(path, "/api/v3/account/") {
		if r.keys.Key == "" || r.keys.Secret == "" || r.keys.Passphrase == "" {
			return errExchange
		}
		ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
		mac := hmac.New(sha256.New, []byte(r.keys.Secret))
		mac.Write([]byte(ts + "GET" + uri))
		req.Header.Set("ACCESS-KEY", r.keys.Key)
		req.Header.Set("ACCESS-TIMESTAMP", ts)
		req.Header.Set("ACCESS-PASSPHRASE", r.keys.Passphrase)
		req.Header.Set("ACCESS-SIGN", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	}
	req.Header.Set("locale", "en-US")
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		return errExchange
	}
	defer resp.Body.Close()
	var envelope struct {
		Code string
		Data json.RawMessage
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || json.Unmarshal(body, &envelope) != nil {
		return errExchange
	}
	if resp.StatusCode != 200 || envelope.Code != "00000" {
		code := ""
		if len(envelope.Code) == 5 && strings.Trim(envelope.Code, "0123456789") == "" {
			code = envelope.Code
		}
		return &BitgetReadError{Service: "exchange", Code: code, Status: resp.StatusCode}
	}
	if string(envelope.Data) == "null" || json.Unmarshal(envelope.Data, out) != nil {
		return errExchange
	}
	return nil
}
func (r *ExchangeReader) Balance(ctx context.Context, coin string) (string, error) {
	if !assetSymbol.MatchString(coin) {
		return "", errExchange
	}
	var rows []struct{ Coin, Available string }
	if err := r.get(ctx, "/api/v3/account/funding-assets", url.Values{"coin": {coin}}, &rows); err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "0", nil
	}
	if len(rows) == 1 && strings.EqualFold(rows[0].Coin, coin) {
		if n, ok := termNumber(rows[0].Available); ok {
			return n.String(), nil
		}
	}
	return "", errExchange
}

type ExchangeRoute struct {
	Chain      string `json:"chain"`
	Contract   string `json:"contract"`
	Deposit    bool   `json:"deposit"`
	Withdraw   bool   `json:"withdraw"`
	Minimum    string `json:"minimum"`
	Fee        string `json:"fee"`
	DepositMin string `json:"deposit_min"`
	Scale      int    `json:"scale"`
	Step       string `json:"step"`
}

func exchangeChain(name string) string {
	switch strings.ToLower(name) {
	case "ethereum", "erc20":
		return "erc20"
	case "arbitrum", "arbitrum one", "arbitrumone":
		return "arbitrumone"
	case "bnb smart chain", "bnb chain", "bsc", "bep20":
		return "bep20"
	case "avalanche c", "avalanche c-chain", "avalanche c chain", "avax c-chain", "avaxc-chain":
		return "avaxc-chain"
	case "polygon (usdt0)":
		return "polygon"
	case "op mainnet":
		return "optimism"
	case "x layer":
		return "xlayer"
	}
	if evmNames[strings.ToLower(name)] {
		return strings.ToLower(name)
	}
	return ""
}
func (r *ExchangeReader) Routes(ctx context.Context, coin string) ([]ExchangeRoute, error) {
	if !assetSymbol.MatchString(coin) {
		return nil, errExchange
	}
	var rows []struct {
		Coin   string
		Chains []struct{ Chain, NeedTag, ContractAddress, Rechargeable, Withdrawable, MinWithdrawAmount, WithdrawFee, MinDepositAmount, WithdrawMinScale, WithdrawStep, ExtraWithdrawFee string }
	}
	if err := r.get(ctx, "/api/v2/spot/public/coins", url.Values{"coin": {coin}}, &rows); err != nil {
		return nil, err
	}
	if len(rows) != 1 || !strings.EqualFold(rows[0].Coin, coin) {
		return nil, errExchange
	}
	out := []ExchangeRoute{}
	seen := map[string]bool{}
	for _, v := range rows[0].Chains {
		key := exchangeChain(v.Chain)
		if key == "" || v.NeedTag != "false" {
			continue
		}
		if seen[key] {
			return nil, errExchange
		}
		seen[key] = true
		ct := strings.ToLower(v.ContractAddress)
		if ct != "" && (!d.PolygonAddressPattern.MatchString(ct) || ct == "0x0000000000000000000000000000000000000000") || ct == "" && (coin == "USDT" || coin == "USDC") {
			continue
		}
		_, feeOK := termNumber(v.WithdrawFee)
		_, minOK := termNumber(v.MinWithdrawAmount)
		_, depOK := termNumber(v.MinDepositAmount)
		scale, err := strconv.Atoi(v.WithdrawMinScale)
		_, stepOK := termNumber(v.WithdrawStep)
		extra, zero := termNumber(v.ExtraWithdrawFee)
		withdraw := v.Withdrawable == "true" && feeOK && minOK && err == nil && scale >= 0 && scale <= 18 && stepOK && (v.ExtraWithdrawFee == "" || zero && extra.IsZero())
		out = append(out, ExchangeRoute{Chain: v.Chain, Contract: ct, Deposit: v.Rechargeable == "true" && depOK, Withdraw: withdraw, Minimum: v.MinWithdrawAmount, Fee: v.WithdrawFee, DepositMin: v.MinDepositAmount, Scale: scale, Step: v.WithdrawStep})
	}
	return out, nil
}
func (r *ExchangeReader) Address(ctx context.Context, coin, chain string) (string, error) {
	if !assetSymbol.MatchString(coin) || exchangeChain(chain) == "" {
		return "", errExchange
	}
	var a struct{ Coin, Chain, Address, Tag string }
	if err := r.get(ctx, "/api/v3/account/deposit-address", url.Values{"coin": {coin}, "chain": {chain}}, &a); err != nil {
		return "", err
	}
	if !strings.EqualFold(coin, a.Coin) || !strings.EqualFold(chain, a.Chain) || a.Tag != "" || !d.PolygonRecipient(a.Address) {
		return "", errExchange
	}
	return a.Address, nil
}
func (v ExchangeRoute) Accepts(coin, chain, contract string) bool {
	return v.Deposit && exchangeChain(v.Chain) == exchangeChain(strings.TrimPrefix(chain, coin+"-")) && v.Contract == contract
}
func (r *ExchangeReader) VerifyDeposit(ctx context.Context, b d.EVMBinding, net decimal.Decimal) error {
	routes, e := r.Routes(ctx, b.Asset)
	if e != nil {
		return e
	}
	for _, v := range routes {
		if v.Accepts(b.Asset, b.Chain, b.Contract) {
			min, ok := termNumber(v.DepositMin)
			if !ok || net.LessThan(min) {
				return errors.New("evm_amount")
			}
			address, e := r.Address(ctx, b.Asset, v.Chain)
			if e != nil {
				return e
			}
			if strings.EqualFold(address, b.Address) {
				return nil
			}
		}
	}
	return errors.New("exchange_mismatch")
}

func (r *ExchangeReader) Deposit(ctx context.Context, row d.BitgetWithdrawal) (string, time.Time, error) {
	since := row.CreatedAt.Add(-2 * time.Minute).UnixMilli()
	now := time.Now().UnixMilli()
	chain := exchangeChain(strings.TrimPrefix(row.Chain, row.Asset+"-"))
	if chain == "" || row.TxID == "" || !assetSymbol.MatchString(row.Asset) {
		return "", time.Time{}, errExchange
	}
	q := url.Values{"coin": {row.Asset}, "startTime": {strconv.FormatInt(since, 10)}, "endTime": {strconv.FormatInt(now, 10)}, "limit": {"100"}}
	for page := 0; page < 10; page++ {
		var rows []struct{ OrderID, RecordID, TxID, Coin, Type, Dest, Size, Status, ToAddress, Chain, CreatedTime string }
		if e := r.get(ctx, "/api/v3/account/deposit-records", q, &rows); e != nil {
			return "", time.Time{}, e
		}
		var cursor uint64
		for _, v := range rows {
			if id, e := strconv.ParseUint(v.OrderID, 10, 64); e == nil && (cursor == 0 || id < cursor) {
				cursor = id
			}
			hash := v.TxID
			if hash == "" {
				hash = v.RecordID
			}
			if !strings.EqualFold(hash, row.TxID) || v.Dest != "on_chain" || v.Type != "deposit" {
				continue
			}
			amount, ok := termNumber(v.Size)
			ts, err := strconv.ParseInt(v.CreatedTime, 10, 64)
			if err != nil || ts < since || ts > now+120000 || !ok || amount.String() != row.Net || !strings.EqualFold(row.Address, v.ToAddress) || chain != exchangeChain(v.Chain) || !strings.EqualFold(v.Coin, row.Asset) {
				return "mismatch", time.Time{}, nil
			}
			switch v.Status {
			case "success":
				return "received", time.UnixMilli(ts).UTC(), nil
			case "fail", "failed":
				return "failed", time.Time{}, nil
			case "pending":
				return "pending", time.Time{}, nil
			default:
				return "", time.Time{}, errExchange
			}
		}
		if len(rows) < 100 {
			return "pending", time.Time{}, nil
		}
		if cursor == 0 || q.Get("cursor") == strconv.FormatUint(cursor, 10) {
			break
		}
		q.Set("cursor", strconv.FormatUint(cursor, 10))
	}
	return "", time.Time{}, errExchange
}
