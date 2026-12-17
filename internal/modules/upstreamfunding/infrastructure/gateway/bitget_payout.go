package gateway

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
)

// Only the separately configured payout client can submit a withdrawal.
type PayoutClient struct{ *ExchangeReader }

func NewPayoutClient(client *http.Client, k Credentials) *PayoutClient {
	return &PayoutClient{NewExchangeReader(client, k)}
}

func (p *PayoutClient) PayoutRoutes(ctx context.Context, coin string) ([]d.ExchangeRoute, error) {
	rows, err := p.Routes(ctx, coin)
	if err != nil {
		return nil, err
	}
	out := make([]d.ExchangeRoute, len(rows))
	for i, r := range rows {
		out[i] = d.ExchangeRoute(r)
	}
	return out, nil
}

var payoutHash = regexp.MustCompile("^0x[a-fA-F0-9]{64}$")
var payoutID = regexp.MustCompile("^[A-Za-z0-9_-]{1,80}$")
var payoutCode = regexp.MustCompile("^[0-9]{5}$")
var payoutUnknown = errors.New("payout_unknown")

func (p *PayoutClient) Submit(ctx context.Context, o *d.BitgetPayout) error {
	if o.State != "submitting" || o.ID == "" || p.keys.Key == "" || p.keys.Secret == "" || p.keys.Passphrase == "" {
		return payoutUnknown
	}
	const path = "/api/v3/account/withdrawal"
	body, err := json.Marshal(map[string]string{"coin": o.Asset, "chain": o.Chain, "address": o.Address, "transferType": "on_chain", "size": o.Amount, "clientOid": o.ID, "accountType": "funding"})
	if err != nil {
		return payoutUnknown
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.bitget.com"+path, bytes.NewReader(body))
	if err != nil {
		return payoutUnknown
	}
	ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
	mac := hmac.New(sha256.New, []byte(p.keys.Secret))
	mac.Write([]byte(ts + "POST" + path))
	mac.Write(body)
	req.Header.Set("ACCESS-KEY", p.keys.Key)
	req.Header.Set("ACCESS-PASSPHRASE", p.keys.Passphrase)
	req.Header.Set("ACCESS-TIMESTAMP", ts)
	req.Header.Set("ACCESS-SIGN", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("locale", "en-US")
	res, err := p.client.Do(req)
	if err != nil {
		return payoutUnknown
	}
	defer res.Body.Close()
	var out struct {
		Code string
		Data struct{ OrderID, ClientOid string }
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	if err != nil || len(raw) > 65536 || json.Unmarshal(raw, &out) != nil || !payoutCode.MatchString(out.Code) || res.StatusCode >= 500 {
		return payoutUnknown
	}
	switch out.Code {
	case "00000":
		if res.StatusCode != 200 || out.Data.ClientOid != o.ID || !payoutID.MatchString(out.Data.OrderID) {
			return payoutUnknown
		}
		o.RemoteID = out.Data.OrderID
		o.State = "sent"
		return nil
	case "25620", "40003", "40006", "40008", "40009", "40017", "40034", "40042", "95011":
		if out.Data.OrderID != "" {
			return payoutUnknown
		}
		o.State = "rejected"
		o.Code = out.Code
		o.Slot = nil
		return nil
	default:
		o.Code = out.Code
		return payoutUnknown
	}
}

func (p *PayoutClient) records(ctx context.Context, id, coin string, start time.Time) ([]payoutRecord, error) {
	end := time.Now().UTC()
	if limit := start.Add(7 * 24 * time.Hour); end.After(limit) {
		end = limit
	}
	q := url.Values{"coin": {coin}, "startTime": {strconv.FormatInt(start.UnixMilli(), 10)}, "endTime": {strconv.FormatInt(end.UnixMilli(), 10)}, "limit": {"1"}}
	if id != "" {
		q.Set("clientOid", id)
	}
	var rows []payoutRecord
	if err := p.get(ctx, "/api/v3/account/withdrawal-records", q, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

type payoutRecord struct{ OrderID, ClientOid, RecordID, Coin, Type, Dest, Size, Chain, ToAddress, Fee, Status, Tag string }

func (p *PayoutClient) TestRead(ctx context.Context) error {
	if _, err := p.Balance(ctx, "USDT"); err != nil {
		return err
	}
	_, err := p.records(ctx, "", "USDT", time.Now().UTC().Add(-time.Hour))
	return err
}
func (p *PayoutClient) Lookup(ctx context.Context, o *d.BitgetPayout) error {
	rows, err := p.records(ctx, o.ID, o.Asset, o.CreatedAt.Add(-time.Minute))
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return payoutUnknown
	}
	v := rows[0]
	size, ok := termNumber(v.Size)
	if !ok || size.String() != o.Amount || v.ClientOid != o.ID || !payoutID.MatchString(v.OrderID) || o.RemoteID != "" && o.RemoteID != v.OrderID || v.Type != "withdraw" || v.Dest != "on_chain" || v.Tag != "" || !strings.EqualFold(v.Coin, o.Asset) || !strings.EqualFold(v.ToAddress, o.Address) || !strings.EqualFold(v.Chain, o.Chain) {
		return payoutUnknown
	}
	switch v.Status {
	case "pending":
		o.State = "sent"
	case "fail":
		o.State = "failed"
		o.Slot = nil
	case "success":
		fee, valid := termNumber(v.Fee)
		if !valid || !payoutHash.MatchString(v.RecordID) {
			return payoutUnknown
		}
		o.ActualFee = fee.String()
		o.TxID = v.RecordID
		o.State = "completed"
		o.Slot = nil
	default:
		return payoutUnknown
	}
	o.RemoteID = v.OrderID
	o.Code = ""
	return nil
}
