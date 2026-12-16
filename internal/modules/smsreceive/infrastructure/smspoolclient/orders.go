package smspoolclient

import (
	"context"
	"encoding/json"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var _ contract.NumberProvider = (*Client)(nil)

func digits(s string) bool {
	if len(s) < 4 || len(s) > 20 {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
func (c *Client) Purchase(ctx context.Context, in contract.NumberPurchase) (*contract.NumberResult, error) {
	if c.key == "" || strings.ContainsAny(c.key, "\r\n") || in.CountryID <= 0 || (in.ServiceID == 0 && in.PoolID <= 0) || len(in.Key) != 36 {
		return nil, failure("invalid_request", 0)
	}
	if _, ok := amount(in.MaxPriceUSD, false); !ok {
		return nil, failure("invalid_request", 0)
	}
	data := url.Values{"service": {strconv.Itoa(OpenAIServiceID)}, "country": {strconv.Itoa(in.CountryID)}, "pool": {strconv.Itoa(in.PoolID)}, "max_price": {in.MaxPriceUSD}, "quantity": {"1"}, "response": {"v2"}, "activation_type": {"SMS"}, "pricing_option": {"0"}, "create_token": {"0"}}
	// Legacy quotes retain their exact pool. Dynamic quotes let SMSPool select
	// the route under the server-side price ceiling for the chosen strategy.
	if in.ServiceID != 0 || in.PricingMode != "" {
		if in.ServiceID <= 0 || (in.PricingMode != contract.HighestSuccess && in.PricingMode != contract.LowestPrice) {
			return nil, failure("invalid_request", 0)
		}
		data.Set("service", strconv.Itoa(in.ServiceID))
		data.Del("pool")
		if in.PricingMode == contract.HighestSuccess {
			data.Set("pricing_option", "1")
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/purchase/sms", strings.NewReader(data.Encode()))
	if err != nil {
		return nil, failure("invalid_request", 0)
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Idempotency-Key", in.Key)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, failure("transport_error", 0)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	if err != nil || len(body) > responseLimit {
		return nil, failure("invalid_response", resp.StatusCode)
	}
	var v struct {
		Success *int   `json:"success"`
		Type    string `json:"type"`
		Orders  []struct {
			Success    int         `json:"success"`
			ID         string      `json:"order_id"`
			Number     json.Number `json:"number"`
			CC         string      `json:"cc"`
			Phone      string      `json:"phonenumber"`
			Cost       string      `json:"cost"`
			Expiration int64       `json:"expiration"`
		} `json:"orders"`
		Failed []struct {
			Type string `json:"type"`
		} `json:"failed"`
	}
	if json.Unmarshal(body, &v) != nil {
		return nil, failure("invalid_response", resp.StatusCode)
	}
	if len(v.Orders) == 1 && resp.StatusCode == 200 {
		o := v.Orders[0]
		phone := string(o.Number)
		if phone == "" {
			phone = o.CC + o.Phone
		}
		cost, ok := amount(o.Cost, false)
		if o.Success != 1 || o.ID == "" || len(o.ID) > 128 || !digits(phone) || !ok || o.Expiration <= 0 {
			return nil, failure("invalid_response", 200)
		}
		return &contract.NumberResult{ID: o.ID, Phone: "+" + phone, CostUSD: cost, ExpiresAt: time.Unix(o.Expiration, 0)}, nil
	}
	if len(v.Orders) == 0 && v.Success != nil && *v.Success == 0 && (resp.StatusCode == 200 || resp.StatusCode == 400 || resp.StatusCode == 422) {
		typ := v.Type
		if len(v.Failed) == 1 {
			typ = v.Failed[0].Type
		}
		switch typ {
		case "OUT_OF_STOCK", "PRICE_NOT_FOUND", "BALANCE_ERROR", "INVALID_POOL":
			return nil, &contract.RejectedPurchase{Replay: resp.Header.Get("Idempotent-Replay") == "true"}
		}
	}
	return nil, failure("purchase_unconfirmed", resp.StatusCode)
}

func (c *Client) Check(ctx context.Context, id string) (*contract.NumberStatus, error) {
	var v struct {
		Status     int    `json:"status"`
		Expiration int64  `json:"expiration"`
		SMS        string `json:"sms"`
		FullSMS    string `json:"full_sms"`
	}
	if err := c.read(ctx, "/sms/check", url.Values{"orderid": {id}}, true, &v); err != nil {
		return nil, err
	}
	switch v.Status {
	case 1:
		vStatus := &contract.NumberStatus{Status: "waiting"}
		if v.Expiration > 0 {
			vStatus.ExpiresAt = time.Unix(v.Expiration, 0)
		}
		return vStatus, nil
	case 6:
		return &contract.NumberStatus{Status: "refunded"}, nil
	case 3:
		if v.SMS != "" && len(v.SMS) <= 256 && len(v.FullSMS) <= 8192 {
			return &contract.NumberStatus{Status: "received", SMSCode: v.SMS, FullSMS: v.FullSMS}, nil
		}
	}
	return nil, failure("invalid_response", 200)
}
func (c *Client) Cancel(ctx context.Context, id string) (string, error) {
	var v struct {
		Success int    `json:"success"`
		Action  string `json:"action"`
	}
	if err := c.read(ctx, "/sms/cancel", url.Values{"orderid": {id}}, true, &v); err != nil {
		return "", err
	}
	if v.Success != 1 {
		return "", failure("cancel_unconfirmed", 200)
	}
	if v.Action == "refunded" || v.Action == "archived" {
		return v.Action, nil
	}
	// Older responses only contain success/message. Verify the resulting state;
	// never infer a refund from a successful request or a free-form message.
	status, err := c.Check(ctx, id)
	if err != nil {
		return "", err
	}
	if status.Status == "refunded" {
		return "refunded", nil
	}
	if status.Status == "received" {
		return "archived", nil
	}
	return "", failure("cancel_unconfirmed", 200)
}
