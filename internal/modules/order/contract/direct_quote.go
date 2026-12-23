package contract

import (
	"context"
	"regexp"
	"slices"
	"time"

	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/misequote"
)

type QuoteField struct {
	Key          string               `json:"key"`
	Label        string               `json:"label"`
	Description  string               `json:"description,omitempty"`
	Type         string               `json:"type,omitempty"`
	Control      string               `json:"control,omitempty"`
	Options      []string             `json:"options,omitempty"`
	Min          int                  `json:"min,omitempty"`
	Max          int                  `json:"max,omitempty"`
	Step         int                  `json:"step,omitempty"`
	MaxLength    int                  `json:"maxLength,omitempty"`
	Optional     bool                 `json:"optional,omitempty"`
	DefaultValue string               `json:"defaultValue,omitempty"`
	ShowWhen     *QuoteFieldCondition `json:"showWhen,omitempty"`
	OptionLabels []string             `json:"optionLabels,omitempty"`
}

type QuoteFieldCondition struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}
type DirectTarget struct {
	PreparationOnly bool                    `json:"preparation_only,omitempty"`
	CodexPricing    *misequote.CodexPricing `json:"codex_pricing,omitempty"`
	CodexCredits    int                     `json:"codex_credits_quantity,omitempty"`
	ConnectionID    uint                    `json:"connection_id"`
	ProductID       uint                    `json:"product_id"`
	SKUID           uint                    `json:"sku_id"`
	SKU             string                  `json:"sku"`
	Retail          string                  `json:"retail"`
	Fields          []QuoteField            `json:"fields"`
}
type DirectQuoteInput struct {
	CouponCode    string            `json:"coupon_code,omitempty"`
	AccountTeamID uint              `json:"account_team_id,omitempty"`
	SKUCode       string            `json:"sku_code"`
	UpgradeTier   string            `json:"upgrade_tier"`
	Inputs        map[string]string `json:"inputs"`
	Consent       bool              `json:"consent"`
}
type DirectQuoteResult struct {
	PreparationOnly    bool      `json:"preparation_only,omitempty"`
	OriginalAmount     string    `json:"original_amount,omitempty"`
	DiscountAmount     string    `json:"discount_amount,omitempty"`
	SKU                string    `json:"sku,omitempty"`
	CodexCredits       int       `json:"codex_credits_quantity,omitempty"`
	Ticket             string    `json:"ticket,omitempty"`
	Status             string    `json:"status"`
	Title              string    `json:"title,omitempty"`
	Amount             string    `json:"amount,omitempty"`
	Currency           string    `json:"currency,omitempty"`
	ExpiresAt          time.Time `json:"expires_at"`
	AccountMask        string    `json:"account_mask,omitempty"`
	EligibilitySummary string    `json:"eligibility_summary,omitempty"`
	DeclineCode        string    `json:"decline_code,omitempty"`
}

type DirectQuoteGateway interface {
	Resolve(ctx context.Context, code, tier string) (DirectTarget, error)
	Start(ctx context.Context, target DirectTarget, inputs map[string]string) (string, time.Time, error)
	Read(ctx context.Context, target DirectTarget, requestID string) (*misequote.DirectQuoteStatus, error)
	Bind(target DirectTarget, userID uint, quote misequote.Quote) (misequote.Binding, error)
}
type DirectOrderCreator interface {
	PreviewMiseOrder(binding misequote.Binding) (*DirectQuoteResult, error)
	CreateMiseOrder(binding misequote.Binding, clientIP string) (*orderdomain.Order, error)
	CreateMiseBatchOrder(bindings []misequote.Binding, clientIP string) (*orderdomain.Order, error)
}
type DirectQuotes interface {
	Describe(ctx context.Context, code, tier string) (DirectTarget, error)
	Create(ctx context.Context, userID uint, input DirectQuoteInput) (*DirectQuoteResult, error)
	Status(ctx context.Context, userID uint, ticket string) (*DirectQuoteResult, error)
	Order(ctx context.Context, userID uint, ticket, clientIP string) (*orderdomain.Order, error)
	OrderBatch(ctx context.Context, userID uint, tickets []string, clientIP string) (*orderdomain.Order, error)
	Delivery(ctx context.Context, userID uint, orderNo string) (*DirectDelivery, error)
	UpdateInput(ctx context.Context, userID uint, orderNo, field, value string, consent bool) (*DirectDelivery, error)
}

type DirectBatchOrderInput struct {
	Tickets []string `json:"tickets"`
}

type DirectInputUpdate struct {
	FieldKey string `json:"fieldKey"`
	Label    string `json:"label,omitempty"`
	Hint     string `json:"hint,omitempty"`
	Reason   string `json:"reason,omitempty"`
}
type DirectDelivery struct {
	Available   bool               `json:"available"`
	Status      string             `json:"status,omitempty"`
	NeedsInput  *DirectInputUpdate `json:"needsInput,omitempty"`
	InputUpdate *DirectInputUpdate `json:"inputUpdate,omitempty"`
	Children    []DirectChildDelivery `json:"children,omitempty"`
}

// DirectChildDelivery is the per-child status inside a batch direct order.
type DirectChildDelivery struct {
	OrderNo     string             `json:"order_no"`
	Available   bool               `json:"available"`
	Status      string             `json:"status,omitempty"`
	NeedsInput  *DirectInputUpdate `json:"needsInput,omitempty"`
	InputUpdate *DirectInputUpdate `json:"inputUpdate,omitempty"`
}
type DirectOrderGateway interface {
	Delivery(ctx context.Context, userID uint, orderNo string) (*DirectDelivery, error)
	UpdateInput(ctx context.Context, userID uint, orderNo, field, value string) (*DirectDelivery, error)
}

var quoteFieldKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// ValidQuoteFields rejects ambiguous schemas before conditional validation.
func ValidQuoteFields(fields []QuoteField) bool {
	if len(fields) == 0 || len(fields) > 24 {
		return false
	}
	byKey := make(map[string]QuoteField, len(fields))
	for _, f := range fields {
		if !quoteFieldKey.MatchString(f.Key) {
			return false
		}
		if _, exists := byKey[f.Key]; exists {
			return false
		}
		switch f.Type {
		case "", "text", "credential", "select", "integer_step":
		default:
			return false
		}
		if f.DefaultValue != "" && (f.Type != "select" || !slices.Contains(f.Options, f.DefaultValue)) {
			return false
		}
		if len(f.OptionLabels) != 0 && len(f.OptionLabels) != len(f.Options) {
			return false
		}
		byKey[f.Key] = f
	}
	for _, f := range fields {
		seen := map[string]bool{f.Key: true}
		for c := f.ShowWhen; c != nil; {
			parent, exists := byKey[c.Key]
			if !exists || seen[c.Key] || parent.Type != "select" || !slices.Contains(parent.Options, c.Value) {
				return false
			}
			seen[c.Key] = true
			c = parent.ShowWhen
		}
	}
	return true
}

// QuoteFieldVisible requires every ancestor condition to be active.
// Call only after ValidQuoteFields has checked references and cycles.
func QuoteFieldVisible(field QuoteField, fields []QuoteField, values map[string]string) bool {
	if field.ShowWhen == nil {
		return true
	}
	for _, parent := range fields {
		if parent.Key == field.ShowWhen.Key {
			return values[parent.Key] == field.ShowWhen.Value && QuoteFieldVisible(parent, fields, values)
		}
	}
	return false
}
