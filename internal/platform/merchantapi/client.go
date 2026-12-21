// Package merchantapi implements the merchant recharge API without automatic retries.
package merchantapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const DefaultBaseURL = "https://admin-lm.zdhxylc.shop/api/v1"
const maxResponseBytes = 2 << 20

type Config struct {
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
}

type Client struct {
	baseURL, apiKey string
	http            *http.Client
}

func NewClient(cfg Config) (*Client, error) {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, errors.New("merchantapi: invalid base URL")
	}
	if strings.TrimSpace(cfg.APIKey) == "" || strings.ContainsAny(cfg.APIKey, "\r\n") {
		return nil, errors.New("merchantapi: invalid API key")
	}
	h := &http.Client{Timeout: 30 * time.Second}
	if cfg.HTTPClient != nil {
		*h = *cfg.HTTPClient
		if h.Timeout == 0 {
			h.Timeout = 30 * time.Second
		}
	}
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{strings.TrimRight(cfg.BaseURL, "/"), cfg.APIKey, h}, nil
}

// APIError preserves the protocol status and code. Server messages and bodies
// are deliberately omitted: servers may echo credentials or payment data.
type APIError struct {
	HTTPStatus int
	Code       int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("merchantapi: HTTP %d, code %d", e.HTTPStatus, e.Code)
}
func (e *APIError) IdempotencyConflict() bool { return e.Code == 40904 }

// TransportError means acceptance is unknown. Retry creation only with the same
// idempotency key and identical content. Error text never includes request URLs.
type TransportError struct{ cause error }

func (e *TransportError) Error() string {
	return "merchantapi: transport failed; order acceptance unknown"
}
func (e *TransportError) Is(target error) bool { return errors.Is(e.cause, target) }

type CreateOrderRequest struct {
	OrderType  string          `json:"orderType"`
	Token      json.RawMessage `json:"token"`
	Country    string          `json:"country,omitempty"`
	CardNumber string          `json:"cardNumber,omitempty"`
	ExpMonth   int             `json:"expMonth,omitempty"`
	ExpYear    int             `json:"expYear,omitempty"`
	CVV        string          `json:"cvv,omitempty"`
	PlanType   string          `json:"planType,omitempty"`
	CardKey    string          `json:"cardKey,omitempty"`
}

func (CreateOrderRequest) String() string     { return "merchantapi.CreateOrderRequest{redacted}" }
func (r CreateOrderRequest) GoString() string { return r.String() }

type Status string

const (
	StatusPending             Status = "pending"
	StatusProcessing          Status = "processing"
	StatusPendingVerification Status = "pending_verification"
	StatusSuccess             Status = "success"
	StatusFailed              Status = "failed"
)

type Order struct {
	OrderNo                        string  `json:"order_no"`
	OrderType                      string  `json:"order_type"`
	PlanType                       string  `json:"plan_type"`
	Country                        string  `json:"country"`
	Status                         Status  `json:"status"`
	PaymentAmount                  *string `json:"payment_amount"`
	PaymentCurrency                *string `json:"payment_currency"`
	PaymentConfirmed               bool    `json:"payment_confirmed"`
	SubscriptionVerificationState  *string `json:"subscription_verification_state"`
	SubscriptionVerificationReason *string `json:"subscription_verification_reason"`
	FailureReason                  *string `json:"failure_reason"`
	IsSubscriptionCancelled        int     `json:"is_subscription_cancelled"`
	RetryBatchNo                   string  `json:"retry_batch_no"`
	RetryAttempt                   int     `json:"retry_attempt"`
	FinishedAt                     *string `json:"finished_at"`
	CreatedAt                      string  `json:"created_at"`
	UpdatedAt                      string  `json:"updated_at"`
}

func (o Order) Terminal() bool { return o.Status == StatusSuccess || o.Status == StatusFailed }
func (o Order) NeedsAttention() bool {
	return o.Status == StatusPendingVerification && o.SubscriptionVerificationState != nil && *o.SubscriptionVerificationState == "needs_attention"
}
func (o Order) ShouldPoll() bool {
	return o.Status == StatusPending || o.Status == StatusProcessing || (o.Status == StatusPendingVerification && !o.NeedsAttention())
}

// CreateOrder requires a stable, caller-persisted key even though the upstream
// permits omission. It never retries, generates keys, or treats acceptance as success.
func (c *Client) CreateOrder(ctx context.Context, key string, in CreateOrderRequest) (*Order, error) {
	if len(key) < 1 || len(key) > 128 || strings.ContainsAny(key, "\r\n") {
		return nil, errors.New("merchantapi: idempotency key must contain 1-128 characters without CR/LF")
	}
	var token map[string]json.RawMessage
	if json.Unmarshal(in.Token, &token) != nil || len(token) == 0 {
		return nil, errors.New("merchantapi: token must be a nonempty JSON object")
	}
	if in.OrderType != "direct" && in.OrderType != "card_key" {
		return nil, errors.New("merchantapi: invalid order type")
	}
	if in.OrderType == "card_key" && (len(in.CardKey) < 1 || len(in.CardKey) > 128) {
		return nil, errors.New("merchantapi: invalid card key")
	}
	if in.OrderType == "direct" && (len(in.CardNumber) < 12 || len(in.CardNumber) > 19 || !digits(in.CardNumber) || in.ExpMonth < 1 || in.ExpMonth > 12 || in.ExpYear < 2000 || in.ExpYear > 2099 || len(in.CVV) < 3 || len(in.CVV) > 4 || !digits(in.CVV) || in.PlanType == "") {
		return nil, errors.New("merchantapi: invalid direct card fields")
	}
	var out Order
	if err := c.post(ctx, "/third-party/orders/direct", key, in, &out); err != nil {
		return nil, err
	}
	if out.OrderNo == "" {
		return nil, errors.New("merchantapi: response missing order_no; acceptance unknown")
	}
	return &out, nil
}
func digits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}
func (c *Client) QueryOrder(ctx context.Context, orderNo string) (*Order, error) {
	if strings.TrimSpace(orderNo) == "" {
		return nil, errors.New("merchantapi: order number required")
	}
	var out Order
	if err := c.post(ctx, "/third-party/orders/query", "", map[string]string{"order_no": orderNo}, &out); err != nil {
		return nil, err
	}
	if out.OrderNo == "" {
		return nil, errors.New("merchantapi: response missing order_no")
	}
	if out.OrderNo != orderNo {
		return nil, errors.New("merchantapi: response order_no does not match request")
	}
	return &out, nil
}
func (c *Client) QueryOrders(ctx context.Context, orderNos []string) ([]Order, error) {
	if len(orderNos) < 1 || len(orderNos) > 100 {
		return nil, errors.New("merchantapi: batch requires 1-100 order numbers")
	}
	for _, n := range orderNos {
		if strings.TrimSpace(n) == "" {
			return nil, errors.New("merchantapi: empty order number")
		}
	}
	var out []Order
	if err := c.post(ctx, "/third-party/orders/query", "", map[string][]string{"order_no": orderNos}, &out); err != nil {
		return nil, err
	}
	requested := make(map[string]struct{}, len(orderNos))
	for _, n := range orderNos {
		requested[n] = struct{}{}
	}
	for _, order := range out {
		if _, ok := requested[order.OrderNo]; !ok {
			return nil, errors.New("merchantapi: response contains an unrequested order_no")
		}
	}
	return out, nil
}
func (c *Client) post(ctx context.Context, path, key string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return errors.New("merchantapi: invalid request JSON")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return errors.New("merchantapi: invalid request")
	}
	req.Header.Set("X-API-Key", c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return &TransportError{err}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return errors.New("merchantapi: response read failed; acceptance unknown")
	}
	if len(b) > maxResponseBytes {
		return errors.New("merchantapi: response too large; acceptance unknown")
	}
	var env struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	decodeErr := json.Unmarshal(b, &env)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		code := 0
		if env.Code != nil {
			code = *env.Code
		}
		return &APIError{resp.StatusCode, code}
	}
	if decodeErr != nil || env.Code == nil {
		return errors.New("merchantapi: invalid response envelope; acceptance unknown")
	}
	if *env.Code != 0 {
		return &APIError{resp.StatusCode, *env.Code}
	}
	if len(env.Data) == 0 || string(env.Data) == "null" || json.Unmarshal(env.Data, out) != nil {
		return errors.New("merchantapi: invalid response data; acceptance unknown")
	}
	return nil
}
