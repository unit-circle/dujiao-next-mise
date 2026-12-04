package contract

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestParseEntitlementSpecAcceptsLegacyAndNumericPositiveIntegers(t *testing.T) {
	for _, value := range []any{1, int64(1), float64(1), json.Number("1"), "1", 1000000, "1000000"} {
		for _, mode := range []string{"direct", "card"} {
			u, m, present, err := ParseEntitlementSpec(map[string]any{"sms_receive_uses": value, "sms_receive_mode": mode, "region": "unrelated"})
			if err != nil || !present || u < 1 || u > 1000000 || m != mode {
				t.Fatalf("%#v/%s => %d/%s/%v %v", value, mode, u, m, present, err)
			}
		}
	}
	for _, raw := range []any{nil, map[string]any{}, map[string]any{"region": "PH"}} {
		if u, m, present, err := ParseEntitlementSpec(raw); u != 0 || m != "" || present || err != nil {
			t.Fatalf("ordinary spec %#v changed: %v", raw, err)
		}
	}
}

func TestParseEntitlementSpecRejectsInvalidOrIncompleteEntitlements(t *testing.T) {
	for _, value := range []any{0, -1, 1.5, 1000001, true, nil, "", "0", "-1", "+1", "1.5", "1e2", " 1", "1 ", "1000001", "99999999999999999999999", "１", json.Number("1e2"), json.Number("1.0")} {
		if _, _, present, err := ParseEntitlementSpec(map[string]any{"sms_receive_uses": value, "sms_receive_mode": "direct"}); !present || !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted uses %#v: present=%v err=%v", value, present, err)
		}
	}
	for _, raw := range []map[string]any{{"sms_receive_uses": 1}, {"sms_receive_mode": "direct"}, {"sms_receive_uses": 1, "sms_receive_mode": "DIRECT"}, {"sms_receive_uses": 1, "sms_receive_mode": "unknown"}, {"sms_receive_uses": 1, "sms_receive_mode": nil}, {"sms_receive_uses": 1, "sms_receive_mode": 1}} {
		if _, _, present, err := ParseEntitlementSpec(raw); !present || !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted incomplete spec %#v: %v", raw, err)
		}
	}
}
