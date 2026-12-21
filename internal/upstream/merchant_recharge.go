package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/dujiao-next/internal/crypto"
	domain "github.com/dujiao-next/internal/modules/siteconnection/domain"
	"github.com/dujiao-next/internal/platform/cardapi"
	"github.com/dujiao-next/internal/platform/merchantapi"
	"github.com/dujiao-next/internal/platform/sessionverify"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/misequote"
	"github.com/dujiao-next/internal/shared/recharge"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"strings"
	"time"
)

type RechargeRefs interface {
	SupplierRefs
	CompareSupplierRef(uint, string, string, string, string) (bool, error)
	DeleteSupplierRef(uint, string, string) error
	CleanupRechargeCredentials(uint, time.Time) error
}

type MerchantRechargeAdapter struct {
	connection uint
	refs       RechargeRefs
	key        []byte
	config     recharge.Config
	merchant   *merchantapi.Client
	cards      *cardapi.Client
	verify     *sessionverify.Client
}
type RechargePreparation struct {
	Quote misequote.Quote `json:"quote"`
	Offer recharge.Offer  `json:"offer"`
}

func NewMerchantRechargeAdapter(c *domain.Connection, uploads string, refs SupplierRefs, key []byte) (*MerchantRechargeAdapter, error) {
	if c == nil || c.ID == 0 || len(key) != 32 {
		return nil, recharge.ErrConfig
	}
	r, ok := refs.(RechargeRefs)
	if !ok {
		return nil, errors.New("recharge persistence unavailable")
	}
	cfg, e := recharge.Parse(c.RechargeConfig)
	if e != nil {
		return nil, e
	}
	var secrets recharge.Secrets
	if json.Unmarshal([]byte(c.ApiSecret), &secrets) != nil {
		return nil, recharge.ErrConfig
	}
	if strings.TrimSpace(secrets.CardAPIKey) != "" {
		cfg.CardAPIKey = strings.TrimSpace(secrets.CardAPIKey)
	} else if strings.TrimSpace(cfg.CardAPIKey) == "" {
		return nil, recharge.ErrConfig
	}
	m, e := merchantapi.NewClient(merchantapi.Config{BaseURL: c.BaseURL, APIKey: secrets.MerchantAPIKey})
	if e != nil {
		return nil, e
	}
	cards, e := cardapi.NewClient(cardapi.Config{BaseURL: cfg.CardBaseURL, APIKey: cfg.CardAPIKey, Secret: secrets.CardSecret})
	if e != nil {
		return nil, e
	}
	var verify *sessionverify.Client
	if cfg.VerifyURL != "" {
		verify, e = sessionverify.NewClient(cfg.VerifyURL, nil)
		if e != nil {
			return nil, e
		}
	}
	return &MerchantRechargeAdapter{connection: c.ID, refs: r, key: key, config: cfg, merchant: m, cards: cards, verify: verify}, nil
}
func (m *MerchantRechargeAdapter) Ping(ctx context.Context) (*PingResult, error) {
	w, e := m.cards.GetWallet(ctx)
	if e != nil {
		return nil, e
	}
	return &PingResult{SiteName: "Merchant recharge", ProtocolVersion: recharge.Protocol, Balance: w.Balance, Currency: w.Currency}, nil
}
func (m *MerchantRechargeAdapter) ListCategories(context.Context) (*CategoryListResult, error) {
	return &CategoryListResult{Supported: false}, nil
}
func (m *MerchantRechargeAdapter) ListProducts(ctx context.Context, opts ListProductsOpts) (*ProductListResult, error) {
	result := &ProductListResult{Items: []UpstreamProduct{}, IncludesInactive: true, Page: 1, PageSize: 200}
	for _, o := range m.config.Offers {
		id, _, e := m.refs.EnsureSupplierRef(m.connection, "product", o.SKU, o.SKU)
		if e != nil {
			return nil, e
		}
		sid, _, e := m.refs.EnsureSupplierRef(m.connection, "sku", strings.TrimSuffix(o.SKU, "-code")+"-direct", strings.TrimSuffix(o.SKU, "-code")+"-direct")
		if e != nil {
			return nil, e
		}
		title := jsonmap.JSON{"zh-CN": o.Title, "zh-TW": o.Title, "en-US": o.Title}
		result.Items = append(result.Items, UpstreamProduct{ID: id, Slug: o.SKU, Title: title, Currency: "CNY", PriceAmount: o.CostCNY, FulfillmentType: "upstream", IsActive: o.Enabled, SKUs: []UpstreamSKU{{ID: sid, SKUCode: o.SKU, SpecValues: jsonmap.JSON{"country": o.Country, "plan": o.PlanType}, PriceAmount: o.CostCNY, StockStatus: "in_stock", StockQuantity: -1, IsActive: o.Enabled}}})
	}
	result.Total = len(result.Items)
	return result, nil
}
func (m *MerchantRechargeAdapter) GetProduct(ctx context.Context, id uint) (*UpstreamProduct, error) {
	p, e := m.ListProducts(ctx, ListProductsOpts{})
	if e != nil {
		return nil, e
	}
	for _, v := range p.Items {
		if v.ID == id {
			return &v, nil
		}
	}
	return nil, ErrUpstreamProductUnavailable
}
func (m *MerchantRechargeAdapter) DownloadImage(context.Context, string) (string, error) {
	return "", errors.New("recharge catalog has no images")
}
func (m *MerchantRechargeAdapter) CancelOrder(context.Context, uint) error {
	return ErrUpstreamCancelNotAllowed
}
func (m *MerchantRechargeAdapter) Offer(sku string) (recharge.Offer, bool) { return m.config.Find(sku) }
func (m *MerchantRechargeAdapter) Prepare(sku string, inputs map[string]string) (string, time.Time, error) {
	o, ok := m.Offer(sku)
	if !ok {
		return "", time.Time{}, ErrUpstreamProductUnavailable
	}
	raw := strings.TrimSpace(inputs["session"])
	var token map[string]json.RawMessage
	if len(raw) == 0 || len(raw) > 128*1024 || json.Unmarshal([]byte(raw), &token) != nil || len(token) == 0 {
		return "", time.Time{}, errors.New("invalid recharge credentials")
	}
	if m.verify != nil {
		v, e := m.verify.Verify(context.Background(), json.RawMessage(raw), sku)
		if e != nil || v == nil || !v.OK || strings.TrimSpace(v.Email) == "" {
			return "", time.Time{}, errors.New("invalid recharge credentials")
		}
		if v.Plan != "" && !strings.EqualFold(v.Plan, o.PlanType) {
			return "", time.Time{}, errors.New("session plan does not match offer")
		}
	}
	if strings.HasPrefix(o.PlanType, "grok_") {
		var s string
		if json.Unmarshal(token["sso"], &s) != nil || strings.TrimSpace(s) == "" {
			return "", time.Time{}, errors.New("invalid recharge credentials")
		}
	} else {
		var user, account map[string]json.RawMessage
		var access, session string
		if json.Unmarshal(token["user"], &user) != nil || len(user) == 0 ||
			json.Unmarshal(token["account"], &account) != nil || len(account) == 0 ||
			json.Unmarshal(token["accessToken"], &access) != nil || strings.TrimSpace(access) == "" ||
			(json.Unmarshal(token["sessionToken"], &session) != nil && json.Unmarshal(token["session"], &session) != nil) ||
			strings.TrimSpace(session) == "" {
			return "", time.Time{}, errors.New("invalid recharge credentials")
		}
	}
	id := uuid.NewString()
	expiry := time.Now().Add(15 * time.Minute)
	q := misequote.Quote{ConnectionID: m.connection, ID: id, SKU: sku, Title: o.Title, Currency: "CNY", Total: decimal.RequireFromString(o.CostCNY).Shift(2).StringFixed(0), ExpiresAt: expiry}
	b, e := json.Marshal(RechargePreparation{Quote: q, Offer: o})
	if e != nil {
		return "", time.Time{}, e
	}
	encrypted, e := crypto.Encrypt(m.key, raw)
	if e != nil {
		return "", time.Time{}, e
	}
	if e = m.refs.CleanupRechargeCredentials(m.connection, time.Now()); e != nil {
		return "", time.Time{}, e
	}
	if _, _, e = m.refs.EnsureSupplierRef(m.connection, "recharge_expiry", id, expiry.Format(time.RFC3339)); e != nil {
		return "", time.Time{}, e
	}
	if _, _, e = m.refs.EnsureSupplierRef(m.connection, "recharge_secret", id, encrypted); e != nil {
		return "", time.Time{}, e
	}
	if _, _, e = m.refs.EnsureSupplierRef(m.connection, "recharge_preparation", id, string(b)); e != nil {
		return "", time.Time{}, e
	}
	return id, expiry, nil
}
func (m *MerchantRechargeAdapter) Preparation(id string) (*RechargePreparation, error) {
	raw, e := m.refs.SupplierRefByKey(m.connection, "recharge_preparation", id)
	if e != nil {
		return nil, e
	}
	var p RechargePreparation
	if json.Unmarshal([]byte(raw), &p) != nil || p.Quote.ID != id || p.Quote.ConnectionID != m.connection {
		return nil, errors.New("recharge preparation unavailable")
	}
	return &p, nil
}
