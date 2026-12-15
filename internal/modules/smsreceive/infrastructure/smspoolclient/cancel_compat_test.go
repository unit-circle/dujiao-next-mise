package smspoolclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLegacyCancelRequiresIndependentStatusProof(t *testing.T) {
	for _, tc := range []struct{ status, want string }{{`{"status":6}`, "refunded"}, {`{"status":3,"sms":"123456"}`, "archived"}, {`{"status":1}`, ""}, {`{"status":5}`, ""}, {`{"success":1}`, ""}} {
		checks := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/sms/cancel":
				w.Write([]byte(`{"success":1,"message":"cancelled"}`))
			case "/sms/check":
				checks++
				w.Write([]byte(tc.status))
			default:
				t.Error("unexpected mutation", r.URL.Path)
			}
		}))
		c := New("fixture")
		c.baseURL = server.URL
		result, err := c.Cancel(context.Background(), "fixture-order")
		server.Close()
		if result != tc.want || (err == nil) != (tc.want != "") || checks != 1 {
			t.Fatal(tc, result, err, checks)
		}
	}
}
