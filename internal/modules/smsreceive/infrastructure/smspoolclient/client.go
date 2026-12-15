package smspoolclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/shopspring/decimal"
)

const BaseURL = "https://api.smspool.net"
const OpenAIServiceID = 671
const responseLimit = 2 << 20

// Read-only pricing methods and explicit number allocation are separate.
// Checking a connection or refreshing prices can never buy a number.
type Client struct {
	key     string
	baseURL string
	http    *http.Client
}

var _ contract.PricingProvider = (*Client)(nil)

func New(key string) *Client {
	return &Client{key: strings.TrimSpace(key), baseURL: BaseURL, http: &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func failure(code string, status int) error {
	return &contract.ProviderError{Code: code, HTTPStatus: status}
}

func (c *Client) read(ctx context.Context, path string, data url.Values, authenticated bool, out any) error {
	if authenticated && (c.key == "" || strings.ContainsAny(c.key, "\r\n")) {
		return failure("invalid_key", 0)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, strings.NewReader(data.Encode()))
	if err != nil {
		return failure("invalid_request", 0)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if authenticated {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return failure("transport_error", 0)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		seconds, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		if seconds < 1 || seconds > 3600 {
			seconds = 30
		}
		return &contract.ProviderError{Code: "rate_limited", HTTPStatus: resp.StatusCode, RetryAfterSeconds: seconds}
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return failure("invalid_key", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return failure("upstream_error", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	if err != nil || len(body) > responseLimit {
		return failure("invalid_response", resp.StatusCode)
	}
	// Never propagate upstream bodies: they can contain credentials or messages.
	if json.Unmarshal(body, out) != nil {
		return failure("invalid_response", resp.StatusCode)
	}
	return nil
}

func amount(value string, allowZero bool) (string, bool) {
	if len(value) == 0 || len(value) > 32 {
		return "", false
	}
	for _, c := range value {
		if (c < '0' || c > '9') && c != '.' {
			return "", false
		}
	}
	n, err := decimal.NewFromString(value)
	if err != nil || n.IsNegative() || (!allowZero && n.IsZero()) || n.Exponent() < -6 || n.GreaterThan(decimal.NewFromInt(100000000)) {
		return "", false
	}
	return n.String(), true
}

func (c *Client) Balance(ctx context.Context) (string, error) {
	var result struct {
		Balance string `json:"balance"`
	}
	if err := c.read(ctx, "/request/balance", nil, true, &result); err != nil {
		return "", err
	}
	v, ok := amount(result.Balance, true)
	if !ok {
		return "", failure("invalid_response", 200)
	}
	return v, nil
}

func (c *Client) Countries(ctx context.Context) ([]contract.NumberCountry, error) {
	var rows []struct {
		ID       int    `json:"ID"`
		Name     string `json:"name"`
		Code     string `json:"short_name"`
		DialCode string `json:"cc"`
	}
	if err := c.read(ctx, "/country/retrieve_all", nil, false, &rows); err != nil {
		return nil, err
	}
	if rows == nil {
		return nil, failure("invalid_response", 200)
	}
	result := make([]contract.NumberCountry, 0, len(rows))
	for _, row := range rows {
		if row.ID <= 0 || row.Name == "" || len(row.Name) > 120 || len(row.Code) > 8 || len(row.DialCode) > 8 {
			return nil, failure("invalid_response", 200)
		}
		result = append(result, contract.NumberCountry{ID: row.ID, Name: row.Name, Code: row.Code, DialCode: row.DialCode})
	}
	return result, nil
}

func (c *Client) Prices(ctx context.Context) ([]contract.NumberPrice, error) {
	var rows []struct {
		Service int    `json:"service"`
		Country int    `json:"country"`
		Name    string `json:"country_name"`
		Code    string `json:"short_name"`
		Pool    int    `json:"pool"`
		Price   string `json:"price"`
	}
	if err := c.read(ctx, "/request/pricing", url.Values{"service": {strconv.Itoa(OpenAIServiceID)}}, false, &rows); err != nil {
		return nil, err
	}
	if rows == nil {
		return nil, failure("invalid_response", 200)
	}
	result := make([]contract.NumberPrice, 0, len(rows))
	for _, row := range rows {
		cost, ok := amount(row.Price, false)
		if !ok || row.Service != OpenAIServiceID || row.Country <= 0 || row.Pool <= 0 || row.Name == "" || len(row.Name) > 120 || len(row.Code) > 8 {
			return nil, failure("invalid_response", 200)
		}
		result = append(result, contract.NumberPrice{CountryID: row.Country, CountryName: row.Name, CountryCode: row.Code, PoolID: row.Pool, CostUSD: cost})
	}
	return result, nil
}
