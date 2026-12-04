package contract

import (
	"encoding/json"
	"strconv"
)

// ParseEntitlementSpec reads catalog or immutable order spec_values. Older
// editors stored numeric values as strings. Accept both representations without
// truncating fractions, accepting signs, or deriving history from a live offer.
// present distinguishes an ordinary SKU from a malformed SMS entitlement.
func ParseEntitlementSpec(raw any) (uses int, mode string, present bool, err error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return 0, "", false, ErrInvalid
	}
	var spec map[string]json.RawMessage
	if json.Unmarshal(b, &spec) != nil {
		return 0, "", false, ErrInvalid
	}
	u, hasUses := spec["sms_receive_uses"]
	m, hasMode := spec["sms_receive_mode"]
	if !hasUses && !hasMode {
		return 0, "", false, nil
	}
	if !hasUses || !hasMode || json.Unmarshal(m, &mode) != nil || (mode != "direct" && mode != "card") {
		return 0, "", true, ErrInvalid
	}
	digits := string(u)
	if len(u) > 0 && u[0] == '"' {
		if json.Unmarshal(u, &digits) != nil {
			return 0, "", true, ErrInvalid
		}
	}
	if len(digits) == 0 || len(digits) > 7 {
		return 0, "", true, ErrInvalid
	}
	for _, digit := range digits {
		if digit < '0' || digit > '9' {
			return 0, "", true, ErrInvalid
		}
	}
	n, err := strconv.ParseUint(digits, 10, 32)
	if err != nil || n == 0 || n > 1000000 {
		return 0, "", true, ErrInvalid
	}
	return int(n), mode, true, nil
}
