package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
)

type Binance struct {
	client *http.Client
	keys   Credentials
}

var errBN = errors.New("bn_read")

func NewBinance(client *http.Client, keys Credentials) *Binance {
	c := *client
	if c.Transport == nil {
		if _, ok := http.DefaultTransport.(*http.Transport); ok {
			c.Transport = exchangeTransport
		}
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Binance{&c, keys}
}
func (b *Binance) Account() string {
	sum := sha256.Sum256([]byte(b.keys.Key))
	return "bn:" + hex.EncodeToString(sum[:30])
}

// Never propagate raw responses or URLs (signed query strings) to the UI or logs.
func (b *Binance) call(ctx context.Context, path string, v url.Values, out any) error {
	if b.keys.Key == "" || b.keys.Secret == "" {
		return errBN
	}
	if v == nil {
		v = url.Values{}
	}
	v.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	v.Set("recvWindow", "5000")
	q := v.Encode()
	mac := hmac.New(sha256.New, []byte(b.keys.Secret))
	mac.Write([]byte(q))
	q += "&signature=" + hex.EncodeToString(mac.Sum(nil))
	method, endpoint := "GET", "https://api.binance.com/sapi/v1/"+path
	var body io.Reader
	if path == "capital/withdraw/apply" {
		method = "POST"
		body = strings.NewReader(q)
	} else {
		endpoint += "?" + q
	}
	req, e := http.NewRequestWithContext(ctx, method, endpoint, body)
	if e != nil {
		return errBN
	}
	req.Header.Set("X-MBX-APIKEY", b.keys.Key)
	if method == "POST" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, e := b.client.Do(req)
	if e != nil {
		return errBN
	}
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if e == nil && method == "POST" && (res.StatusCode == 400 || res.StatusCode == 401) {
		var failure struct{ Code int }
		if json.Unmarshal(raw, &failure) == nil {
			switch failure.Code {
			case -1021, -1022, -2015, -4019, -4021, -4022, -4023, -4024, -4025, -4026, -4028:
				return &d.BinanceRejection{Code: failure.Code}
			}
		}
	}
	if e != nil || res.StatusCode != 200 || string(raw) == "null" || json.Unmarshal(raw, out) != nil {
		return errBN
	}
	return nil
}
func (b *Binance) Access(ctx context.Context) (bool, error) {
	var p struct{ IPRestrict, EnableReading, EnableWithdrawals bool }
	if b.call(ctx, "account/apiRestrictions", nil, &p) != nil || !p.EnableReading {
		return false, errBN
	}
	return p.IPRestrict && p.EnableWithdrawals, nil
}
func (b *Binance) Allowed(ctx context.Context, dest d.EVMBinding) error {
	enabled, e := b.Access(ctx)
	if e != nil {
		return e
	}
	if !enabled {
		return errors.New("bn_permission")
	}
	var travel struct{ QuestionnaireCountryCode string }
	if b.call(ctx, "localentity/questionnaire-requirements", nil, &travel) != nil {
		return errBN
	}
	if travel.QuestionnaireCountryCode != "NIL" {
		return errors.New("bn_travel")
	}
	var list []struct {
		Coin, Network, Address, AddressTag string
		WhiteStatus                        bool
	}
	if b.call(ctx, "capital/withdraw/address/list", nil, &list) != nil {
		return errBN
	}
	for _, a := range list {
		if a.WhiteStatus && a.AddressTag == "" && a.Coin == dest.Asset && a.Network == dest.Chain && strings.EqualFold(a.Address, dest.Address) {
			return nil
		}
	}
	return errors.New("bn_whitelist")
}
func binanceEVM(chain string) bool {
	switch chain {
	case "ETH", "ARBITRUM", "OP", "OPTIMISM", "MATIC", "POLYGON", "AVAXC", "BSC", "BASE", "PLASMA", "ZKSYNCERA", "LINEA", "SCROLL", "MANTLE", "OPBNB", "SONIC", "CELO", "XPL":
		return true
	}
	return false
}
func (b *Binance) Networks(ctx context.Context, asset string) ([]d.BinanceNetwork, string, error) {
	if !assetSymbol.MatchString(asset) {
		return nil, "", errBN
	}
	var coins []struct {
		Coin, Free        string
		WithdrawAllEnable bool
		NetworkList       []struct {
			Network, Coin, WithdrawIntegerMultiple, WithdrawFee, WithdrawMin, WithdrawMax, ContractAddress string
			WithdrawEnable                                                                                 bool
			WithdrawTag                                                                                    *bool
		}
	}
	if b.call(ctx, "capital/config/getall", nil, &coins) != nil {
		return nil, "", errBN
	}
	for _, c := range coins {
		if c.Coin != asset {
			continue
		}
		bal, ok := termNumber(c.Free)
		if !ok {
			return nil, "", errBN
		}
		out := []d.BinanceNetwork{}
		seen := map[string]bool{}
		for _, n := range c.NetworkList {
			if !c.WithdrawAllEnable || n.Coin != asset || !n.WithdrawEnable || n.WithdrawTag == nil || *n.WithdrawTag || !binanceEVM(n.Network) {
				continue
			}
			if seen[n.Network] {
				return nil, "", errBN
			}
			seen[n.Network] = true
			ct := strings.ToLower(n.ContractAddress)
			if ct != "" && (!d.PolygonAddressPattern.MatchString(ct) || ct == "0x0000000000000000000000000000000000000000") || ct == "" && (asset == "USDT" || asset == "USDC") {
				continue
			}
			min, o1 := termNumber(n.WithdrawMin)
			max, o2 := termNumber(n.WithdrawMax)
			step, o3 := termNumber(n.WithdrawIntegerMultiple)
			fee, o4 := termNumber(n.WithdrawFee)
			if !o1 || !o2 || !o3 || !o4 || max.LessThan(min) || !max.IsPositive() {
				continue
			}
			out = append(out, d.BinanceNetwork{Chain: n.Network, Contract: ct, Minimum: min.String(), Maximum: max.String(), Step: step.String(), Fee: fee.String()})
		}
		return out, bal.String(), nil
	}
	return nil, "", errors.New("evm_network")
}
func (b *Binance) Submit(ctx context.Context, row d.BinanceOrder) (string, error) {
	if row.State != "submitting" || row.Account != b.Account() || !binanceEVM(row.Chain) || !d.PolygonRecipient(row.Address) || row.ID == "" {
		return "", errBN
	}
	var data struct{ ID string }
	if err := b.call(ctx, "capital/withdraw/apply", url.Values{"coin": {row.Asset}, "network": {row.Chain}, "address": {row.Address}, "amount": {row.Amount}, "walletType": {"0"}, "withdrawOrderId": {row.ID}}, &data); err != nil {
		return "", err
	}
	if data.ID == "" {
		return "", errors.New("bn_unknown")
	}
	return data.ID, nil
}
func (b *Binance) Lookup(ctx context.Context, row d.BinanceOrder) (d.BinanceOrder, error) {
	var list []struct {
		ID, WithdrawOrderID, Address, Network, Coin, TxID, Amount, TransactionFee string
		Status                                                                    int
	}
	start := row.CreatedAt.Add(-time.Minute)
	end := start.Add(6 * 24 * time.Hour)
	if end.After(time.Now()) {
		end = time.Now()
	}
	if row.Account != b.Account() || b.call(ctx, "capital/withdraw/history", url.Values{"withdrawOrderId": {row.ID}, "startTime": {strconv.FormatInt(start.UnixMilli(), 10)}, "endTime": {strconv.FormatInt(end.UnixMilli(), 10)}}, &list) != nil {
		return row, errBN
	}
	if len(list) == 0 {
		return row, errors.New("bn_unknown")
	}
	if len(list) != 1 {
		return row, errBN
	}
	r := list[0]
	if r.ID == "" || r.WithdrawOrderID != row.ID || row.RemoteID != "" && row.RemoteID != r.ID || r.Coin != row.Asset || r.Network != row.Chain || !strings.EqualFold(row.Address, r.Address) {
		return row, errBN
	}
	row.RemoteID = r.ID
	switch r.Status {
	case 3:
		row.State = "rejected"
		row.Slot = nil
	case 6:
		amount, ok := termNumber(r.Amount)
		fee, ok2 := termNumber(r.TransactionFee)
		if !ok || !ok2 || !amount.IsPositive() || amount.String() != row.Amount && amount.Add(fee).String() != row.Amount {
			return row, errBN
		}
		row.State = "completed"
		row.TxID = r.TxID
		row.Net = amount.String()
		row.ActualFee = fee.String()
		row.Slot = nil
	default:
		row.State = "sent"
	}
	return row, nil
}
