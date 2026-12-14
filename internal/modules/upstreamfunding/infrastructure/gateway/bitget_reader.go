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
	"regexp"
	"strconv"
	"strings"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
)

const (
	bitgetAPI         = "https://bopenapi.bgwapi.io"
	bitgetDetailsPath = "/bgw-pro/chain/public/getDetail"
)

var txHashPattern = regexp.MustCompile("^0x[0-9a-fA-F]{64}$")
var bitgetCodePattern = regexp.MustCompile("^-?[0-9]{1,12}$")

type BitgetCredentials struct {
	Key    string `json:"key"`
	Secret string `json:"secret"`
}

type BitgetReader struct {
	http *http.Client
	keys BitgetCredentials
}

func NewBitgetReader(client *http.Client, keys BitgetCredentials) *BitgetReader {
	transport := *client
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &BitgetReader{http: &transport, keys: keys}
}

// The optional provider code is numeric. Raw provider errors may contain request metadata.
type BitgetReadError struct {
	Service string
	Status  int
	Code    string
}

func (e *BitgetReadError) Error() string { return e.Service + " lookup failed" }

func (r *BitgetReader) read(req *http.Request, service string) ([]byte, error) {
	resp, err := r.http.Do(req)
	if err != nil {
		return nil, &BitgetReadError{Service: service}
	}
	defer resp.Body.Close()
	const limit = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &BitgetReadError{Service: service, Status: resp.StatusCode}
	}
	return raw, nil
}

func bitgetSignature(path, body, key, timestamp, secret string) string {
	// Go encodes map string keys in lexical order, as required by the Wallet API.
	content, _ := json.Marshal(map[string]string{"apiPath": path, "body": body, "x-api-key": key, "x-api-timestamp": timestamp})
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(content)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (r *BitgetReader) detailStatus(ctx context.Context, hash string) (int, error) {
	if r.keys.Key == "" || r.keys.Secret == "" {
		return 0, errors.New("bitget_credentials")
	}
	body, _ := json.Marshal(map[string]string{"chain": "matic", "txid": hash})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, bitgetAPI+bitgetDetailsPath, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", r.keys.Key)
	req.Header.Set("x-api-timestamp", ts)
	req.Header.Set("x-api-signature", bitgetSignature(bitgetDetailsPath, string(body), r.keys.Key, ts, r.keys.Secret))
	raw, err := r.read(req, "bitget")
	if err != nil {
		return 0, err
	}
	var envelope struct {
		Code json.RawMessage
		Data json.RawMessage
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return 0, &BitgetReadError{Service: "bitget"}
	}
	if len(envelope.Code) > 0 {
		code := strings.Trim(string(envelope.Code), "\"")
		if code != "0" {
			if !bitgetCodePattern.MatchString(code) {
				code = ""
			}
			return 0, &BitgetReadError{Service: "bitget", Code: code}
		}
		if len(envelope.Data) > 0 {
			raw = envelope.Data
		}
	}
	var detail struct {
		TxID     string
		Status   *int
		ErrorMsg string
	}
	if json.Unmarshal(raw, &detail) != nil || detail.Status == nil || detail.ErrorMsg != "" || !strings.EqualFold(detail.TxID, hash) || *detail.Status < 0 || *detail.Status > 2 {
		return 0, &BitgetReadError{Service: "bitget"}
	}
	return *detail.Status, nil
}

func (r *BitgetReader) PolygonTransaction(ctx context.Context, hash, address string) (*d.WalletTransaction, error) {
	if !txHashPattern.MatchString(hash) || !d.PolygonRecipient(address) {
		return nil, errors.New("invalid transaction reference")
	}
	status, err := r.detailStatus(ctx, hash)
	if err != nil || status == 0 {
		return nil, err
	}
	// Wallet's human-readable transfer value has no documented Polygon scale.
	// Match the token's exact six-decimal ERC-20 log value on the finalized chain.
	tx, err := r.polygonReceipt(ctx, hash, address)
	if err != nil || tx == nil {
		return nil, err
	}
	if (status == 1) != (tx.Status == "success") {
		return nil, &BitgetReadError{Service: "bitget"}
	}
	return tx, nil
}
