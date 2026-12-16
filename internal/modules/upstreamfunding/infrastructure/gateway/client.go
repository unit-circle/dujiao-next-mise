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
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/shopspring/decimal"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const SupplierOrigin = "https://getcodex.plus"
const CashierOrigin = "https://gmpay.getcodex.plus"
const exchange = "https://www.okx.com"
const PolygonUSDT = d.PolygonUSDT

var identifier = regexp.MustCompile("^[a-zA-Z0-9_-]{1,100}$")
var AddressPattern = d.PolygonAddressPattern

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
	diagnose := origin == exchange && (strings.HasPrefix(path, "/api/v5/asset/balances?ccy=") || strings.HasPrefix(path, "/api/v5/asset/currencies?ccy=") || withdrawalPath(path))
	resp, err := g.client.Do(req)
	if err != nil {
		if diagnose {
			return balanceTransportError(err)
		}
		return errors.New("network")
	}
	defer resp.Body.Close()
	if diagnose {
		return decodeBalanceResponse(resp, out)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if origin == SupplierOrigin && (resp.StatusCode == 401 || resp.StatusCode == 403) {
			return errors.New("supplier_denied")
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
		return errors.New("okx_rejected")
	}
	return json.Unmarshal(env.Data, out)
}
func (g Client) AvailableUSDT(ctx context.Context) (string, error) {
	var rows []struct{ Ccy, AvailBal string }
	if err := g.OKX(ctx, balancePath, nil, &rows); err != nil {
		var diag *BalanceError
		if errors.As(err, &diag) {
			return "", diag
		}
		return "", &BalanceError{Kind: "response"}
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
	return "", &BalanceError{Kind: "response"}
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
	return g.invoice(ctx, id, selectNetwork, true, "polygon")
}
func (g Client) CurrentInvoice(ctx context.Context, id string) (Invoice, error) {
	return g.invoice(ctx, id, false, false, "")
}
func (g Client) invoice(ctx context.Context, id string, selectNetwork, allowSwitch bool, name string) (Invoice, error) {
	var env struct {
		Code int `json:"status_code"`
		Data Invoice
	}
	path := "/pay/checkout-counter-resp/" + id
	var body any
	if selectNetwork {
		path = "/pay/switch-network"
		body = map[string]string{"trade_id": id, "token": "USDT", "network": name}
	}
	err := g.Request(ctx, CashierOrigin, path, body, "", &env)
	if err == nil && (env.Code != 200 || env.Data.Trade != id) {
		err = errors.New("invoice")
	}
	if err == nil && allowSwitch && !selectNetwork && env.Data.Status == 4 {
		return g.invoice(ctx, id, true, false, name)
	}
	return env.Data, err
}

func (g Client) Credited(ctx context.Context, id string) (bool, error) {
	status, err := g.TopupStatus(ctx, id)
	return status == "CREDITED", err
}
func (g Client) TopupStatus(ctx context.Context, id string) (string, error) {
	path := "/api/v1/topups"
	for i := 0; i < 100; i++ {
		var page struct {
			Items []struct{ ID, Status string }
			Older string
		}
		if err := g.Request(ctx, SupplierOrigin, path, nil, "", &page); err != nil {
			return "", err
		}
		for _, item := range page.Items {
			if item.ID == id {
				return item.Status, nil
			}
		}
		if page.Older == "" {
			return "", nil
		}
		path = "/api/v1/topups?before=" + url.QueryEscape(page.Older)
	}
	return "", errors.New("history")
}
