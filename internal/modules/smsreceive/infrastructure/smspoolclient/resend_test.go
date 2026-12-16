package smspoolclient

import (
	"context"
	"errors"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResendWire(t *testing.T) {
	for _, tc := range []struct {
		path, body, expected string
		code                 int
		reject               bool
	}{
		{"check_resend", `{"success":1,"resendCost":0,"resends":2}`, "0", 200, false},
		{"check_resend", `{"success":1,"resendCost":"0.12"}`, "0.12", 200, false},
		{"check_resend", `{"success":1}`, "", 200, false},
		{"check_resend", `{"success":1,"resendCost":-1}`, "", 200, false},
		{"check_resend", `{"success":0}`, "", 404, true},
		{"resend", `{"success":1,"order_id":"second","charge":0.1}`, "second:0.1", 200, false},
		{"resend", `{"success":1,"resend":0}`, "first:", 200, false},
		{"resend", `{"success":0}`, "", 400, true},
		{"resend", `{"success":0}`, "", 500, false},
		{"resend", `{"success":1}`, "", 200, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" || r.URL.Path != "/sms/"+tc.path || r.Header.Get("Authorization") != "Bearer fixture" || r.PostFormValue("orderid") != "first" || len(r.PostForm) != 1 {
				t.Error("invalid request")
			}
			w.WriteHeader(tc.code)
			w.Write([]byte(tc.body))
		}))
		c := New("fixture")
		c.baseURL = server.URL
		var got string
		var err error
		if tc.path == "check_resend" {
			got, err = c.CheckResend(context.Background(), "first")
		} else {
			var v *contract.ResendResult
			v, err = c.Resend(context.Background(), "first")
			if v != nil {
				got = v.ID + ":" + v.ChargeUSD
			}
		}
		server.Close()
		if got != tc.expected || (err == nil) != (tc.expected != "") || errors.Is(err, contract.ErrConflict) != tc.reject {
			t.Fatalf("case %v: %q %v", tc, got, err)
		}
	}
}
