package orderwiring

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/constants"
	teamstore "github.com/dujiao-next/internal/modules/accountteam/infrastructure/gormstore"
	orderapp "github.com/dujiao-next/internal/modules/order/application/directquote"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	ordertransport "github.com/dujiao-next/internal/modules/order/transport/http/directquote"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/dujiao-next/internal/shared/misequote"
	"github.com/dujiao-next/internal/shared/recharge"
	"github.com/dujiao-next/internal/upstream"
	"github.com/shopspring/decimal"
)

type directGateway struct{ c *container.Container }

var directCodePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)

func NewDirectQuoteHandler(c *container.Container) *ordertransport.DirectQuoteHandler {
	service := orderapp.NewDirectQuoteService(directGateway{c}, c.OrderService, c.Config.UserJWT.SecretKey)
	service.SetTeamAccess(teamstore.New(gormdb.DB))
	return ordertransport.NewDirectQuoteHandler(service)
}

func (g directGateway) adapter(connectionID uint) (*upstream.MisebakoAdapter, error) {
	c, err := g.c.SiteConnectionService.GetByID(connectionID)
	if err != nil {
		return nil, err
	}
	if c == nil || c.Status != constants.ConnectionStatusActive || c.Protocol != constants.ConnectionProtocolMisebako {
		return nil, orderapp.ErrDirectQuote
	}
	a, err := g.c.SiteConnectionService.GetAdapter(c)
	if err != nil {
		return nil, err
	}
	m, ok := a.(*upstream.MisebakoAdapter)
	if !ok {
		return nil, orderapp.ErrDirectQuote
	}
	return m, nil
}

func isRechargeProtocol(protocol string) bool {
	return protocol == recharge.Protocol || protocol == constants.ConnectionProtocolGss
}

func (g directGateway) rechargeAdapter(connectionID uint) (upstream.RechargeAdapter, error) {
	c, err := g.c.SiteConnectionService.GetByID(connectionID)
	if err != nil {
		return nil, err
	}
	if c == nil || c.Status != constants.ConnectionStatusActive || !isRechargeProtocol(c.Protocol) {
		return nil, orderapp.ErrDirectQuote
	}
	a, err := g.c.SiteConnectionService.GetAdapter(c)
	if err != nil {
		return nil, err
	}
	m, ok := a.(upstream.RechargeAdapter)
	if !ok {
		return nil, orderapp.ErrDirectQuote
	}
	return m, nil
}

func (g directGateway) Resolve(ctx context.Context, code, tier string) (ordercontract.DirectTarget, error) {
	t := ordercontract.DirectTarget{}
	if tier != "" {
		upstreamSKU, supported := misequote.UpgradeSKU(tier)
		if code != "" || !supported {
			return t, orderapp.ErrDirectQuote
		}
		p, err := g.c.ProductRepo.GetBySlug("chatgpt-plan-upgrade", true)
		if err != nil {
			return t, err
		}
		if p == nil {
			return t, orderapp.ErrDirectQuote
		}
		skus, err := g.c.ProductSKURepo.ListByProduct(p.ID, true)
		if err != nil {
			return t, err
		}
		if len(skus) != 1 {
			return t, orderapp.ErrDirectQuote
		}
		connections, err := g.c.SiteConnectionRepo.ListActive()
		if err != nil {
			return t, err
		}
		for _, conn := range connections {
			if conn.Protocol == constants.ConnectionProtocolGss && conn.Status == constants.ConnectionStatusActive {
				t.ConnectionID = conn.ID
				t.PreparationOnly = true
				break
			}
		}
		if t.ConnectionID == 0 {
		for _, conn := range connections {
			if conn.Protocol == constants.ConnectionProtocolMisebako {
				if t.ConnectionID != 0 {
					return t, orderapp.ErrDirectQuote
				}
				t.ConnectionID = conn.ID
			}
		}
		}
		t.ProductID = p.ID
		t.SKUID = skus[0].ID
		t.SKU = upstreamSKU
	} else {
		custom := code == misequote.CodexCustomSKU
		if custom {
			code = misequote.CodexAnchorCode
		}
		if !directCodePattern.MatchString(code) || !strings.HasSuffix(code, "-code") {
			return t, orderapp.ErrDirectQuote
		}
		skus, err := g.c.ProductSKURepo.ListActiveByCode(code)
		if err != nil {
			return t, err
		}
		for _, sku := range skus {
			mapping, err := g.c.ProductMappingRepo.GetByLocalProductID(sku.ProductID)
			if err != nil {
				return t, err
			}
			if mapping == nil || !mapping.IsActive {
				continue
			}
			conn, err := g.c.SiteConnectionService.GetByID(mapping.ConnectionID)
			if err != nil {
				return t, err
			}
			if conn == nil || (conn.Protocol != constants.ConnectionProtocolMisebako && !isRechargeProtocol(conn.Protocol)) || conn.Status != constants.ConnectionStatusActive {
				continue
			}
			if t.ConnectionID != 0 {
				return t, orderapp.ErrDirectQuote
			}
			t.ConnectionID = conn.ID
			t.ProductID = sku.ProductID
			t.SKUID = sku.ID
			t.Retail = sku.PriceAmount.Decimal.StringFixed(2)
			t.SKU = strings.TrimSuffix(code, "-code") + "-direct"
			t.CodexCredits = misequote.CodexFixedCredits(code)
			t.PreparationOnly = isRechargeProtocol(conn.Protocol)
			if custom {
				t.SKU = misequote.CodexCustomSKU
				t.Retail = ""
				t.CodexCredits = 0
			}
		}
	}
	if t.PreparationOnly {
		if t.SKU == misequote.CodexCustomSKU ||
			(t.CodexCredits != 0 && misequote.CodexFixedCredits(t.SKU) != t.CodexCredits) {
			return t, orderapp.ErrDirectQuote
		}
		a, err := g.rechargeAdapter(t.ConnectionID)
		if err != nil {
			return t, err
		}
		if _, ok := a.Offer(t.SKU); !ok {
			return t, orderapp.ErrDirectQuote
		}
		if _, ok := a.(*upstream.GssSupplierAdapter); ok {
			t.Fields = []ordercontract.QuoteField{
				{Key: "email", Label: "续费邮箱", Type: "text", MaxLength: 254, Description: "只需填写已保存过 session 的账号邮箱"},
				{Key: "session", Label: "ChatGPT session（首次使用填写，续费可不填）", Type: "credential", Control: "textarea", MaxLength: 128 * 1024, Optional: true},
			}
		} else {
			t.Fields = []ordercontract.QuoteField{{Key: "session", Label: "Session JSON", Type: "credential", Control: "textarea", MaxLength: 128 * 1024}}
		}
		return t, nil
	}
	a, err := g.adapter(t.ConnectionID)
	if err != nil {
		return t, err
	}
	fields, err := a.DirectOfferFields(ctx, t.SKU)
	if err != nil {
		return t, err
	}
	if json.Unmarshal(fields, &t.Fields) != nil || len(t.Fields) == 0 {
		return t, orderapp.ErrDirectQuote
	}
	return t, nil
}

func (g directGateway) Start(ctx context.Context, t ordercontract.DirectTarget, inputs map[string]string) (string, time.Time, error) {
	if t.PreparationOnly {
		if len(inputs) == 0 {
			return "", time.Time{}, orderapp.ErrDirectQuote
		}
		a, err := g.rechargeAdapter(t.ConnectionID)
		if err != nil {
			return "", time.Time{}, err
		}
		return a.Prepare(t.SKU, inputs)
	}
	a, err := g.adapter(t.ConnectionID)
	if err != nil {
		return "", time.Time{}, err
	}
	return a.CreateDirectQuoteRequest(ctx, t.SKU, inputs)
}
func (g directGateway) Read(ctx context.Context, t ordercontract.DirectTarget, id string) (*misequote.DirectQuoteStatus, error) {
	if t.PreparationOnly {
		a, err := g.rechargeAdapter(t.ConnectionID)
		if err != nil {
			return nil, err
		}
		p, err := a.Preparation(id)
		if err != nil {
			return nil, err
		}
		if !validRechargePreparation(t, id, p) {
			return nil, orderapp.ErrDirectQuote
		}
		return &misequote.DirectQuoteStatus{Status: "quoted", Quote: &p.Quote}, nil
	}
	a, err := g.adapter(t.ConnectionID)
	if err != nil {
		return nil, err
	}
	return a.ReadDirectQuoteRequest(ctx, id)
}
func (g directGateway) Bind(t ordercontract.DirectTarget, userID uint, q misequote.Quote) (misequote.Binding, error) {
	b := misequote.Binding{AutoRefundOnRelease: !t.PreparationOnly, Quote: q, UserID: userID, ProductID: t.ProductID, SKUID: t.SKUID, Retail: t.Retail}
	if t.PreparationOnly {
		a, err := g.rechargeAdapter(t.ConnectionID)
		if err != nil {
			return b, err
		}
		p, err := a.Preparation(q.ID)
		if err != nil {
			return b, err
		}
		if !validRechargePreparation(t, q.ID, p) || !sameRechargeQuote(p.Quote, q) {
			return b, orderapp.ErrDirectQuote
		}
	}
	if q.ConnectionID != t.ConnectionID || q.SKU != t.SKU || q.CodexCredits != t.CodexCredits || !misequote.ValidateCodexSelection(q.SKU, q.CodexCredits) {
		return b, orderapp.ErrDirectQuote
	}
	if q.SKU == misequote.CodexCustomSKU && (!q.CodexPricing.Valid() || !t.CodexPricing.Valid() || *q.CodexPricing != *t.CodexPricing) {
		return b, orderapp.ErrDirectQuote
	}
	refs, ok := g.c.SiteConnectionRepo.(upstream.SupplierRefs)
	if !ok {
		return b, errors.New("supplier references unavailable")
	}
	id, _, err := refs.EnsureSupplierRef(t.ConnectionID, "sku", q.SKU, q.SKU)
	if err != nil {
		return b, err
	}
	b.UpstreamSKUID = id
	raw, err := json.Marshal(b)
	if err != nil {
		return b, err
	}
	_, stored, err := refs.EnsureSupplierRef(t.ConnectionID, "direct_order", b.ChildOrderNo(), string(raw))
	if err != nil {
		return b, err
	}
	var winner misequote.Binding
	if json.Unmarshal([]byte(stored), &winner) != nil || winner.UserID != userID || winner.Quote.ID != q.ID || winner.Quote.SKU != q.SKU || winner.Quote.ConnectionID != q.ConnectionID || winner.ProductID != t.ProductID || winner.SKUID != t.SKUID || winner.Quote.CodexCredits != q.CodexCredits {
		return b, orderapp.ErrDirectQuote
	}
	if t.PreparationOnly && (winner.AutoRefundOnRelease || !sameRechargeQuote(winner.Quote, q) || winner.Retail != b.Retail) {
		return b, orderapp.ErrDirectQuote
	}
	if q.SKU == misequote.CodexCustomSKU && (!winner.Quote.CodexPricing.Valid() || *winner.Quote.CodexPricing != *q.CodexPricing || winner.Quote.CNYRate != q.CNYRate || winner.Quote.Total != q.Total || winner.Quote.Currency != q.Currency || winner.Retail != b.Retail) {
		return b, orderapp.ErrDirectQuote
	}
	_, bound, err := refs.EnsureSupplierRef(t.ConnectionID, "bound_quote", q.ID, winner.ChildOrderNo())
	if err != nil {
		return b, err
	}
	if bound != winner.ChildOrderNo() {
		return b, orderapp.ErrDirectQuote
	}
	return winner, nil
}

func sameRechargeQuote(a, b misequote.Quote) bool {
	return a.ConnectionID == b.ConnectionID && a.ID == b.ID && a.SKU == b.SKU && a.Title == b.Title && a.Currency == b.Currency && a.Total == b.Total && a.CNYRate == b.CNYRate && a.CodexCredits == b.CodexCredits && a.CodexPricing == nil && b.CodexPricing == nil && a.ExpiresAt.Equal(b.ExpiresAt)
}

func validRechargePreparation(t ordercontract.DirectTarget, id string, p *upstream.RechargePreparation) bool {
	credits := misequote.CodexFixedCredits(t.SKU)
	if p == nil || id == "" || p.Quote.ID != id || p.Quote.ConnectionID != t.ConnectionID || p.Quote.SKU != t.SKU || !p.Quote.ExpiresAt.After(time.Now()) || p.Quote.Currency != "CNY" || p.Quote.CNYRate != "" || p.Quote.CodexCredits != credits || p.Quote.CodexPricing != nil {
		return false
	}
	if p.Offer.SKU != strings.TrimSuffix(t.SKU, "-direct")+"-code" || !p.Offer.Enabled || p.Offer.Title != p.Quote.Title || !recharge.PositiveAmount(p.Offer.CostCNY) {
		return false
	}
	cost, err := p.Quote.CostCNY()
	return err == nil && cost.Equal(decimal.RequireFromString(p.Offer.CostCNY))
}

func (g directGateway) ownedDirectOrder(userID uint, orderNo string) (upstream.Adapter, string, string, error) {
	o, err := g.c.OrderStore.GetByOrderNoAndUser(orderNo, userID)
	if err != nil {
		return nil, "", "", err
	}
	if o == nil || o.ResellerID != nil || len(o.Children) == 0 {
		return nil, "", "", orderapp.ErrDirectQuote
	}
	// Single-order parents have exactly one child ending in "-01"; batch
	// parents (MQB<hash>) carry one child per quote binding. Accept both by
	// scanning children for the order number suffix match.
	var child *orderdomain.Order
	for i := range o.Children {
		if o.Children[i].UserID == userID {
			child = &o.Children[i]
			break
		}
	}
	if child == nil {
		return nil, "", "", orderapp.ErrDirectQuote
	}
	proc, err := g.c.ProcurementOrderRepo.GetByLocalOrderID(child.ID)
	if err != nil {
		return nil, "", "", err
	}
	if proc == nil || proc.UpstreamOrderNo == "" {
		return nil, "", "", nil
	}
	refs, ok := g.c.SiteConnectionRepo.(upstream.SupplierRefs)
	if !ok {
		return nil, "", "", orderapp.ErrDirectQuote
	}
	raw, err := refs.SupplierRefByKey(proc.ConnectionID, "direct_order", child.OrderNo)
	if err != nil {
		return nil, "", "", err
	}
	var b misequote.Binding
	if json.Unmarshal([]byte(raw), &b) != nil || b.UserID != userID || b.ChildOrderNo() != child.OrderNo || b.Quote.ConnectionID != proc.ConnectionID {
		return nil, "", "", orderapp.ErrDirectQuote
	}
	conn, err := g.c.SiteConnectionService.GetByID(proc.ConnectionID)
	if err != nil {
		return nil, "", "", err
	}
	if conn != nil && isRechargeProtocol(conn.Protocol) {
		if b.AutoRefundOnRelease {
			return nil, "", "", orderapp.ErrDirectQuote
		}
		a, err := g.rechargeAdapter(proc.ConnectionID)
		return a, proc.UpstreamOrderNo, b.Quote.ID, err
	}
	a, err := g.adapter(proc.ConnectionID)
	return a, proc.UpstreamOrderNo, b.Quote.ID, err
}
func directDeliveryResult(d *upstream.MiseDirectDelivery) *ordercontract.DirectDelivery {
	convert := func(input *upstream.MiseInputUpdate) *ordercontract.DirectInputUpdate {
		if input == nil {
			return nil
		}
		return &ordercontract.DirectInputUpdate{FieldKey: input.FieldKey, Label: input.Label, Hint: input.Hint, Reason: input.Reason}
	}
	return &ordercontract.DirectDelivery{Available: true, Status: d.Status, NeedsInput: convert(d.NeedsInput), InputUpdate: convert(d.InputUpdate)}
}
func (g directGateway) Delivery(ctx context.Context, userID uint, orderNo string) (*ordercontract.DirectDelivery, error) {
	// Batch parents carry one child per quote; resolve delivery per child.
	if o, err := g.c.OrderStore.GetByOrderNoAndUser(orderNo, userID); err == nil && o != nil && len(o.Children) > 1 {
		return g.batchDelivery(ctx, userID, o)
	}
	a, id, quote, err := g.ownedDirectOrder(userID, orderNo)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return &ordercontract.DirectDelivery{Available: false}, nil
	}
	if rechargeAdapter, ok := a.(upstream.RechargeAdapter); ok {
		// Procurement owns GetOrder and all upstream mutations. This endpoint
		// reads its persisted status only, including ambiguous verification.
		status, err := rechargeAdapter.RechargeStatus(quote)
		if err != nil {
			return nil, err
		}
		return &ordercontract.DirectDelivery{Available: true, Status: status}, nil
	}
	m, ok := a.(*upstream.MisebakoAdapter)
	if !ok {
		return nil, orderapp.ErrDirectQuote
	}
	d, err := m.DirectDelivery(ctx, id, quote)
	if err != nil {
		return nil, err
	}
	return directDeliveryResult(d), nil
}

// batchDelivery resolves each child's upstream status independently and
// returns them as a child list on the parent delivery response.
func (g directGateway) batchDelivery(ctx context.Context, userID uint, parent *orderdomain.Order) (*ordercontract.DirectDelivery, error) {
	children := make([]ordercontract.DirectChildDelivery, 0, len(parent.Children))
	for i := range parent.Children {
		child := &parent.Children[i]
		if child.UserID != userID {
			continue
		}
		entry := ordercontract.DirectChildDelivery{OrderNo: child.OrderNo, Available: false}
		proc, err := g.c.ProcurementOrderRepo.GetByLocalOrderID(child.ID)
		if err == nil && proc != nil && proc.UpstreamOrderNo != "" {
			refs, ok := g.c.SiteConnectionRepo.(upstream.SupplierRefs)
			if ok {
				raw, refErr := refs.SupplierRefByKey(proc.ConnectionID, "direct_order", child.OrderNo)
				if refErr == nil {
					var b misequote.Binding
					if json.Unmarshal([]byte(raw), &b) == nil && b.UserID == userID && b.ChildOrderNo() == child.OrderNo && b.Quote.ConnectionID == proc.ConnectionID {
						conn, connErr := g.c.SiteConnectionService.GetByID(proc.ConnectionID)
						if connErr == nil && conn != nil && isRechargeProtocol(conn.Protocol) && !b.AutoRefundOnRelease {
							if ra, raErr := g.rechargeAdapter(proc.ConnectionID); raErr == nil {
								if status, stErr := ra.RechargeStatus(b.Quote.ID); stErr == nil {
									entry.Available = true
									entry.Status = status
								}
							}
						} else if connErr == nil && conn != nil && conn.Protocol == constants.ConnectionProtocolMisebako {
							if m, mErr := g.adapter(proc.ConnectionID); mErr == nil {
								if d, dErr := m.DirectDelivery(ctx, proc.UpstreamOrderNo, b.Quote.ID); dErr == nil && d != nil {
									res := directDeliveryResult(d)
									entry.Available = res.Available
									entry.Status = res.Status
									entry.NeedsInput = res.NeedsInput
									entry.InputUpdate = res.InputUpdate
								}
							}
						}
					}
				}
			}
		}
		children = append(children, entry)
	}
	return &ordercontract.DirectDelivery{Available: true, Children: children}, nil
}
func (g directGateway) UpdateInput(ctx context.Context, userID uint, orderNo, field, value string) (*ordercontract.DirectDelivery, error) {
	a, id, quote, err := g.ownedDirectOrder(userID, orderNo)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, orderapp.ErrDirectQuote
	}
	m, ok := a.(*upstream.MisebakoAdapter)
	if !ok {
		return nil, orderapp.ErrDirectQuote
	}
	d, err := m.UpdateDirectInput(ctx, id, quote, field, value)
	if err != nil {
		return nil, err
	}
	return directDeliveryResult(d), nil
}
