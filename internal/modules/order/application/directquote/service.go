package directquote

import (
	"context"
	"errors"
	teamcontract "github.com/dujiao-next/internal/modules/accountteam/contract"
	"strconv"
	"strings"
	"time"

	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/misequote"
	"github.com/golang-jwt/jwt/v5"
	"github.com/shopspring/decimal"
)

var ErrDirectQuote = errors.New("direct quote unavailable or expired")

type DirectQuoteService struct {
	teams              teamcontract.PurchaseAccess
	gateway            ordercontract.DirectQuoteGateway
	orders             ordercontract.DirectOrderCreator
	secret             []byte
	legacyIssuedBefore time.Time
}

func NewDirectQuoteService(gateway ordercontract.DirectQuoteGateway, orders ordercontract.DirectOrderCreator, secret string) *DirectQuoteService {
	return &DirectQuoteService{gateway: gateway, orders: orders, secret: []byte(secret), legacyIssuedBefore: time.Now()}
}

type directClaims struct {
	CouponCode    string                     `json:"coupon_code,omitempty"`
	AccountTeamID uint                       `json:"account_team_id,omitempty"`
	UserID        uint                       `json:"uid"`
	Target        ordercontract.DirectTarget `json:"target"`
	RequestID     string                     `json:"rid"`
	jwt.RegisteredClaims
}

func (s *DirectQuoteService) Describe(ctx context.Context, code, tier string) (ordercontract.DirectTarget, error) {
	return s.gateway.Resolve(ctx, code, tier)
}

func (s *DirectQuoteService) Create(ctx context.Context, userID uint, input ordercontract.DirectQuoteInput) (*ordercontract.DirectQuoteResult, error) {
	input.CouponCode = strings.TrimSpace(input.CouponCode)
	if len(input.CouponCode) > 128 {
		return nil, ErrDirectQuote
	}
	if userID == 0 || !input.Consent || len(s.secret) < 32 {
		return nil, ErrDirectQuote
	}
	if input.AccountTeamID > 0 {
		if s.teams == nil {
			return nil, ErrDirectQuote
		}
		if err := s.teams.CheckPurchaseAccess(ctx, input.AccountTeamID, userID); err != nil {
			return nil, err
		}
	}
	target, err := s.gateway.Resolve(ctx, input.SKUCode, input.UpgradeTier)
	if err != nil {
		return nil, err
	}
	inputs, err := normalizeDirectInputs(target.Fields, input.Inputs)
	if err != nil {
		return nil, err
	}
	if target.SKU == misequote.CodexCustomSKU {
		credits, parseErr := misequote.ParseCodexCredits(inputs[misequote.CodexCreditsInput])
		if parseErr != nil {
			return nil, ErrDirectQuote
		}
		if code, fixed := misequote.CodexFixedCode(credits); fixed {
			// A custom input matching a fixed denomination must use that real
			// SKU and its saved retail, not an alternative custom quote price.
			canonical, resolveErr := s.gateway.Resolve(ctx, code, "")
			if resolveErr != nil {
				return nil, resolveErr
			}
			if canonical.ConnectionID != target.ConnectionID || canonical.ProductID != target.ProductID || canonical.SKU != strings.TrimSuffix(code, "-code")+"-direct" {
				return nil, ErrDirectQuote
			}
			delete(inputs, misequote.CodexCreditsInput)
			inputs, err = normalizeDirectInputs(canonical.Fields, inputs)
			if err != nil {
				return nil, err
			}
			target = canonical
		} else {
			inputs[misequote.CodexCreditsInput] = strconv.Itoa(credits)
			target.CodexPricing = misequote.NewCodexPricing()
		}
		target.CodexCredits = credits
	}
	if !misequote.ValidateCodexSelection(target.SKU, target.CodexCredits) {
		return nil, ErrDirectQuote
	}
	id, expires, err := s.gateway.Start(ctx, target, inputs)
	if err != nil {
		return nil, err
	}
	if limit := time.Now().Add(ticketTTL); expires.After(limit) {
		expires = limit
	}
	// Tickets contain only IDs, pricing and validated credit counts, never
	// credentials or other customer input.
	target.Fields = nil
	claims := directClaims{AccountTeamID: input.AccountTeamID, UserID: userID, Target: target, RequestID: id, RegisteredClaims: jwt.RegisteredClaims{Issuer: "dujiao-mise-direct", Audience: jwt.ClaimStrings{"direct-quote"}, ExpiresAt: jwt.NewNumericDate(expires), IssuedAt: jwt.NewNumericDate(time.Now())}}
	claims.CouponCode = input.CouponCode
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)
	if err != nil {
		return nil, err
	}
	ticket, err := s.sealTicket(signed)
	if err != nil {
		return nil, err
	}
	return &ordercontract.DirectQuoteResult{PreparationOnly: target.PreparationOnly, Ticket: ticket, Status: "pending", ExpiresAt: expires, SKU: target.SKU, CodexCredits: target.CodexCredits}, nil
}

func normalizeDirectInputs(fields []ordercontract.QuoteField, raw map[string]string) (map[string]string, error) {
	if len(raw) > 24 || !ordercontract.ValidQuoteFields(fields) {
		return nil, ErrDirectQuote
	}
	out := map[string]string{}
	allowed := map[string]bool{}
	values := make(map[string]string, len(fields))
	for _, f := range fields {
		values[f.Key] = strings.TrimSpace(raw[f.Key])
		if values[f.Key] == "" {
			values[f.Key] = f.DefaultValue
		}
	}
	for _, f := range fields {
		allowed[f.Key] = true
		if !ordercontract.QuoteFieldVisible(f, fields, values) {
			continue
		}
		v := values[f.Key]
		if v == "" {
			if f.Optional {
				continue
			}
			return nil, ErrDirectQuote
		}
		limit := f.MaxLength
		if limit <= 0 || limit > 128*1024 {
			limit = 128 * 1024
		}
		if len(v) > limit {
			return nil, ErrDirectQuote
		}
		switch f.Type {
		case "select":
			found := false
			for _, option := range f.Options {
				if option == v {
					found = true
				}
			}
			if !found {
				return nil, ErrDirectQuote
			}
		case "integer_step":
			n, err := strconv.Atoi(v)
			if err != nil || n < f.Min || (f.Max > 0 && n > f.Max) || (f.Step > 0 && (n-f.Min)%f.Step != 0) {
				return nil, ErrDirectQuote
			}
		case "", "text", "credential":
		default:
			return nil, ErrDirectQuote
		}
		out[f.Key] = v
	}
	for k := range raw {
		if !allowed[k] {
			return nil, ErrDirectQuote
		}
	}
	return out, nil
}

func (s *DirectQuoteService) read(ctx context.Context, userID uint, ticket string) (*directClaims, *misequote.DirectQuoteStatus, error) {
	if userID == 0 || len(ticket) > 16384 || len(s.secret) < 32 {
		return nil, nil, ErrDirectQuote
	}
	legacy := !strings.HasPrefix(ticket, ticketPrefix)
	if legacy {
		if time.Now().After(s.legacyIssuedBefore.Add(ticketTTL)) {
			return nil, nil, ErrDirectQuote
		}
	} else {
		signed, err := s.openTicket(ticket)
		if err != nil {
			return nil, nil, ErrDirectQuote
		}
		ticket = signed
	}
	var claims directClaims
	t, err := jwt.ParseWithClaims(ticket, &claims, func(*jwt.Token) (any, error) { return s.secret, nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("dujiao-mise-direct"), jwt.WithAudience("direct-quote"), jwt.WithExpirationRequired())
	if err != nil || !t.Valid || claims.UserID != userID {
		return nil, nil, ErrDirectQuote
	}
	// Accept a signed pre-upgrade quote only for its original lifetime.
	if legacy && (claims.IssuedAt == nil || claims.IssuedAt.After(s.legacyIssuedBefore) || claims.ExpiresAt.After(claims.IssuedAt.Add(ticketTTL))) {
		return nil, nil, ErrDirectQuote
	}
	result, err := s.gateway.Read(ctx, claims.Target, claims.RequestID)
	if err != nil {
		return nil, nil, err
	}
	if result == nil {
		return nil, nil, ErrDirectQuote
	}
	if q := result.Quote; q != nil && (q.ConnectionID != claims.Target.ConnectionID || q.SKU != claims.Target.SKU) {
		return nil, nil, ErrDirectQuote
	}
	if !misequote.ValidateCodexSelection(claims.Target.SKU, claims.Target.CodexCredits) {
		return nil, nil, ErrDirectQuote
	}
	if q := result.Quote; q != nil {
		if q.SKU == misequote.CodexCustomSKU && (q.CodexCredits != claims.Target.CodexCredits || !q.CodexPricing.Valid() || !claims.Target.CodexPricing.Valid() || *q.CodexPricing != *claims.Target.CodexPricing) {
			return nil, nil, ErrDirectQuote
		}
		// Only the signed, locally validated count is trusted. Supplier quote
		// totals already cover all credits and must never be multiplied by it.
		snapshot := *q
		snapshot.CodexCredits = claims.Target.CodexCredits
		result.Quote = &snapshot
	}
	return &claims, result, nil
}

func directRetail(target ordercontract.DirectTarget, q misequote.Quote) (string, error) {
	cost, err := q.CostCNY()
	if err != nil {
		return "", err
	}
	price, upgrade, err := q.UpgradePrice()
	if err != nil {
		return "", err
	}
	customPrice, custom, err := q.CodexCustomPrice()
	if err != nil {
		return "", err
	}
	if custom {
		price = customPrice
	} else if !upgrade {
		price, err = decimal.NewFromString(target.Retail)
		if err != nil {
			return "", ErrDirectQuote
		}
	}
	if price.LessThan(cost) || !price.GreaterThan(decimal.Zero) {
		return "", ErrDirectQuote
	}
	return price.StringFixed(2), nil
}

func (s *DirectQuoteService) Status(ctx context.Context, userID uint, ticket string) (*ordercontract.DirectQuoteResult, error) {
	claims, status, err := s.read(ctx, userID, ticket)
	if err != nil {
		return nil, err
	}
	result := &ordercontract.DirectQuoteResult{PreparationOnly: claims.Target.PreparationOnly, Status: status.Status, ExpiresAt: claims.ExpiresAt.Time, SKU: claims.Target.SKU, CodexCredits: claims.Target.CodexCredits}
	if status.Status == "declined" {
		result.DeclineCode = status.DeclineCode
	}
	if q := status.Quote; status.Status == "quoted" && q != nil {
		price, err := directRetail(claims.Target, *q)
		if err != nil {
			return nil, err
		}
		result.Amount = price
		result.OriginalAmount = price
		result.DiscountAmount = "0.00"
		if claims.CouponCode != "" {
			preview, err := s.orders.PreviewMiseOrder(misequote.Binding{Quote: *q, UserID: userID, ProductID: claims.Target.ProductID, SKUID: claims.Target.SKUID, Retail: price, CouponCode: claims.CouponCode})
			if err != nil {
				return nil, err
			}
			result.Amount = preview.Amount
			result.DiscountAmount = preview.DiscountAmount
		}
		result.Currency = "CNY"
		result.Title = q.Title
		result.AccountMask = status.AccountMask
		result.EligibilitySummary = status.EligibilitySummary
		result.ExpiresAt = q.ExpiresAt
	}
	return result, nil
}

func (s *DirectQuoteService) Order(ctx context.Context, userID uint, ticket, clientIP string) (*orderdomain.Order, error) {
	claims, status, err := s.read(ctx, userID, ticket)
	if err != nil {
		return nil, err
	}
	q := status.Quote
	if status.Status != "quoted" || q == nil || !q.ExpiresAt.After(time.Now().Add(45*time.Second)) {
		return nil, ErrDirectQuote
	}
	price, err := directRetail(claims.Target, *q)
	if err != nil {
		return nil, err
	}
	target := claims.Target
	target.Retail = price
	binding, err := s.gateway.Bind(target, userID, *q)
	if err != nil {
		return nil, err
	}
	binding.AccountTeamID = claims.AccountTeamID
	binding.CouponCode = claims.CouponCode
	return s.orders.CreateMiseOrder(binding, clientIP)
}

// OrderBatch resolves every ticket to a verified binding and creates one
// parent order with one child per ticket. All tickets must belong to the
// same user and account team; mixed teams are rejected before any write.
func (s *DirectQuoteService) OrderBatch(ctx context.Context, userID uint, tickets []string, clientIP string) (*orderdomain.Order, error) {
	if len(tickets) == 0 || len(tickets) > 10 {
		return nil, ErrDirectQuote
	}
	seen := map[string]bool{}
	bindings := make([]misequote.Binding, 0, len(tickets))
	var accountTeamID uint
	for _, ticket := range tickets {
		if seen[ticket] {
			return nil, ErrDirectQuote
		}
		seen[ticket] = true
		claims, status, err := s.read(ctx, userID, ticket)
		if err != nil {
			return nil, err
		}
		q := status.Quote
		if status.Status != "quoted" || q == nil || !q.ExpiresAt.After(time.Now().Add(45*time.Second)) {
			return nil, ErrDirectQuote
		}
		price, err := directRetail(claims.Target, *q)
		if err != nil {
			return nil, err
		}
		target := claims.Target
		target.Retail = price
		binding, err := s.gateway.Bind(target, userID, *q)
		if err != nil {
			return nil, err
		}
		if len(bindings) == 0 {
			accountTeamID = claims.AccountTeamID
		} else if claims.AccountTeamID != accountTeamID {
			return nil, teamcontract.ErrConflict
		}
		binding.AccountTeamID = claims.AccountTeamID
		binding.CouponCode = ""
		bindings = append(bindings, binding)
	}
	return s.orders.CreateMiseBatchOrder(bindings, clientIP)
}

func (s *DirectQuoteService) SetTeamAccess(teams teamcontract.PurchaseAccess) { s.teams = teams }
