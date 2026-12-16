package smspoolclient

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/dujiao-next/internal/modules/smsreceive/contract"
)

var _ contract.ResendProvider = (*Client)(nil)

func (c *Client) CheckResend(ctx context.Context, id string) (string, error) {
	var v struct {
		Success *int        `json:"success"`
		Cost    json.Number `json:"resendCost"`
	}
	if err := c.read(ctx, "/sms/check_resend", url.Values{"orderid": {id}}, true, &v); err != nil {
		return "", err
	}
	if v.Success != nil && *v.Success == 0 {
		return "", contract.ErrConflict
	}
	price, ok := amount(string(v.Cost), true)
	if !ok || v.Success == nil || *v.Success != 1 {
		return "", failure("invalid_response", 200)
	}
	return price, nil
}

func (c *Client) Resend(ctx context.Context, id string) (*contract.ResendResult, error) {
	var v struct {
		Success *int        `json:"success"`
		ID      string      `json:"order_id"`
		Cost    json.Number `json:"charge"`
		Legacy  *int        `json:"resend"`
	}
	if err := c.read(ctx, "/sms/resend", url.Values{"orderid": {id}}, true, &v); err != nil {
		return nil, err
	}
	if v.Success != nil && *v.Success == 0 {
		return nil, contract.ErrConflict
	}
	if v.Success == nil || *v.Success != 1 {
		return nil, failure("resend_unconfirmed", 200)
	}
	// Legacy acknowledgements reuse the source order and don't report a charge.
	if v.ID == "" && v.Legacy != nil {
		v.ID = id
	}
	if v.ID == "" || len(v.ID) > 128 || strings.ContainsAny(v.ID, " \r\n\t") {
		return nil, failure("resend_unconfirmed", 200)
	}
	result := &contract.ResendResult{ID: v.ID}
	if v.Cost != "" {
		charge, ok := amount(string(v.Cost), true)
		if !ok {
			return nil, failure("invalid_response", 200)
		}
		result.ChargeUSD = charge
	}
	return result, nil
}
