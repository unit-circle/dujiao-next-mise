package sms688client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dujiao-next/internal/modules/smsreceive/contract"
)

const testKey = "test-only-not-a-real-key"

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := New(testKey)
	// The production constructor exposes no origin override. Tests alone use
	// a loopback server so no request can allocate a real provider number.
	client.origin = server.URL
	return client
}

func providerError(t *testing.T, err error, code string) *contract.ProviderError {
	t.Helper()
	var target *contract.ProviderError
	if !errors.As(err, &target) || target.Code != code {
		t.Fatalf("wanted safe provider error %q, got %#v", code, err)
	}
	return target
}

func TestNewUsesOnlyTrustedOrigin(t *testing.T) {
	client := New(testKey)
	if client.origin != "https://cdk.sms688.cc" || client.client.Timeout != 15*time.Second {
		t.Fatal("production origin or timeout changed")
	}
}

func TestCreateAndRetryPreserveIdempotencyAndHaveNoBody(t *testing.T) {
	var calls atomic.Int32
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != apiPath+"/leases" || r.URL.RawQuery != "" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer "+testKey || r.Header.Get("Idempotency-Key") != "order-123-attempt-1" {
			t.Error("credential or stable key was not sent in headers")
		}
		body, _ := io.ReadAll(r.Body)
		if len(body) != 0 || r.ContentLength != 0 {
			t.Error("the provider create contract must receive no body")
		}
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, `{"ok":true,"lease":{"job_id":"job-123","status":"queued"},"idempotent":true}`)
	})
	for range 2 {
		lease, err := client.Create(context.Background(), "order-123-attempt-1")
		if err != nil {
			t.Fatal(err)
		}
		if lease.JobID != "job-123" || !lease.Pending || lease.PhoneReady || lease.QuotaCharged != nil || lease.RetryAfterSeconds != 2 {
			t.Fatalf("async response lost its pending/unknown fields: %#v", lease)
		}
	}
	if calls.Load() != 2 {
		t.Fatal("the client performed hidden retries")
	}
}

func TestGetPreservesChargeEvidenceAndUnixSeconds(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != apiPath+"/leases/job-123" || r.Header.Get("Idempotency-Key") != "" {
			t.Error("incorrect GET request")
		}
		fmt.Fprint(w, `{"lease":{"job_id":"job-123","status":"code_received","phone":"+12025550123","phone_ready":true,"sms_code":"012345","expires_at":"1796428800.5","code_received_at":1796428700,"quota_charged":true,"can_change":false,"can_release":false,"execution_generation":4,"lease_generation":2}}`)
	})
	lease, err := client.Get(context.Background(), "job-123")
	if err != nil {
		t.Fatal(err)
	}
	if lease.SMSCode != "012345" || lease.PhoneNumber != "+12025550123" || !lease.PhoneReady || lease.QuotaCharged == nil || !*lease.QuotaCharged {
		t.Fatalf("charge/code evidence changed: %#v", lease)
	}
	if lease.ExpiresAt == nil || !lease.ExpiresAt.Equal(time.Unix(1796428800, 500000000)) || lease.CodeReceivedAt == nil || lease.CodeReceivedAt.Unix() != 1796428700 {
		t.Fatal("Unix seconds or numeric-string precision was lost")
	}
	if lease.CanChange == nil || *lease.CanChange || lease.CanRelease == nil || *lease.CanRelease || lease.ExecutionGeneration == nil || *lease.ExecutionGeneration != 4 || lease.LeaseGeneration == nil || *lease.LeaseGeneration != 2 {
		t.Fatal("control guards were lost")
	}
}

func TestCreateRetainsJobIDFromDocumentedMinimalAcceptedReceipt(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, `{"lease":{"job_id":"job-minimal"},"idempotent":false}`)
	})
	lease, err := client.Create(context.Background(), "stable-create-key")
	if err != nil {
		t.Fatal(err)
	}
	if lease.JobID != "job-minimal" || !lease.Pending || lease.PhoneReady || lease.QuotaCharged != nil || lease.SettlementFinal {
		t.Fatalf("minimal acknowledgement lost job ID or claimed readiness: %+v", lease)
	}
}

func TestControlIsAsynchronousAndSendsBothGenerations(t *testing.T) {
	for _, action := range []string{"change", "release"} {
		t.Run(action, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != apiPath+"/leases/job-1/"+action || r.Header.Get("Idempotency-Key") != "stable-control-key" {
					t.Error("incorrect control request")
				}
				if r.Header.Get("X-Execution-Generation") != "7" || r.Header.Get("X-Phone-Lease-Generation") != "3" {
					t.Error("missing generation guards")
				}
				w.WriteHeader(http.StatusAccepted)
				fmt.Fprint(w, `{"lease":{"job_id":"job-1","status":"waiting_code","pending":false,"quota_charged":false}}`)
			})
			execution, phone := int64(7), int64(3)
			control := contract.ControlRequest{ExecutionGeneration: &execution, LeaseGeneration: &phone}
			var lease *contract.ProviderLease
			var err error
			if action == "change" {
				lease, err = client.Change(context.Background(), "job-1", "stable-control-key", control)
			} else {
				lease, err = client.Release(context.Background(), "job-1", "stable-control-key", control)
			}
			if err != nil || !lease.Pending || lease.SettlementFinal {
				t.Fatalf("202 was mistaken for a final settlement: %#v, %v", lease, err)
			}
		})
	}
}

func TestIncompleteTerminalReceiptIsNotFinalSettlement(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"lease":{"job_id":"job-1","status":"cancelled","quota_charged":false,"settlement_final":true,"expires_at":null}}`)
	})
	lease, err := client.Get(context.Background(), "job-1")
	if err != nil || lease.SettlementFinal || lease.ExpiresAt != nil || lease.QuotaCharged == nil || *lease.QuotaCharged {
		t.Fatalf("undocumented settlement field was trusted: %#v, %v", lease, err)
	}
}

func TestOnlyConfirmedUnusedTerminalGETSettlesReservation(t *testing.T) {
	tests := []struct {
		name      string
		method    string
		status    int
		mutate    func(map[string]any)
		wantFinal bool
		wantError bool
	}{
		{name: "cancelled-confirmed", wantFinal: true},
		{name: "error-confirmed", mutate: func(m map[string]any) { m["status"] = "error" }, wantFinal: true},
		{name: "running-is-not-final", mutate: func(m map[string]any) { m["status"] = "running" }},
		{name: "complete-is-not-unused", mutate: func(m map[string]any) { m["status"] = "complete" }},
		{name: "unknown-expired-status", mutate: func(m map[string]any) { m["status"] = "expired" }},
		{name: "http-202-is-not-final", status: http.StatusAccepted},
		{name: "release-202-is-not-final", method: http.MethodPost, status: http.StatusAccepted},
		{name: "release-200-still-requires-get", method: http.MethodPost},
		{name: "pending-control", mutate: func(m map[string]any) { m["pending"] = true }},
		{name: "missing-pending", mutate: func(m map[string]any) { delete(m, "pending") }},
		{name: "null-pending", mutate: func(m map[string]any) { m["pending"] = nil }},
		{name: "charged", mutate: func(m map[string]any) { m["quota_charged"] = true }},
		{name: "missing-charge-evidence", mutate: func(m map[string]any) { delete(m, "quota_charged") }},
		{name: "unknown-charge", mutate: func(m map[string]any) { m["quota_charged"] = nil }},
		{name: "late-code", mutate: func(m map[string]any) { m["sms_code"] = "012345" }},
		{name: "receipt-without-code", mutate: func(m map[string]any) { m["code_received_at"] = 1796428700 }},
		{name: "missing-code-field", mutate: func(m map[string]any) { delete(m, "sms_code") }},
		{name: "null-code-field", mutate: func(m map[string]any) { m["sms_code"] = nil }},
		{name: "missing-receipt-field", mutate: func(m map[string]any) { delete(m, "code_received_at") }},
		{name: "changeable-terminal-is-contradictory", mutate: func(m map[string]any) { m["can_change"] = true }, wantError: true},
		{name: "releasable-terminal-is-contradictory", mutate: func(m map[string]any) { m["can_release"] = true }, wantError: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wire := map[string]any{"job_id": "job-1", "status": "cancelled", "pending": false, "quota_charged": false, "sms_code": "", "code_received_at": nil, "can_change": false, "can_release": false}
			if tt.mutate != nil {
				tt.mutate(wire)
			}
			client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				status := tt.status
				if status == 0 {
					status = http.StatusOK
				}
				w.WriteHeader(status)
				if err := json.NewEncoder(w).Encode(map[string]any{"lease": wire}); err != nil {
					t.Error(err)
				}
			})
			var lease *contract.ProviderLease
			var err error
			if tt.method == http.MethodPost {
				lease, err = client.Release(context.Background(), "job-1", "stable-release-key", contract.ControlRequest{})
			} else {
				lease, err = client.Get(context.Background(), "job-1")
			}
			if tt.wantError {
				providerError(t, err, "invalid_response")
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if lease.SettlementFinal != tt.wantFinal {
				t.Fatalf("final = %t, want %t; lease = %+v", lease.SettlementFinal, tt.wantFinal, lease)
			}
		})
	}
}

func TestCancelledReceiptOverridesOnlyProvenLegacyPending(t *testing.T) {
	tests := []struct {
		name      string
		method    string
		status    int
		mutate    func(map[string]any)
		wantFinal bool
		wantError bool
	}{
		{name: "observed-cancelled-pending-with-zero-lease-generation", wantFinal: true},
		{name: "error-pending-is-not-final", mutate: func(m map[string]any) { m["status"] = "error" }},
		{name: "waiting-is-not-final", mutate: func(m map[string]any) { m["status"] = "waiting_code" }},
		{name: "complete-is-not-unused", mutate: func(m map[string]any) { m["status"] = "complete" }},
		{name: "get-202-is-not-final", status: http.StatusAccepted},
		{name: "post-202-is-not-final", method: http.MethodPost, status: http.StatusAccepted},
		{name: "post-200-is-not-final", method: http.MethodPost},
		{name: "charged", mutate: func(m map[string]any) { m["quota_charged"] = true }},
		{name: "charge-missing", mutate: func(m map[string]any) { delete(m, "quota_charged") }},
		{name: "charge-null", mutate: func(m map[string]any) { m["quota_charged"] = nil }},
		{name: "late-code", mutate: func(m map[string]any) { m["sms_code"] = "123456" }},
		{name: "code-missing", mutate: func(m map[string]any) { delete(m, "sms_code") }},
		{name: "code-null", mutate: func(m map[string]any) { m["sms_code"] = nil }},
		{name: "receipt-time", mutate: func(m map[string]any) { m["code_received_at"] = 1796428700 }},
		{name: "receipt-time-missing", mutate: func(m map[string]any) { delete(m, "code_received_at") }},
		{name: "receipt-time-zero-not-explicit-null", mutate: func(m map[string]any) { m["code_received_at"] = 0 }},
		{name: "receipt-time-empty-not-explicit-null", mutate: func(m map[string]any) { m["code_received_at"] = "" }},
		{name: "can-change", mutate: func(m map[string]any) { m["can_change"] = true }},
		{name: "can-change-missing", mutate: func(m map[string]any) { delete(m, "can_change") }},
		{name: "can-change-null", mutate: func(m map[string]any) { m["can_change"] = nil }},
		{name: "can-release", mutate: func(m map[string]any) { m["can_release"] = true }},
		{name: "can-release-missing", mutate: func(m map[string]any) { delete(m, "can_release") }},
		{name: "can-release-null", mutate: func(m map[string]any) { m["can_release"] = nil }},
		{name: "execution-generation-missing", mutate: func(m map[string]any) { delete(m, "execution_generation") }},
		{name: "execution-generation-null", mutate: func(m map[string]any) { m["execution_generation"] = nil }},
		{name: "execution-generation-invalid", mutate: func(m map[string]any) { m["execution_generation"] = -1 }, wantError: true},
		{name: "lease-generation-missing", mutate: func(m map[string]any) { delete(m, "lease_generation") }},
		{name: "lease-generation-null", mutate: func(m map[string]any) { m["lease_generation"] = nil }},
		{name: "lease-generation-invalid", mutate: func(m map[string]any) { m["lease_generation"] = -1 }, wantError: true},
		{name: "wrong-job", mutate: func(m map[string]any) { m["job_id"] = "different-job" }, wantError: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wire := map[string]any{"job_id": "job-1", "status": "cancelled", "pending": true, "quota_charged": false, "sms_code": "", "code_received_at": nil, "can_change": false, "can_release": false, "execution_generation": 31, "lease_generation": 0}
			if tt.mutate != nil {
				tt.mutate(wire)
			}
			client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				status := tt.status
				if status == 0 {
					status = http.StatusOK
				}
				w.WriteHeader(status)
				// Other customers' outstanding reservations must not block this receipt.
				_ = json.NewEncoder(w).Encode(map[string]any{"lease": wire, "reserved_uses": 7})
			})
			var lease *contract.ProviderLease
			var err error
			if tt.method == http.MethodPost {
				lease, err = client.Release(context.Background(), "job-1", "stable-release", contract.ControlRequest{})
			} else {
				lease, err = client.Get(context.Background(), "job-1")
			}
			if tt.wantError {
				providerError(t, err, "invalid_response")
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if lease.SettlementFinal != tt.wantFinal || lease.Pending == tt.wantFinal {
				t.Fatalf("final=%t pending=%t; want final=%t", lease.SettlementFinal, lease.Pending, tt.wantFinal)
			}
		})
	}
}

func TestMePrefersAvailableIncludingZeroAndFallsBackOnlyWhenAbsent(t *testing.T) {
	tests := []struct {
		name string
		body string
		want int
	}{
		{"zero-is-known", `{"available_uses":0,"remaining_uses":10,"reserved_uses":10}`, 0},
		{"numeric-string", `{"available_uses":"7","remaining_uses":"10"}`, 7},
		{"legacy-fallback", `{"remaining_uses":10}`, 10},
		{"null-fallback", `{"available_uses":null,"remaining_uses":8}`, 8},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != apiPath+"/me" || r.Method != http.MethodGet {
					t.Error("wrong balance request")
				}
				fmt.Fprint(w, tt.body)
			})
			account, err := client.Me(context.Background())
			if err != nil || account.AvailableUses == nil || *account.AvailableUses != tt.want {
				t.Fatalf("wrong availability: %#v, %v", account, err)
			}
		})
	}
	for _, body := range []string{`{}`, `{"available_uses":-1}`, `{"available_uses":1.5}`, `{"available_uses":"NaN"}`, `{"ok":false,"available_uses":10}`, `{"available_uses":0,"AVAILABLE_USES":10}`} {
		t.Run(body, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, body) })
			_, err := client.Me(context.Background())
			providerError(t, err, "invalid_response")
		})
	}
}

func TestProviderErrorsNeverEchoResponseOrCredentials(t *testing.T) {
	tests := []struct {
		status  int
		code    string
		pending bool
	}{
		{400, "invalid_request", false}, {401, "authentication_failed", false},
		{402, "insufficient_quota", false}, {403, "authentication_failed", false},
		{404, "not_found", false}, {409, "state_conflict", true},
		{423, "provider_paused", false}, {429, "rate_limited", false},
		{500, "upstream_error", true}, {503, "upstream_error", true},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.status), func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "11")
				w.WriteHeader(tt.status)
				fmt.Fprintf(w, `{"detail":"secret: %s customer code 123456"}`, testKey)
			})
			_, err := client.Create(context.Background(), "known-key")
			got := providerError(t, err, tt.code)
			if got.HTTPStatus != tt.status || got.Pending != tt.pending || got.RetryAfterSeconds != 11 || strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), "123456") {
				t.Fatalf("unsafe or incorrect provider error: %#v", got)
			}
		})
	}
}

func TestRedirectsAreNeverFollowed(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var calls atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls.Add(1) }))
			defer target.Close()
			client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", target.URL+"/steal-credential")
				w.WriteHeader(status)
			})
			_, err := client.Create(context.Background(), "known-key")
			providerError(t, err, "redirect_blocked")
			if calls.Load() != 0 {
				t.Fatal("credential-bearing redirect was followed")
			}
		})
	}
}

func TestMalformedSuccessRemainsUnconfirmed(t *testing.T) {
	responses := []string{
		`<html>login page</html>`, `{}`, `{"ok":false,"lease":{"job_id":"j","status":"queued"}}`,
		`{"lease":{"job_id":"j","status":"cancelled","quota_charged":false,"quota_charged":true}}`,
		`{"lease":{"job_id":"j","status":"queued"}} {"lease":{}}`,
		`{"lease":{"job_id":"../other","status":"queued"}}`,
		`{"lease":{"job_id":"j","status":"queued","expires_at":"tomorrow"}}`,
		`{"lease":{"job_id":"j","status":"queued","expires_at":-2}}`,
		`{"lease":{"job_id":"j","status":"queued","expires_at":"NaN"}}`,
		`{"lease":{"job_id":"j","status":"queued","quota_charged":"false"}}`,
		`{"lease":{"job_id":"j","status":"waiting_code","phone_ready":true}}`,
		`{"lease":{"job_id":"j","status":"queued","execution_generation":-1}}`,
		`{"lease":{"job_id":"j","status":"code_received","sms_code":"<script>"}}`,
	}
	for i, body := range responses {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, body) })
			_, err := client.Create(context.Background(), "known-key")
			got := providerError(t, err, "invalid_response")
			if !got.Pending {
				t.Fatal("malformed accepted response was treated as a rejected purchase")
			}
		})
	}
}

func TestOversizedResponseAndWrongLeaseIDAreRejected(t *testing.T) {
	t.Run("oversized", func(t *testing.T) {
		client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, `{"lease":{"job_id":"j","status":"queued"},"padding":"`+strings.Repeat("x", maxBodyBytes)+`"}`)
		})
		_, err := client.Create(context.Background(), "known-key")
		if !providerError(t, err, "invalid_response").Pending {
			t.Fatal("oversized response must not authorize a refund")
		}
	})
	t.Run("wrong-job", func(t *testing.T) {
		client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, `{"lease":{"job_id":"someone-elses-job","status":"code_received","sms_code":"123456"}}`)
		})
		_, err := client.Get(context.Background(), "our-job")
		providerError(t, err, "invalid_response")
	})
}

func TestTimeoutDoesNotRetryOrExposeSecret(t *testing.T) {
	var calls atomic.Int32
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		<-r.Context().Done()
	})
	client.client.Timeout = 30 * time.Millisecond
	_, err := client.Create(context.Background(), "stable-key")
	got := providerError(t, err, "request_unconfirmed")
	if !got.Pending || calls.Load() != 1 || strings.Contains(err.Error(), testKey) {
		t.Fatalf("timeout must remain pending with no hidden retry: %#v", got)
	}
}

func TestInvalidInputsDoNotMakeRequests(t *testing.T) {
	var calls atomic.Int32
	client := testClient(t, func(w http.ResponseWriter, _ *http.Request) { calls.Add(1) })
	for _, job := range []string{"", "../leases", "a/b", `a\b`, "a?key=x", "a%2fb", "a\r\nx: y", strings.Repeat("x", 129)} {
		_, err := client.Get(context.Background(), job)
		providerError(t, err, "invalid_request")
	}
	for _, key := range []string{"", "bad\r\nkey", strings.Repeat("x", 129)} {
		_, err := client.Create(context.Background(), key)
		providerError(t, err, "invalid_request")
	}
	negative := int64(-1)
	_, err := client.Release(context.Background(), "job-1", "key", contract.ControlRequest{LeaseGeneration: &negative})
	providerError(t, err, "invalid_request")
	client.apiKey = "invalid\r\ncredential"
	_, err = client.Me(context.Background())
	providerError(t, err, "invalid_configuration")
	client.apiKey = testKey
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = client.Create(ctx, "known-key")
	if providerError(t, err, "request_cancelled").Pending {
		t.Fatal("already-cancelled context was never submitted")
	}
	if calls.Load() != 0 {
		t.Fatal("invalid input reached the provider")
	}
}

func TestRetryAfterSeconds(t *testing.T) {
	now := time.Date(2026, 12, 4, 0, 0, 0, 500000000, time.UTC)
	for _, tt := range []struct {
		value string
		want  int
	}{
		{"", 0}, {"10", 10}, {"-1", 0}, {"nonsense", 0},
		{now.Add(5 * time.Second).UTC().Format(http.TimeFormat), 5},
		{now.Add(-5 * time.Second).UTC().Format(http.TimeFormat), 0},
	} {
		if got := retryAfterSeconds(tt.value, now); got != tt.want {
			t.Errorf("Retry-After %q: got %d want %d", tt.value, got, tt.want)
		}
	}
}
