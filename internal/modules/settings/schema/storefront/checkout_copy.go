package settingsstorefront

import (
	"fmt"
	"unicode/utf8"

	"github.com/dujiao-next/internal/shared/jsonmap"
)

const DirectCheckoutCopyKey = "direct_checkout_copy"

// Only presentation copy belongs here; product, payment and delivery inputs are
// deliberately not part of this setting.
var directCheckoutCopyFields = map[string]int{
	"title": 100, "intro": 1000, "backToProduct": 100,
	"stepInfo": 100, "stepPayment": 100, "stepComplete": 100,
	"deliveryTopNote": 1000,
	"deliveryInfo":    100, "orderSummary": 100, "deliveryAfterPayment": 300,
	"requestQuote": 100, "confirmPay": 100, "quantity": 100,
}

func ValidateDirectCheckoutCopy(value jsonmap.JSON) error {
	for locale, raw := range value {
		if locale != "zh-CN" && locale != "zh-TW" && locale != "en-US" {
			return fmt.Errorf("unsupported checkout copy locale: %s", locale)
		}
		fields, ok := raw.(map[string]interface{})
		if !ok {
			return fmt.Errorf("checkout copy %s must be an object", locale)
		}
		for name, rawText := range fields {
			limit, exists := directCheckoutCopyFields[name]
			text, isText := rawText.(string)
			if !exists || !isText || !utf8.ValidString(text) || utf8.RuneCountInString(text) > limit {
				return fmt.Errorf("invalid checkout copy field: %s.%s", locale, name)
			}
		}
	}
	return nil
}
