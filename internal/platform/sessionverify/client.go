// Package sessionverify calls the operator-configured ChatGPT session
// verification gateway before a recharge order is accepted.
package sessionverify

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

const maxResponseBytes = 64 << 10

var ErrInvalid = errors.New("session verification failed")

type Request struct {
	Session json.RawMessage `json:"session"`
	SKU     string          `json:"sku"`
}

type Response struct {
	OK    bool   `json:"ok"`
	Email string `json:"email"`
	Plan  string `json:"plan"`
	Error string `json:"error"`
}

type Client struct {
	baseURL string
	http    *http.Client
}

func NewClient(rawURL string, hc *http.Client) (*Client, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("sessionverify: invalid verify URL")
	}
	h := &http.Client{Timeout: 20 * time.Second}
	if hc != nil {
		*h = *hc
		if h.Timeout == 0 {
			h.Timeout = 20 * time.Second
		}
	}
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{strings.TrimRight(rawURL, "/"), h}, nil
}

func (c *Client) Verify(ctx context.Context, session json.RawMessage, sku string) (*Response, error) {
	body, err := json.Marshal(Request{Session: session, SKU: sku})
	if err != nil {
		return nil, ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL, bytes.NewReader(body))
	if err != nil {
		return nil, ErrInvalid
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sessionverify: transport: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || len(b) > maxResponseBytes {
		return nil, ErrInvalid
	}
	if resp.StatusCode != http.StatusOK {
		return nil, ErrInvalid
	}
	var out Response
	if json.Unmarshal(b, &out) != nil {
		return nil, ErrInvalid
	}
	return &out, nil
}
