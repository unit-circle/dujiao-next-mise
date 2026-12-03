package misequote

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// DirectQuoteStatus keeps eligibility metadata separate from the persisted
// monetary quote and order binding.
type DirectQuoteStatus struct {
	Status             string
	Quote              *Quote
	AccountMask        string
	EligibilitySummary string
	DeclineCode        string
}

func PublicDeclineCode(code string) string {
	switch code {
	case "quote_session_expired", "quote_session_invalid", "quote_blocked_account_deactivated",
		"quote_blocked_account_ineligible", "quote_blocked_subscription_required", "quote_blocked_region",
		"quote_blocked_offer", "quote_blocked_product", "quote_expired", "invalid_quote_inputs",
		"quote_billing_name_invalid":
		return code
	default:
		return ""
	}
}

func PublicAccountMask(value string) string {
	value = publicEligibilityText(value, 80)
	account, _, _ := strings.Cut(value, "@")
	if !strings.ContainsAny(account, "*•●…") {
		return ""
	}
	return value
}

func PublicEligibilitySummary(value string) string {
	value = publicEligibilityText(value, 320)
	if strings.Contains(value, "@") {
		return ""
	}
	return value
}

func publicEligibilityText(value string, limit int) string {
	value = strings.TrimSpace(value)
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > limit || strings.ContainsAny(value, "<>{}") {
		return ""
	}
	if strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
	}) {
		return ""
	}
	lower := strings.ToLower(value)
	for _, marker := range []string{"://", "bearer ", "access_token", "refresh_token", "cookie=", "eyj"} {
		if strings.Contains(lower, marker) {
			return ""
		}
	}
	return value
}
