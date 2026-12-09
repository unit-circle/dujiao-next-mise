package gateway

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/shopspring/decimal"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const SupplierOrigin = "https://getcodex.plus"
const CashierOrigin = "https://gmpay.getcodex.plus"
const exchange = "https://www.okx.com"
const PolygonUSDT = "0xc2132D05D31c914a87C6611C10748AEb04B58e8F"

var identifier = regexp.MustCompile("^[a-zA-Z0-9_-]{1,100}$")
var AddressPattern = regexp.MustCompile("^0x[0-9a-fA-F]{40}$")

type Credentials struct {
	Key        string `json:"key"`
	Secret     string `json:"secret"`
	Passphrase string `json:"passphrase"`
}
type Client struct {
	Active bool
	client *http.Client
	Keys   Credentials
	token  string
}

func New(client *http.Client, token string) Client { return Client{client: client, token: token} }

// SupplierKeyHash pins automatic funding to the account approved by the finance operator.
func (g Client) SupplierKeyHash() string {
	sum := sha256.Sum256([]byte(g.token))
	return hex.EncodeToString(sum[:])
}

func (g Client) Request(ctx context.Context, origin, path string, body any, key string, out any) error {
	method := "GET"
	var raw []byte
	var err error
	if body != nil {
		method = "POST"
		raw, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, origin+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	switch origin {
	case SupplierOrigin:
		req.Header.Set("Authorization", "Bearer "+g.token)
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
	case exchange:
		ts := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		mac := hmac.New(sha256.New, []byte(g.Keys.Secret))
		fmt.Fprint(mac, ts+method+path)
		mac.Write(raw)
		req.Header.Set("OK-ACCESS-KEY", g.Keys.Key)
		req.Header.Set("OK-ACCESS-PASSPHRASE", g.Keys.Passphrase)
		req.Header.Set("OK-ACCESS-TIMESTAMP", ts)
		req.Header.Set("OK-ACCESS-SIGN", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	case CashierOrigin:
	default:
		return errors.New("origin")
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return errors.New("network")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if origin == SupplierOrigin && (resp.StatusCode == 401 || resp.StatusCode == 403) {
			return errors.New("supplier_denied")
		}
		if origin == exchange && path == "/api/v5/asset/withdrawal" && (resp.StatusCode == 401 || resp.StatusCode == 403) {
			return errors.New("withdrawal_denied")
		}
		return errors.New("gateway")
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(out)
}
func (g Client) OKX(ctx context.Context, path string, input, out any) error {
	var env struct {
		Code string
		Data json.RawMessage
	}
	if err := g.Request(ctx, exchange, path, input, "", &env); err != nil {
		return err
	}
	if env.Code != "0" {
		// Only explicit authorization/parameter rejections are safe to release.
		// Timeouts and undocumented responses stay under read-only reconciliation.
		if path == "/api/v5/asset/withdrawal" && (env.Code == "50110" || env.Code == "50111" || env.Code == "50113" || env.Code == "51000" || env.Code == "58229" || env.Code == "58350" || env.Code == "58355") {
			return errors.New("withdrawal_denied")
		}
		return errors.New("okx_rejected")
	}
	return json.Unmarshal(env.Data, out)
}
func (g Client) AvailableUSDT(ctx context.Context) (string, error) {
	var rows []struct{ Ccy, AvailBal string }
	if err := g.OKX(ctx, "/api/v5/asset/balances?ccy=USDT", nil, &rows); err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "0", nil
	}
	for _, r := range rows {
		if r.Ccy == "USDT" {
			n, e := decimal.NewFromString(r.AvailBal)
			if e == nil && !n.IsNegative() {
				return n.String(), nil
			}
		}
	}
	return "", errors.New("invalid_balance")
}
func (g Client) SupplierBalance(ctx context.Context) (decimal.Decimal, error) {
	var w struct{ Currency, Available string }
	if err := g.Request(ctx, SupplierOrigin, "/api/v1/wallet", nil, "", &w); err != nil {
		return decimal.Zero, err
	}
	n, err := decimal.NewFromString(w.Available)
	if err != nil || w.Currency != "USD" || n.IsNegative() || !n.IsInteger() {
		return decimal.Zero, errors.New("invalid_balance")
	}
	return n.Shift(-2), nil
}
func (g Client) CreateCheckout(ctx context.Context, id string, usd decimal.Decimal) (string, string, error) {
	var result struct{ ID, CheckoutURL string }
	err := g.Request(ctx, SupplierOrigin, "/api/v1/topups", map[string]string{"amountMinor": usd.Shift(2).StringFixed(0), "provider": "gmpay"}, id, &result)
	if err != nil {
		return "", "", err
	}
	u, err := url.Parse(result.CheckoutURL)
	if err != nil || u.Scheme != "https" || u.Host != "gmpay.getcodex.plus" || u.User != nil || !identifier.MatchString(result.ID) {
		return "", "", errors.New("checkout")
	}
	for _, prefix := range []string{"/cashier/", "/pay/checkout-counter/"} {
		if t, ok := strings.CutPrefix(u.Path, prefix); ok && identifier.MatchString(t) {
			return result.ID, t, nil
		}
	}
	return "", "", errors.New("checkout")
}

type Invoice struct {
	Trade                    string          `json:"trade_id"`
	USD                      decimal.Decimal `json:"amount"`
	Actual                   decimal.Decimal `json:"actual_amount"`
	Currency, Token, Network string
	Address                  string `json:"receive_address"`
	Status                   int
	Expiry                   int64 `json:"expiration_time"`
}

func (g Client) Invoice(ctx context.Context, id string, selectNetwork bool) (Invoice, error) {
	var env struct {
		Code int `json:"status_code"`
		Data Invoice
	}
	path := "/pay/checkout-counter-resp/" + id
	var body any
	if selectNetwork {
		path = "/pay/switch-network"
		body = map[string]string{"trade_id": id, "token": "USDT", "network": "polygon"}
	}
	err := g.Request(ctx, CashierOrigin, path, body, "", &env)
	if err == nil && (env.Code != 200 || env.Data.Trade != id) {
		err = errors.New("invoice")
	}
	if err == nil && !selectNetwork && env.Data.Status == 4 {
		return g.Invoice(ctx, id, true)
	}
	return env.Data, err
}

type network struct {
	Ccy, Chain, CtAddr, Fee, FeeCcy, MinWd, MaxWd, WdTickSz, BurningFeeRate string
	CanWd                                                                   bool
}

func (g Client) WithdrawalTerms(ctx context.Context, net decimal.Decimal) (network, decimal.Decimal, error) {
	var rows []network
	if err := g.OKX(ctx, "/api/v5/asset/currencies?ccy=USDT", nil, &rows); err != nil {
		return network{}, decimal.Zero, err
	}
	for _, r := range rows {
		if !r.CanWd || r.Ccy != "USDT" || !strings.EqualFold(r.Chain, "USDT-Polygon") || !strings.EqualFold(r.CtAddr, PolygonUSDT) || (r.FeeCcy != "" && r.FeeCcy != "USDT") {
			continue
		}
		fee, e := decimal.NewFromString(r.Fee)
		min, e2 := decimal.NewFromString(r.MinWd)
		max, e3 := decimal.NewFromString(r.MaxWd)
		if r.BurningFeeRate != "" {
			burn, err := decimal.NewFromString(r.BurningFeeRate)
			if err != nil || !burn.IsZero() {
				continue
			}
		}
		precision, e4 := strconv.Atoi(r.WdTickSz)
		if e4 != nil || precision < 0 || precision > 18 || !net.Equal(net.Round(int32(precision))) || e != nil || e2 != nil || e3 != nil || fee.IsNegative() || net.LessThan(min) || net.GreaterThan(max) {
			break
		}
		return r, fee, nil
	}
	return network{}, decimal.Zero, errors.New("network_limits")
}
func (g Client) Credited(ctx context.Context, id string) (bool, error) {
	path := "/api/v1/topups"
	for i := 0; i < 100; i++ {
		var page struct {
			Items []struct{ ID, Status string }
			Older string
		}
		if err := g.Request(ctx, SupplierOrigin, path, nil, "", &page); err != nil {
			return false, err
		}
		for _, item := range page.Items {
			if item.ID == id {
				return item.Status == "CREDITED", nil
			}
		}
		if page.Older == "" {
			return false, nil
		}
		path = "/api/v1/topups?before=" + url.QueryEscape(page.Older)
	}
	return false, errors.New("history")
}
