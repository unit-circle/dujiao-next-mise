package settingssecurity

import (
	"errors"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"strings"
)

const SMSVerificationKey = "sms_verification_config"

// SMS integration is deliberately dormant until a provider is configured and
// its delivery/verification adapter has been tested. This stores setup metadata
// only, never provider credentials or customer phone numbers.
func NormalizeSMSVerification(v jsonmap.JSON) jsonmap.JSON {
	out := jsonmap.JSON{"enabled": false, "provider": "", "sender": "", "template_id": "", "region": ""}
	if enabled, ok := v["enabled"].(bool); ok {
		out["enabled"] = enabled
	}
	for _, key := range []string{"provider", "sender", "template_id", "region"} {
		value, _ := v[key].(string)
		value = strings.TrimSpace(value)
		if len([]rune(value)) > 128 {
			value = string([]rune(value)[:128])
		}
		out[key] = value
	}
	return out
}

func ValidateSMSVerification(v jsonmap.JSON) error {
	if enabled, _ := v["enabled"].(bool); enabled {
		return errors.New("SMS provider is not connected")
	}
	return nil
}
