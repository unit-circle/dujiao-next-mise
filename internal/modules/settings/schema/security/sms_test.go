package settingssecurity

import (
	"github.com/dujiao-next/internal/shared/jsonmap"
	"testing"
)

func TestSMSCannotBeEnabledWithoutProviderIntegration(t *testing.T) {
	for _, v := range []jsonmap.JSON{{"enabled": true}, {"enabled": true, "provider": "arbitrary", "secret": "not-to-be-stored"}} {
		n := NormalizeSMSVerification(v)
		if ValidateSMSVerification(n) == nil {
			t.Fatal("unconnected SMS provider was enabled")
		}
		if _, ok := n["secret"]; ok {
			t.Fatal("unexpected credentials persisted")
		}
	}
	if err := ValidateSMSVerification(NormalizeSMSVerification(nil)); err != nil {
		t.Fatal(err)
	}
}
