package contract

import (
	"context"
	"time"

	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/misequote"
)

type QuoteField struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Description string   `json:"description,omitempty"`
	Type        string   `json:"type,omitempty"`
	Control     string   `json:"control,omitempty"`
	Options     []string `json:"options,omitempty"`
	Min         int      `json:"min,omitempty"`
	Max         int      `json:"max,omitempty"`
	Step        int      `json:"step,omitempty"`
	MaxLength   int      `json:"maxLength,omitempty"`
	Optional    bool     `json:"optional,omitempty"`
}
type DirectTarget struct {
	CodexPricing *misequote.CodexPricing `json:"codex_pricing,omitempty"`
	CodexCredits int                     `json:"codex_credits_quantity,omitempty"`
	ConnectionID uint                    `json:"connection_id"`
	ProductID    uint                    `json:"product_id"`
	SKUID        uint                    `json:"sku_id"`
	SKU          string                  `json:"sku"`
	Retail       string                  `json:"retail"`
	Fields       []QuoteField            `json:"fields"`
}
type DirectQuoteInput struct {
	AccountTeamID uint              `json:"account_team_id,omitempty"`
	SKUCode       string            `json:"sku_code"`
	UpgradeTier   string            `json:"upgrade_tier"`
	Inputs        map[string]string `json:"inputs"`
	Consent       bool              `json:"consent"`
}
type DirectQuoteResult struct {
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
	CreateMiseOrder(binding misequote.Binding, clientIP string) (*orderdomain.Order, error)
}
type DirectQuotes interface {
	Describe(ctx context.Context, code, tier string) (DirectTarget, error)
	Create(ctx context.Context, userID uint, input DirectQuoteInput) (*DirectQuoteResult, error)
	Status(ctx context.Context, userID uint, ticket string) (*DirectQuoteResult, error)
	Order(ctx context.Context, userID uint, ticket, clientIP string) (*orderdomain.Order, error)
	Delivery(ctx context.Context, userID uint, orderNo string) (*DirectDelivery, error)
	UpdateInput(ctx context.Context, userID uint, orderNo, field, value string, consent bool) (*DirectDelivery, error)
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
}
type DirectOrderGateway interface {
	Delivery(ctx context.Context, userID uint, orderNo string) (*DirectDelivery, error)
	UpdateInput(ctx context.Context, userID uint, orderNo, field, value string) (*DirectDelivery, error)
}
