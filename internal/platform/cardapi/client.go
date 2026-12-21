// Package cardapi implements the external card API. It never logs, retries,
// persists card secrets, or interprets HTTP 202 as completed funding.
package cardapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const DefaultBaseURL = "https://card.anysh.cc/api/v1/external"
const maxResponseBytes = 4 << 20

type Config struct {
	BaseURL, APIKey, Secret string
	HTTPClient              *http.Client
}
type Client struct {
	base           *url.URL
	apiKey, secret string
	http           *http.Client
	now            func() time.Time
	nonce          func() (string, error)
}

func NewClient(cfg Config) (*Client, error) {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, errors.New("cardapi: invalid base URL")
	}
	if strings.TrimSpace(cfg.APIKey) == "" || strings.ContainsAny(cfg.APIKey, "\r\n") || cfg.Secret == "" {
		return nil, errors.New("cardapi: API key and secret required")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	h := &http.Client{Timeout: 30 * time.Second}
	if cfg.HTTPClient != nil {
		*h = *cfg.HTTPClient
		if h.Timeout == 0 {
			h.Timeout = 30 * time.Second
		}
	}
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{u, cfg.APIKey, cfg.Secret, h, time.Now, randomNonce}, nil
}
func randomNonce() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", errors.New("cardapi: nonce generation failed")
	}
	return hex.EncodeToString(b), nil
}

// Sign uses exactly the escaped request path, key-and-value sorted query, and
// bytes sent on the wire. There is no trailing newline in the canonical input.
func Sign(secret, method string, u *url.URL, timestamp, nonce string, body []byte) string {
	q := u.Query()
	for k := range q {
		sort.Strings(q[k])
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	digest := sha256.Sum256(body)
	canonical := strings.Join([]string{strings.ToUpper(method), path, timestamp, nonce, hex.EncodeToString(digest[:])}, "\n")
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(canonical))
	return hex.EncodeToString(mac.Sum(nil))
}

type APIError struct {
	HTTPStatus int
	Code       string
	RequestID  string
}

func (e *APIError) Error() string { return fmt.Sprintf("cardapi: HTTP %d", e.HTTPStatus) }

type TransportError struct{ cause error }

func (e *TransportError) Error() string {
	return "cardapi: transport failed; operation acceptance unknown"
}
func (e *TransportError) Is(target error) bool { return errors.Is(e.cause, target) }

type Wallet struct {
	Currency string `json:"currency"`
	Balance  string `json:"balance"`
}
type Product struct {
	ID                    string   `json:"id"`
	BinCode               string   `json:"bin_code"`
	DisplayName           string   `json:"display_name"`
	Remark                string   `json:"remark"`
	CardOrg               string   `json:"card_org"`
	CardType              string   `json:"card_type"`
	Currency              string   `json:"currency"`
	IssuingCountry        *string  `json:"issuing_country"`
	SupportedCountries    []string `json:"supported_countries"`
	MaxOpenCardCount      int      `json:"max_open_card_count"`
	MinimumOpenAmount     string   `json:"minimum_open_amount"`
	MinimumRechargeAmount string   `json:"minimum_recharge_amount"`
	Available             bool     `json:"available"`
}
type Products struct {
	Items []Product `json:"items"`
}
type Card struct {
	ID                   string          `json:"id"`
	CardID               string          `json:"card_id"`
	CardNoMask           string          `json:"card_no_mask"`
	CardNumber           string          `json:"card_number"`
	ExpiryDate           string          `json:"expiry_date"`
	CVV                  string          `json:"cvv"`
	Last4                string          `json:"last4"`
	Status               string          `json:"status"`
	Balance              string          `json:"balance"`
	Currency             string          `json:"currency"`
	Remark               string          `json:"remark"`
	CreatedAt            string          `json:"created_at"`
	InitialFundingStatus string          `json:"initial_funding_status"`
	Actions              map[string]bool `json:"actions"`
	HolderProfile        HolderProfile   `json:"holder_profile"`
	Product              *CardProduct    `json:"product"`
}
type HolderProfile struct {
	Name     string `json:"name"`
	Country  string `json:"country"`
	State    string `json:"state"`
	City     string `json:"city"`
	Address  string `json:"address"`
	PostCode string `json:"post_code"`
}
type CardProduct struct {
	Name           string `json:"name"`
	BinCode        string `json:"bin_code"`
	CardOrg        string `json:"card_org"`
	CardType       string `json:"card_type"`
	Currency       string `json:"currency"`
	IssuingCountry string `json:"issuing_country"`
}

func (Card) String() string     { return "cardapi.Card{redacted}" }
func (c Card) GoString() string { return c.String() }

type Cards struct {
	Items    []Card `json:"items"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
	Total    int    `json:"total"`
}

func (Cards) String() string     { return "cardapi.Cards{redacted}" }
func (c Cards) GoString() string { return c.String() }

type CardDetail struct {
	Card         Card              `json:"card"`
	Operations   []Operation       `json:"operations"`
	Transactions []json.RawMessage `json:"transactions"`
}

func (CardDetail) String() string     { return "cardapi.CardDetail{redacted}" }
func (c CardDetail) GoString() string { return c.String() }

type IssueCardsRequest struct {
	RequestNo     string `json:"request_no"`
	ProductID     string `json:"product_id"`
	CardCount     int    `json:"card_count,omitempty"`
	InitialAmount string `json:"initial_amount"`
	Remark        string `json:"remark,omitempty"`
}
type RechargeRequest struct {
	RequestNo string `json:"request_no"`
	Amount    string `json:"amount"`
}
type Pricing struct {
	Principal       string `json:"principal"`
	RechargeFee     string `json:"recharge_fee"`
	TotalFee        string `json:"total_fee"`
	TotalDebit      string `json:"total_debit"`
	ReserveRequired string `json:"reserve_required"`
}
type Submission struct {
	Mode        string `json:"mode"`
	TotalCount  int    `json:"total_count"`
	QueuedCount int    `json:"queued_count"`
}
type InitialFunding struct {
	Status        string `json:"status"`
	PendingCount  int    `json:"pending_count"`
	FailedCount   int    `json:"failed_count"`
	PendingAmount string `json:"pending_amount"`
}
type AcceptedOperation struct {
	OperationID    string          `json:"operation_id"`
	OperationIDs   []string        `json:"operation_ids"`
	Status         OperationStatus `json:"status"`
	CardIDs        []string        `json:"card_ids"`
	Submission     *Submission     `json:"submission"`
	InitialFunding *InitialFunding `json:"initial_funding"`
	Pricing        *Pricing        `json:"pricing"`
}
type OperationStatus string

const (
	StatusCreated        OperationStatus = "CREATED"
	StatusPending        OperationStatus = "PENDING"
	StatusSuccess        OperationStatus = "SUCCESS"
	StatusPartialSuccess OperationStatus = "PARTIAL_SUCCESS"
	StatusFailed         OperationStatus = "FAILED"
	StatusRefunded       OperationStatus = "REFUNDED"
)

func (s OperationStatus) Terminal() bool {
	return s == StatusSuccess || s == StatusPartialSuccess || s == StatusFailed || s == StatusRefunded
}

type Operation struct {
	ID            string          `json:"id"`
	RequestNo     string          `json:"request_no"`
	OperationType string          `json:"operation_type"`
	Status        OperationStatus `json:"status"`
	CardID        *string         `json:"card_id"`
	Amount        string          `json:"amount"`
	FeeAmount     string          `json:"fee_amount"`
	ErrorCode     *string         `json:"error_code"`
	CreatedAt     string          `json:"created_at"`
	UpdatedAt     string          `json:"updated_at"`
}

func (c *Client) GetWallet(ctx context.Context) (*Wallet, error) {
	var out Wallet
	err := c.do(ctx, "GET", "/wallet", nil, "", nil, &out, 200)
	if err != nil {
		return nil, err
	}
	return &out, nil
}
func (c *Client) ListProducts(ctx context.Context) (*Products, error) {
	var out Products
	err := c.do(ctx, "GET", "/products", nil, "", nil, &out, 200)
	if err != nil {
		return nil, err
	}
	return &out, nil
}
func (c *Client) ListCards(ctx context.Context, page, pageSize int) (*Cards, error) {
	if page < 1 || pageSize < 1 || pageSize > 100 {
		return nil, errors.New("cardapi: invalid pagination")
	}
	var out Cards
	err := c.do(ctx, "GET", "/cards", url.Values{"page": {strconv.Itoa(page)}, "page_size": {strconv.Itoa(pageSize)}}, "", nil, &out, 200)
	if err != nil {
		return nil, err
	}
	return &out, nil
}
func validID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, "/\\?#\r\n\x00")
}
func (c *Client) GetCard(ctx context.Context, id string) (*CardDetail, error) {
	if !validID(id) {
		return nil, errors.New("cardapi: invalid card ID")
	}
	var out CardDetail
	err := c.do(ctx, "GET", "/cards/"+id, nil, "", nil, &out, 200)
	if err != nil {
		return nil, err
	}
	if out.Card.CardID != id {
		return nil, errors.New("cardapi: response card ID does not match request")
	}
	return &out, nil
}

var decimalPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

func positiveAmount(s string) bool {
	return decimalPattern.MatchString(s) && strings.Trim(s, "0.") != ""
}

var requestPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)
var digitPattern = regexp.MustCompile(`[0-9]`)

func (c *Client) IssueCards(ctx context.Context, key string, in IssueCardsRequest) (*AcceptedOperation, error) {
	count := in.CardCount
	if count == 0 {
		count = 1
	}
	maxLen := 64
	if count > 1 {
		maxLen = 59
	}
	if count < 1 || count > 100 || len(in.RequestNo) < 8 || len(in.RequestNo) > maxLen || !requestPattern.MatchString(in.RequestNo) || (count == 1 && !digitPattern.MatchString(in.RequestNo)) || !validID(in.ProductID) || !positiveAmount(in.InitialAmount) || len([]rune(in.Remark)) > 255 {
		return nil, errors.New("cardapi: invalid issue fields")
	}
	var out AcceptedOperation
	if err := c.do(ctx, "POST", "/cards", nil, key, in, &out, 202); err != nil {
		return nil, err
	}
	if out.OperationID == "" {
		return nil, errors.New("cardapi: response missing operation_id; acceptance unknown")
	}
	return &out, nil
}
func (c *Client) RechargeCard(ctx context.Context, id, key string, in RechargeRequest) (*AcceptedOperation, error) {
	if !validID(id) || len(in.RequestNo) < 8 || len(in.RequestNo) > 120 || !positiveAmount(in.Amount) {
		return nil, errors.New("cardapi: invalid recharge fields")
	}
	var out AcceptedOperation
	if err := c.do(ctx, "POST", "/cards/"+id+"/recharge", nil, key, in, &out, 202); err != nil {
		return nil, err
	}
	if out.OperationID == "" {
		return nil, errors.New("cardapi: response missing operation_id; acceptance unknown")
	}
	return &out, nil
}
func (c *Client) GetOperation(ctx context.Context, id string) (*Operation, error) {
	if !validID(id) {
		return nil, errors.New("cardapi: invalid operation ID")
	}
	var out Operation
	err := c.do(ctx, "GET", "/operations/"+id, nil, "", nil, &out, 200)
	if err != nil {
		return nil, err
	}
	if out.ID == "" {
		return nil, errors.New("cardapi: response missing operation ID")
	}
	if out.ID != id {
		return nil, errors.New("cardapi: response operation ID does not match request")
	}
	return &out, nil
}
func (c *Client) do(ctx context.Context, method, path string, q url.Values, key string, in, out any, wantStatus int) error {
	if method == "POST" && (strings.TrimSpace(key) == "" || strings.ContainsAny(key, "\r\n")) {
		return errors.New("cardapi: stable idempotency key required")
	}
	var body []byte
	var err error
	if in != nil {
		body, err = json.Marshal(in)
		if err != nil {
			return errors.New("cardapi: invalid request JSON")
		}
	}
	u := *c.base
	u.Path += path
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return errors.New("cardapi: invalid request")
	}
	nonce, err := c.nonce()
	if err != nil {
		return errors.New("cardapi: nonce generation failed")
	}
	timestamp := strconv.FormatInt(c.now().Unix(), 10)
	req.Header.Set("X-API-Key", c.apiKey)
	req.Header.Set("X-API-Timestamp", timestamp)
	req.Header.Set("X-API-Nonce", nonce)
	req.Header.Set("X-API-Signature", Sign(c.secret, method, req.URL, timestamp, nonce, body))
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return &TransportError{err}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return errors.New("cardapi: response read failed; acceptance unknown")
	}
	if len(b) > maxResponseBytes {
		return errors.New("cardapi: response too large; acceptance unknown")
	}
	var envelope struct {
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
		RequestID string `json:"request_id"`
	}
	_ = json.Unmarshal(b, &envelope)
	if resp.StatusCode != wantStatus || envelope.Error != nil {
		e := &APIError{HTTPStatus: resp.StatusCode, RequestID: envelope.RequestID}
		if envelope.Error != nil {
			e.Code = envelope.Error.Code
		}
		return e
	}
	if len(b) == 0 || string(bytes.TrimSpace(b)) == "null" || json.Unmarshal(b, out) != nil {
		return errors.New("cardapi: invalid response JSON; acceptance unknown")
	}
	return nil
}
