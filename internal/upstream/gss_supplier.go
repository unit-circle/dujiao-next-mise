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

	"github.com/dujiao-next/internal/crypto"
	domain "github.com/dujiao-next/internal/modules/siteconnection/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/misequote"
	"github.com/dujiao-next/internal/shared/recharge"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// GssSupplierAdapter is the direct-delivery adapter for the GSS operator
// backend. Customer payment stays in dujiao-next; Prepare only validates and
// stores the quote ticket. CreateOrder/GetOrder forward the paid procurement
// to GSS and report success only after GSS confirms the protocol payment.
type GssSupplierAdapter struct {
	connection uint
	refs       SupplierRefs
	key        []byte
	baseURL    string
	apiKey     string
	config     gssConfig
	client     *http.Client
}

type gssOffer struct {
	SKU            string `json:"sku"`
	Title          string `json:"title"`
	PlanType       string `json:"plan_type"`
	Country        string `json:"country"`
	CostCNY        string `json:"cost_cny"`
	Operation      string `json:"operation,omitempty"`
	CreditQuantity int    `json:"credit_quantity,omitempty"`
	PromoDiscountPercentage float64 `json:"promo_discount_percentage,omitempty"`
	Enabled        bool   `json:"enabled"`
}

type gssConfig struct {
	Offers []gssOffer `json:"offers"`
}

type gssOrderState struct {
	PreparationID string    `json:"preparation_id"`
	LocalOrderNo  string    `json:"local_order_no"`
	SupplierJobID string    `json:"supplier_job_id"`
	Status        string    `json:"status"`
	Message       string    `json:"message"`
	LeaseUntil    time.Time `json:"lease_until"`
}

type gssSupplierOrder struct {
	ID          string `json:"id"`
	ExternalRef string `json:"external_ref"`
	Status      string `json:"status"`
	Message     string `json:"message"`
	GssOrderID  string `json:"gss_order_id"`
}

var gssSKUPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,100}-code$`)

func NewGssSupplierAdapter(c *domain.Connection, _ string, refs SupplierRefs, key []byte) (*GssSupplierAdapter, error) {
	if c == nil || c.ID == 0 || refs == nil || len(key) != 32 {
		return nil, recharge.ErrConfig
	}
	cfg, err := parseGssConfig(c.RechargeConfig)
	if err != nil {
		return nil, recharge.ErrConfig
	}
	u, err := url.Parse(strings.TrimRight(c.BaseURL, "/"))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"))) {
		return nil, recharge.ErrConfig
	}
	apiKey := strings.TrimSpace(c.ApiSecret)
	if apiKey == "" {
		return nil, recharge.ErrConfig
	}
	return &GssSupplierAdapter{connection: c.ID, refs: refs, key: key, baseURL: strings.TrimRight(c.BaseURL, "/"),
		apiKey: apiKey, config: cfg, client: &http.Client{Timeout: 20 * time.Second}}, nil
}

func parseGssConfig(raw jsonmap.JSON) (gssConfig, error) {
	var c gssConfig
	b, _ := json.Marshal(raw)
	if err := json.Unmarshal(b, &c); err != nil || len(c.Offers) == 0 || len(c.Offers) > 300 {
		return c, recharge.ErrConfig
	}
	seen := map[string]bool{}
	for i := range c.Offers {
		o := &c.Offers[i]
		o.SKU = strings.TrimSpace(o.SKU)
		o.Title = strings.TrimSpace(o.Title)
		o.PlanType = strings.ToLower(strings.TrimSpace(o.PlanType))
		o.Country = strings.ToUpper(strings.TrimSpace(o.Country))
		o.Operation = strings.ToLower(strings.TrimSpace(o.Operation))
		if o.Operation == "" {
			o.Operation = "subscription"
		}
		if !gssSKUPattern.MatchString(o.SKU) || seen[o.SKU] || o.Title == "" || len(o.Title) > 120 ||
			len(o.Country) != 2 || !recharge.PositiveAmount(o.CostCNY) ||
			(o.Operation != "subscription" && o.Operation != "upgrade" && o.Operation != "credits") {
			return c, recharge.ErrConfig
		}
		if o.Operation != "credits" && gssPlan(o.PlanType) == "" {
			return c, recharge.ErrConfig
		}
		if o.PromoDiscountPercentage != 0 && (o.PromoDiscountPercentage != 50 || o.PlanType != "plus" || o.Operation != "subscription") {
			return c, recharge.ErrConfig
		}
		seen[o.SKU] = true
	}
	return c, nil
}

func gssPlan(planType string) string {
	switch strings.ToLower(strings.TrimSpace(planType)) {
	case "go":
		return "go"
	case "plus":
		return "plus"
	case "pro_lite", "pro100":
		return "pro_lite"
	case "pro", "pro200":
		return "pro"
	case "pro_max", "pro500":
		return "pro_max"
	case "credits":
		return "credits"
	}
	return ""
}

func gssOfferAsRecharge(o gssOffer) recharge.Offer {
	return recharge.Offer{SKU: o.SKU, Title: o.Title, PlanType: o.PlanType, Country: o.Country,
		CardProductID: "00000000-0000-0000-0000-000000000000", InitialAmount: "1.00",
		CostCNY: o.CostCNY, Enabled: o.Enabled}
}

func (g *GssSupplierAdapter) request(ctx context.Context, method, path string, input any, output any) error {
	var body io.Reader
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, g.baseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+g.apiKey)
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 128*1024+1))
	if err != nil {
		return err
	}
	if len(raw) > 128*1024 {
		return errors.New("gss: response too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("gss: upstream status %d", resp.StatusCode)
	}
	if output != nil {
		if err := json.Unmarshal(raw, output); err != nil {
			return errors.New("gss: invalid response")
		}
	}
	return nil
}

func (g *GssSupplierAdapter) compareRef(kind, key, oldValue, newValue string) (bool, error) {
	if refs, ok := g.refs.(RechargeRefs); ok {
		return refs.CompareSupplierRef(g.connection, kind, key, oldValue, newValue)
	}
	_, stored, err := g.refs.EnsureSupplierRef(g.connection, kind, key, newValue)
	return err == nil && stored == newValue, err
}

func (g *GssSupplierAdapter) Ping(ctx context.Context) (*PingResult, error) {
	var result struct {
		OK       bool   `json:"ok"`
		Protocol string `json:"protocol"`
	}
	if err := g.request(ctx, http.MethodGet, "/api/supplier/v1/health", nil, &result); err != nil {
		return nil, err
	}
	if !result.OK {
		return nil, errors.New("gss supplier not configured")
	}
	return &PingResult{SiteName: "GSS Osaka", ProtocolVersion: result.Protocol}, nil
}

func (g *GssSupplierAdapter) ListCategories(context.Context) (*CategoryListResult, error) {
	return &CategoryListResult{Supported: false}, nil
}

func (g *GssSupplierAdapter) ListProducts(ctx context.Context, _ ListProductsOpts) (*ProductListResult, error) {
	result := &ProductListResult{Page: 1, PageSize: 200, IncludesInactive: true}
	for _, o := range g.config.Offers {
		pid, _, err := g.refs.EnsureSupplierRef(g.connection, "product", o.SKU, o.SKU)
		if err != nil {
			return nil, err
		}
		result.Items = append(result.Items, UpstreamProduct{ID: pid, Slug: o.SKU,
			Title: jsonmap.JSON{"zh-CN": o.Title, "en-US": o.Title}, Currency: "CNY", PriceAmount: o.CostCNY,
			FulfillmentType: "upstream", IsActive: o.Enabled, SKUs: []UpstreamSKU{{SKUCode: o.SKU, PriceAmount: o.CostCNY, IsActive: o.Enabled}}})
	}
	result.Total = len(result.Items)
	return result, nil
}

func (g *GssSupplierAdapter) GetProduct(ctx context.Context, id uint) (*UpstreamProduct, error) {
	p, err := g.ListProducts(ctx, ListProductsOpts{})
	if err != nil {
		return nil, err
	}
	for i := range p.Items {
		if p.Items[i].ID == id {
			return &p.Items[i], nil
		}
	}
	return nil, ErrUpstreamProductUnavailable
}

func (g *GssSupplierAdapter) DownloadImage(context.Context, string) (string, error) {
	return "", errors.New("gss catalog has no images")
}

func (g *GssSupplierAdapter) CancelOrder(context.Context, uint) error {
	return ErrUpstreamCancelNotAllowed
}

func (g *GssSupplierAdapter) Offer(sku string) (recharge.Offer, bool) {
	sku = strings.TrimSuffix(sku, "-direct")
	if !strings.HasSuffix(sku, "-code") {
		sku += "-code"
	}
	for _, o := range g.config.Offers {
		if o.SKU == sku && o.Enabled {
			return gssOfferAsRecharge(o), true
		}
	}
	return recharge.Offer{}, false
}

func (g *GssSupplierAdapter) Prepare(sku string, inputs map[string]string) (string, time.Time, error) {
	o, ok := g.Offer(sku)
	if !ok {
		return "", time.Time{}, ErrUpstreamProductUnavailable
	}
	var offer gssOffer
	for _, candidate := range g.config.Offers {
		if candidate.SKU == o.SKU {
			offer = candidate
			break
		}
	}
	raw := strings.TrimSpace(inputs["session"])
	email := strings.ToLower(strings.TrimSpace(inputs["email"]))
	if raw == "" && email == "" {
		return "", time.Time{}, errors.New("invalid recharge credentials")
	}
	if raw != "" {
		var token map[string]json.RawMessage
		if len(raw) > 128*1024 || json.Unmarshal([]byte(raw), &token) != nil || len(token) == 0 {
			return "", time.Time{}, errors.New("invalid recharge credentials")
		}
	}
	if email != "" && (len(email) > 254 || !strings.Contains(email, "@") || strings.ContainsAny(email, " \t\r\n")) {
		return "", time.Time{}, errors.New("invalid renewal email")
	}
	if _, err := decimal.NewFromString(offer.CostCNY); err != nil {
		return "", time.Time{}, recharge.ErrConfig
	}
	id := uuid.NewString()
	expiry := time.Now().Add(15 * time.Minute)
	q := misequote.Quote{ConnectionID: g.connection, ID: id, SKU: sku, Title: offer.Title, Currency: "CNY",
		Total: decimal.RequireFromString(offer.CostCNY).Shift(2).StringFixed(0), ExpiresAt: expiry}
	if offer.Operation == "credits" {
		q.CodexCredits = offer.CreditQuantity
	}
	prep, _ := json.Marshal(RechargePreparation{Quote: q, Offer: o})
	secretJSON, _ := json.Marshal(map[string]string{"session": raw, "email": email})
	encrypted, err := crypto.Encrypt(g.key, string(secretJSON))
	if err != nil {
		return "", time.Time{}, err
	}
	if cleanup, ok := g.refs.(RechargeRefs); ok {
		if err := cleanup.CleanupRechargeCredentials(g.connection, time.Now()); err != nil {
			return "", time.Time{}, err
		}
	}
	if _, _, err := g.refs.EnsureSupplierRef(g.connection, "recharge_expiry", id, expiry.Format(time.RFC3339)); err != nil {
		return "", time.Time{}, err
	}
	if _, _, err := g.refs.EnsureSupplierRef(g.connection, "recharge_secret", id, encrypted); err != nil {
		return "", time.Time{}, err
	}
	if _, _, err := g.refs.EnsureSupplierRef(g.connection, "recharge_preparation", id, string(prep)); err != nil {
		return "", time.Time{}, err
	}
	return id, expiry, nil
}

func (g *GssSupplierAdapter) Preparation(id string) (*RechargePreparation, error) {
	raw, err := g.refs.SupplierRefByKey(g.connection, "recharge_preparation", id)
	if err != nil {
		return nil, err
	}
	var p RechargePreparation
	if json.Unmarshal([]byte(raw), &p) != nil || p.Quote.ID != id || p.Quote.ConnectionID != g.connection {
		return nil, errors.New("recharge preparation unavailable")
	}
	return &p, nil
}

func (g *GssSupplierAdapter) GetOrder(ctx context.Context, id uint) (*UpstreamOrderDetail, error) {
	raw, err := g.refs.SupplierRefByID(g.connection, "gss_order", id)
	if err != nil {
		return nil, err
	}
	var state gssOrderState
	if json.Unmarshal([]byte(raw), &state) != nil || state.PreparationID == "" {
		return nil, errors.New("gss order unavailable")
	}
	p, err := g.Preparation(state.PreparationID)
	if err != nil {
		return nil, err
	}
	detail := func() *UpstreamOrderDetail {
		status := "processing"
		out := &UpstreamOrderDetail{OrderID: id, OrderNo: state.PreparationID, Status: status, Amount: p.Offer.CostCNY, Currency: "CNY"}
		if state.Status == "success" {
			now := time.Now()
			out.Fulfillment = &UpstreamFulfillment{Type: "manual", Status: "delivered", Payload: "Recharge completed", DeliveredAt: &now}
		}
		return out
	}
	if state.Status == "success" || state.Status == "failed" || state.Status == "attention" {
		return detail(), nil
	}
	if state.SupplierJobID == "" {
		return detail(), nil
	}
	var result gssSupplierOrder
	if err := g.request(ctx, http.MethodGet, "/api/supplier/v1/orders/"+state.SupplierJobID, nil, &result); err != nil {
		return detail(), nil
	}
	previous := raw
	switch result.Status {
	case "completed":
		state.Status = "success"
	case "failed":
		state.Status = "failed"
	case "attention":
		state.Status = "attention"
	default:
		state.Status = "processing"
	}
	state.Message = result.Message
	next, _ := json.Marshal(state)
	if _, err := g.compareRef("gss_order", state.PreparationID, previous, string(next)); err != nil {
		return nil, err
	}
	return detail(), nil
}

func (g *GssSupplierAdapter) CreateOrder(ctx context.Context, req CreateUpstreamOrderReq) (*CreateUpstreamOrderResp, error) {
	if req.Quantity != 1 || req.DownstreamOrderNo == "" {
		return nil, errors.New("invalid gss order")
	}
	id, ok := req.ManualFormData["mise_quote_id"].(string)
	if !ok || !miseUUID(id) {
		return nil, errors.New("invalid recharge preparation")
	}
	p, err := g.Preparation(id)
	if err != nil {
		return nil, err
	}
	bound, err := g.refs.SupplierRefByKey(g.connection, "bound_quote", id)
	if err != nil || bound != req.DownstreamOrderNo {
		return nil, errors.New("recharge binding unavailable")
	}
	rawBinding, err := g.refs.SupplierRefByKey(g.connection, "direct_order", req.DownstreamOrderNo)
	if err != nil {
		return nil, err
	}
	var binding misequote.Binding
	if json.Unmarshal([]byte(rawBinding), &binding) != nil || binding.Quote.ID != id || binding.UpstreamSKUID != req.SKUID || binding.ChildOrderNo() != req.DownstreamOrderNo || binding.AutoRefundOnRelease {
		return nil, errors.New("invalid recharge binding")
	}
	encrypted, err := g.refs.SupplierRefByKey(g.connection, "recharge_secret", id)
	if err != nil || encrypted == "" {
		return nil, errors.New("recharge credentials unavailable")
	}
	secretRaw, err := crypto.Decrypt(g.key, encrypted)
	if err != nil {
		return nil, errors.New("recharge credentials unavailable")
	}
	offer := gssOffer{}
	for _, candidate := range g.config.Offers {
		if candidate.SKU == p.Offer.SKU {
			offer = candidate
			break
		}
	}
	payload := map[string]any{"external_ref": req.DownstreamOrderNo,
		"plan": gssPlan(offer.PlanType), "country": offer.Country, "operation": offer.Operation}
	var secret map[string]string
	if json.Unmarshal([]byte(secretRaw), &secret) == nil && (secret["session"] != "" || secret["email"] != "") {
		if secret["session"] != "" {
			payload["session"] = secret["session"]
		}
		if secret["email"] != "" {
			payload["email"] = secret["email"]
		}
	} else {
		payload["session"] = secretRaw
	}
	if offer.CreditQuantity > 0 {
		payload["credit_quantity"] = offer.CreditQuantity
	}
	if offer.PromoDiscountPercentage > 0 {
		payload["promo_discount_percentage"] = offer.PromoDiscountPercentage
	}
	state := gssOrderState{PreparationID: id, LocalOrderNo: req.DownstreamOrderNo, Status: "processing"}
	stateBytes, _ := json.Marshal(state)
	rid, saved, err := g.refs.EnsureSupplierRef(g.connection, "gss_order", id, string(stateBytes))
	if err != nil {
		return nil, err
	}
	if json.Unmarshal([]byte(saved), &state) != nil || state.PreparationID != id || state.LocalOrderNo != req.DownstreamOrderNo {
		return nil, errors.New("invalid gss state")
	}
	if state.SupplierJobID == "" {
		var result gssSupplierOrder
		if err := g.request(ctx, http.MethodPost, "/api/supplier/v1/orders", payload, &result); err != nil {
			return nil, err
		}
		if result.ID == "" || result.ExternalRef != req.DownstreamOrderNo {
			return nil, errors.New("invalid gss supplier response")
		}
		state.SupplierJobID = result.ID
		next, _ := json.Marshal(state)
		if _, err := g.compareRef("gss_order", id, string(stateBytes), string(next)); err != nil {
			return nil, err
		}
	}
	return &CreateUpstreamOrderResp{OK: true, OrderID: rid, OrderNo: id, Status: "processing", Amount: p.Offer.CostCNY, Currency: "CNY"}, nil
}

func (g *GssSupplierAdapter) RechargeStatus(id string) (string, error) {
	raw, err := g.refs.SupplierRefByKey(g.connection, "gss_order", id)
	if err != nil {
		return "", err
	}
	if raw == "" {
		return "pending", nil
	}
	var s gssOrderState
	if json.Unmarshal([]byte(raw), &s) != nil {
		return "", errors.New("invalid gss state")
	}
	return s.Status, nil
}
