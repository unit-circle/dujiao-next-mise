package anysh

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Anysh exposes an account balance, not a deposit address or transfer receipt.
type Wallet struct {
	Balance  string `json:"balance"`
	Currency string `json:"currency"`
}
type Credentials struct {
	Key    string `json:"key"`
	Secret string `json:"secret"`
}

var ErrRead = errors.New("anysh_read")
var anyshAmount = regexp.MustCompile(`^[0-9]{1,30}(\.[0-9]{1,24})?$`)
var anyshCurrency = regexp.MustCompile(`^[A-Z0-9]{2,12}$`)
var anyshToken = regexp.MustCompile(`^[!-~]{1,512}$`)

func (k Credentials) Wallet(ctx context.Context, client *http.Client) (Wallet, error) {
	const path = "/api/v1/external/wallet"
	if !anyshToken.MatchString(k.Key) || !anyshToken.MatchString(k.Secret) {
		return Wallet{}, ErrRead
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://card.anysh.cc"+path, nil)
	if err != nil {
		return Wallet{}, ErrRead
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := uuid.NewString()
	empty := sha256.Sum256(nil)
	mac := hmac.New(sha256.New, []byte(k.Secret))
	mac.Write([]byte(strings.Join([]string{req.Method, path, ts, nonce, hex.EncodeToString(empty[:])}, "\n")))
	req.Header.Set("X-API-Key", k.Key)
	req.Header.Set("X-API-Timestamp", ts)
	req.Header.Set("X-API-Nonce", nonce)
	req.Header.Set("X-API-Signature", hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("Accept", "application/json")
	transport := *client
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := transport.Do(req)
	if err != nil {
		return Wallet{}, ErrRead
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Wallet{}, ErrRead
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8193))
	var w Wallet
	if err != nil || len(raw) > 8192 || json.Unmarshal(raw, &w) != nil || !anyshAmount.MatchString(w.Balance) || !anyshCurrency.MatchString(w.Currency) {
		return Wallet{}, ErrRead
	}
	return w, nil
}
