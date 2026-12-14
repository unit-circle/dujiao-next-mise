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
	ordertransport "github.com/dujiao-next/internal/modules/order/transport/http/directquote"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/dujiao-next/internal/shared/misequote"
	"github.com/dujiao-next/internal/upstream"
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
			if conn.Protocol == constants.ConnectionProtocolMisebako {
				if t.ConnectionID != 0 {
					return t, orderapp.ErrDirectQuote
				}
				t.ConnectionID = conn.ID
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
			if conn == nil || conn.Protocol != constants.ConnectionProtocolMisebako || conn.Status != constants.ConnectionStatusActive {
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
			if custom {
				t.SKU = misequote.CodexCustomSKU
				t.Retail = ""
				t.CodexCredits = 0
			}
		}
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
	a, err := g.adapter(t.ConnectionID)
	if err != nil {
		return "", time.Time{}, err
	}
	return a.CreateDirectQuoteRequest(ctx, t.SKU, inputs)
}
func (g directGateway) Read(ctx context.Context, t ordercontract.DirectTarget, id string) (*misequote.DirectQuoteStatus, error) {
	a, err := g.adapter(t.ConnectionID)
	if err != nil {
		return nil, err
	}
	return a.ReadDirectQuoteRequest(ctx, id)
}
func (g directGateway) Bind(t ordercontract.DirectTarget, userID uint, q misequote.Quote) (misequote.Binding, error) {
	b := misequote.Binding{AutoRefundOnRelease: true, Quote: q, UserID: userID, ProductID: t.ProductID, SKUID: t.SKUID, Retail: t.Retail}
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

func (g directGateway) ownedDirectOrder(userID uint, orderNo string) (*upstream.MisebakoAdapter, string, string, error) {
	o, err := g.c.OrderStore.GetByOrderNoAndUser(orderNo, userID)
	if err != nil {
		return nil, "", "", err
	}
	if o == nil || o.ResellerID != nil || len(o.Children) != 1 || o.Children[0].OrderNo != orderNo+"-01" {
		return nil, "", "", orderapp.ErrDirectQuote
	}
	child := o.Children[0]
	if child.UserID != userID {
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
	a, id, quote, err := g.ownedDirectOrder(userID, orderNo)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return &ordercontract.DirectDelivery{Available: false}, nil
	}
	d, err := a.DirectDelivery(ctx, id, quote)
	if err != nil {
		return nil, err
	}
	return directDeliveryResult(d), nil
}
func (g directGateway) UpdateInput(ctx context.Context, userID uint, orderNo, field, value string) (*ordercontract.DirectDelivery, error) {
	a, id, quote, err := g.ownedDirectOrder(userID, orderNo)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, orderapp.ErrDirectQuote
	}
	d, err := a.UpdateDirectInput(ctx, id, quote, field, value)
	if err != nil {
		return nil, err
	}
	return directDeliveryResult(d), nil
}
