package sms688client

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// SMS688 exposes Unix seconds; its own client also accepts numeric strings.
// Null and zero mean no deadline. Other formats must not invent a deadline.
type unixTime struct {
	value   *time.Time
	present bool
	null    bool
}

func (v *unixTime) UnmarshalJSON(data []byte) error {
	v.value = nil
	v.present = true
	text := strings.TrimSpace(string(data))
	v.null = text == "null"
	if text == "null" {
		return nil
	}
	if strings.HasPrefix(text, `"`) {
		if err := json.Unmarshal(data, &text); err != nil {
			return errors.New("invalid timestamp")
		}
		text = strings.TrimSpace(text)
	}
	if text == "" {
		return nil
	}
	seconds, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 || seconds > 253402300799 {
		return errors.New("invalid timestamp")
	}
	if seconds == 0 {
		return nil
	}
	whole, fraction := math.Modf(seconds)
	parsed := time.Unix(int64(whole), int64(fraction*float64(time.Second))).UTC()
	v.value = &parsed
	return nil
}

type nonNegativeInt int

func (v *nonNegativeInt) UnmarshalJSON(data []byte) error {
	text := strings.TrimSpace(string(data))
	if strings.HasPrefix(text, `"`) {
		if err := json.Unmarshal(data, &text); err != nil {
			return errors.New("invalid count")
		}
	}
	n, err := strconv.ParseInt(text, 10, strconv.IntSize)
	if err != nil || n < 0 {
		return errors.New("invalid count")
	}
	*v = nonNegativeInt(n)
	return nil
}

func intPointer(v *nonNegativeInt) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

type accountResponse struct {
	OK            *bool           `json:"ok"`
	AvailableUses *nonNegativeInt `json:"available_uses"`
	RemainingUses *nonNegativeInt `json:"remaining_uses"`
	ReservedUses  *nonNegativeInt `json:"reserved_uses"`
}

type leaseResponse struct {
	OK    *bool      `json:"ok"`
	Lease *wireLease `json:"lease"`
}

type wireLease struct {
	JobID               string   `json:"job_id"`
	Status              string   `json:"status"`
	Phone               string   `json:"phone"`
	PhoneReady          bool     `json:"phone_ready"`
	SMSCode             *string  `json:"sms_code"`
	ExpiresAt           unixTime `json:"expires_at"`
	CodeReceivedAt      unixTime `json:"code_received_at"`
	QuotaCharged        *bool    `json:"quota_charged"`
	Pending             *bool    `json:"pending"`
	CanChange           *bool    `json:"can_change"`
	CanRelease          *bool    `json:"can_release"`
	ExecutionGeneration *int64   `json:"execution_generation"`
	LeaseGeneration     *int64   `json:"lease_generation"`
}

// Reject duplicate keys as well as trailing JSON: a contradictory charge flag
// must not be silently accepted by encoding/json's last-key-wins behavior.
func decodeResponse(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := validateJSONValue(decoder, 0); err != nil {
		return err
	}
	if _, err := decoder.Token(); err == nil {
		return errors.New("trailing JSON")
	} else if !errors.Is(err, io.EOF) {
		return errors.New("invalid JSON")
	}
	return json.Unmarshal(data, target)
}

func validateJSONValue(decoder *json.Decoder, depth int) error {
	if depth > 32 {
		return errors.New("JSON too deep")
	}
	token, err := decoder.Token()
	if err != nil {
		return errors.New("invalid JSON")
	}
	delim, compound := token.(json.Delim)
	if !compound {
		return nil
	}
	switch delim {
	case '{':
		keys := make(map[string]struct{})
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return errors.New("invalid JSON")
			}
			name, ok := key.(string)
			if !ok {
				return errors.New("invalid JSON")
			}
			// encoding/json matches struct names without case sensitivity.
			name = strings.ToLower(name)
			if _, duplicate := keys[name]; duplicate {
				return errors.New("duplicate JSON key")
			}
			keys[name] = struct{}{}
			if err := validateJSONValue(decoder, depth+1); err != nil {
				return err
			}
		}
	case '[':
		for decoder.More() {
			if err := validateJSONValue(decoder, depth+1); err != nil {
				return err
			}
		}
	default:
		return errors.New("invalid JSON")
	}
	_, err = decoder.Token()
	return err
}
