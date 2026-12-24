package cardapi

import (
	"context"
	"errors"
	"regexp"
	"time"
)

// Account deposits are separate from card operations. Only CREDITED proves posting.
type DepositOrder struct {
	ID         string    `json:"id"`
	OrderNo    string    `json:"order_no"`
	Network    string    `json:"network"`
	Requested  string    `json:"requested_amount_usd"`
	Expected   *string   `json:"expected_amount_usdt"`
	Received   *string   `json:"received_amount_usdt"`
	Credited   *string   `json:"credited_amount_usd"`
	Fee        *string   `json:"fee_amount_usd"`
	Address    *string   `json:"receive_address"`
	TxID       *string   `json:"transaction_hash"`
	Status     string    `json:"status"`
	Expires    time.Time `json:"expires_at"`
	ServerTime time.Time `json:"server_time"`
}
type DepositConfig struct {
	Minimum  string   `json:"minimum_amount_usdt"`
	Presets  []string `json:"preset_amounts_usdt"`
	Networks []struct {
		Network string `json:"network"`
		Asset   string `json:"asset"`
	} `json:"networks"`
	Current *DepositOrder `json:"current_order"`
}
type DepositRequest struct {
	Amount  string `json:"amount_usd"`
	Network string `json:"network"`
}

var depositAmount = regexp.MustCompile(`^[0-9]{1,20}(\.[0-9]{1,2})?$`)

func (c *Client) DepositConfig(ctx context.Context) (*DepositConfig, error) {
	var out DepositConfig
	err := c.do(ctx, "GET", "/deposits/config", nil, "", nil, &out, 200)
	return &out, err
}
func (c *Client) CreateDeposit(ctx context.Context, key string, in DepositRequest) (*DepositOrder, error) {
	if len(key) < 8 || len(key) > 160 || !depositAmount.MatchString(in.Amount) || !positiveAmount(in.Amount) || (in.Network != "BEP20" && in.Network != "TRC20") {
		return nil, errors.New("cardapi: invalid deposit request")
	}
	var out DepositOrder
	err := c.do(ctx, "POST", "/deposits/orders", nil, key, in, &out, 201)
	return &out, err
}
func (c *Client) GetDeposit(ctx context.Context, id string) (*DepositOrder, error) {
	if !validID(id) {
		return nil, errors.New("cardapi: invalid deposit ID")
	}
	var out DepositOrder
	err := c.do(ctx, "GET", "/deposits/orders/"+id, nil, "", nil, &out, 200)
	if err == nil && out.ID != id {
		return nil, errors.New("cardapi: deposit ID mismatch")
	}
	return &out, err
}
func (c *Client) CancelDeposit(ctx context.Context, id, key string) (*DepositOrder, error) {
	if !validID(id) || len(key) < 8 || len(key) > 160 {
		return nil, errors.New("cardapi: invalid deposit cancellation")
	}
	var out DepositOrder
	err := c.do(ctx, "POST", "/deposits/orders/"+id+"/cancel", nil, key, nil, &out, 200)
	if err == nil && out.ID != id {
		return nil, errors.New("cardapi: deposit ID mismatch")
	}
	return &out, err
}
