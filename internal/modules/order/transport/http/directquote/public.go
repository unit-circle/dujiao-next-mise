package directquotehttp

import (
	"regexp"
	"strings"

	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	"github.com/dujiao-next/internal/shared/misequote"
)

var publicFieldKey = regexp.MustCompile("^[a-z][a-z0-9_]{0,31}$")

// Provider-supplied free text cannot be used as a navigation target.
func publicText(value string) string {
	if misequote.HasPrivateMetadata(value) || strings.Contains(value, "//") || strings.ContainsAny(value, "<>") {
		return ""
	}
	return value
}

func publicFields(fields []ordercontract.QuoteField) ([]ordercontract.QuoteField, bool) {
	if !ordercontract.ValidQuoteFields(fields) {
		return nil, false
	}
	out := make([]ordercontract.QuoteField, 0, len(fields))
	for _, f := range fields {
		if !publicFieldKey.MatchString(f.Key) || publicText(f.Key) == "" {
			return nil, false
		}
		for _, v := range f.Options {
			if publicText(v) != v {
				return nil, false
			}
		}
		f.Label = publicText(f.Label)
		if f.Label == "" {
			f.Label = f.Key
		}
		f.Description = publicText(f.Description)
		f.Control = publicText(f.Control)
		if publicText(f.DefaultValue) != f.DefaultValue {
			return nil, false
		}
		for _, label := range f.OptionLabels {
			if publicText(label) != label {
				return nil, false
			}
		}
		if f.ShowWhen != nil && publicText(f.ShowWhen.Value) != f.ShowWhen.Value {
			return nil, false
		}
		switch f.Type {
		case "", "text", "credential", "select", "integer_step":
		default:
			return nil, false
		}
		out = append(out, f)
	}
	return out, true
}

func publicQuote(r *ordercontract.DirectQuoteResult) *ordercontract.DirectQuoteResult {
	if r == nil {
		return nil
	}
	out := &ordercontract.DirectQuoteResult{Ticket: r.Ticket, ExpiresAt: r.ExpiresAt, CodexCredits: r.CodexCredits}
	switch r.Status {
	case "quoted":
		out.Amount = r.Amount
		out.OriginalAmount = r.OriginalAmount
		out.DiscountAmount = r.DiscountAmount
		out.Currency = "CNY"
		out.AccountMask = misequote.PublicAccountMask(publicText(r.AccountMask))
		out.EligibilitySummary = misequote.PublicEligibilitySummary(publicText(r.EligibilitySummary))
	case "declined":
		out.DeclineCode = misequote.PublicDeclineCode(r.DeclineCode)
	case "expired", "pending":
	default:
		return nil
	}
	out.Status = r.Status
	return out
}

func publicUpdate(v *ordercontract.DirectInputUpdate) *ordercontract.DirectInputUpdate {
	if v == nil || !publicFieldKey.MatchString(v.FieldKey) || publicText(v.FieldKey) == "" {
		return nil
	}
	return &ordercontract.DirectInputUpdate{FieldKey: v.FieldKey, Label: publicText(v.Label), Hint: publicText(v.Hint)}
}

func publicDelivery(r *ordercontract.DirectDelivery) *ordercontract.DirectDelivery {
	if r == nil || !r.Available {
		return &ordercontract.DirectDelivery{}
	}
	out := &ordercontract.DirectDelivery{Available: true, Status: r.Status}
	switch r.Status {
	case "PENDING", "WAITING":
		out.NeedsInput = publicUpdate(r.NeedsInput)
		out.InputUpdate = publicUpdate(r.InputUpdate)
	case "DELIVERED", "RELEASED", "REFUNDED":
	default:
		return &ordercontract.DirectDelivery{}
	}
	return out
}
