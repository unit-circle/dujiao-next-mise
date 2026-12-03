package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	siteconnectiondomain "github.com/dujiao-next/internal/modules/siteconnection/domain"
	"github.com/shopspring/decimal"
)

// SupplierRefs keeps the deployed numeric IDs stable across imports and releases.
// Its implementation belongs to the site-connection persistence adapter.
type SupplierRefs interface {
	EnsureSupplierRef(connectionID uint, kind, key, value string) (uint, string, error)
	SupplierRefByID(connectionID uint, kind string, id uint) (string, error)
	SupplierRefByKey(connectionID uint, kind, key string) (string, error)
}

type MisebakoAdapter struct {
	connection  uint
	base        string
	token       string
	refs        SupplierRefs
	client      *http.Client
	images      *DujiaoNextAdapter
	costCNYRate decimal.Decimal
}

func NewMisebakoAdapter(conn *siteconnectiondomain.Connection, uploadsDir string, refs SupplierRefs) (*MisebakoAdapter, error) {
	if conn == nil || conn.ID == 0 || refs == nil {
		return nil, errors.New("Misebako connection and reference store are required")
	}
	u, err := url.Parse(strings.TrimRight(conn.BaseURL, "/"))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return nil, errors.New("Misebako requires an HTTPS origin")
	}
	if strings.TrimSpace(conn.ApiSecret) == "" {
		return nil, errors.New("Misebako API token is required")
	}
	return &MisebakoAdapter{connection: conn.ID, base: u.String(), token: conn.ApiSecret, refs: refs, costCNYRate: conn.MiseCNYRate,
		client: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		images: NewDujiaoNextAdapter(conn, uploadsDir)}, nil
}

type miseError struct {
	Status int
	Code   string
}

func (e *miseError) Error() string { return fmt.Sprintf("Misebako HTTP %d (%s)", e.Status, e.Code) }

var miseErrorCode = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,100}$`)

// request never logs bodies or authorization, and never retries a mutation itself.
// Procurement retries use a persisted quote and the same upstream idempotency key.
func (m *MisebakoAdapter) request(ctx context.Context, method, path, idempotency string, input, output any) error {
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, m.base+"/api/v1"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+m.token)
	req.Header.Set("Accept", "application/json")
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idempotency != "" {
		req.Header.Set("Idempotency-Key", idempotency)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return fmt.Errorf("Misebako request: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024+1))
	if err != nil {
		return err
	}
	if len(data) > 8*1024*1024 {
		return errors.New("Misebako response exceeds size limit")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var problem struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(data, &problem)
		if !miseErrorCode.MatchString(problem.Code) {
			problem.Code = "upstream_error"
		}
		return &miseError{Status: resp.StatusCode, Code: problem.Code}
	}
	if output == nil {
		return nil
	}
	if err := json.Unmarshal(data, output); err != nil {
		return errors.New("Misebako returned invalid JSON")
	}
	return nil
}

func miseAmount(value, currency string) (string, error) {
	if value == "" || strings.Trim(value, "0123456789") != "" {
		return "", errors.New("invalid Misebako minor-unit amount")
	}
	digits := int32(2)
	switch currency {
	case "CNY", "USD", "HKD", "EUR", "GBP", "CAD", "AUD", "SGD":
	case "JPY":
		digits = 0
	default:
		return "", fmt.Errorf("unsupported Misebako currency: %s", currency)
	}
	d, err := decimal.NewFromString(value)
	if err != nil {
		return "", errors.New("invalid Misebako amount")
	}
	return d.Shift(-digits).StringFixed(digits), nil
}

func (m *MisebakoAdapter) Ping(ctx context.Context) (*PingResult, error) {
	var wallet struct {
		Currency  string `json:"currency"`
		Available string `json:"available"`
	}
	if err := m.request(ctx, http.MethodGet, "/wallet", "", nil, &wallet); err != nil {
		return nil, err
	}
	amount, err := miseAmount(wallet.Available, wallet.Currency)
	if err != nil {
		return nil, err
	}
	return &PingResult{SiteName: "Misebako", ProtocolVersion: "misebako-v1", Currency: wallet.Currency, Balance: amount}, nil
}

func (m *MisebakoAdapter) DownloadImage(ctx context.Context, imageURL string) (string, error) {
	return m.images.DownloadImage(ctx, imageURL)
}

func (m *MisebakoAdapter) reference(kind, key string) (uint, error) {
	id, _, err := m.refs.EnsureSupplierRef(m.connection, kind, key, key)
	return id, err
}
