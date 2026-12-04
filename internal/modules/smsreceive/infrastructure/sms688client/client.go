// Package sms688client implements only SMS688's independent number/SMS API.
package sms688client

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dujiao-next/internal/modules/smsreceive/contract"
)

const (
	providerOrigin = "https://cdk.sms688.cc"
	apiPath        = "/api/v1/manual-sms"
	maxBodyBytes   = 1 << 20
	requestTimeout = 15 * time.Second
)

// Client keeps its credential and fixed upstream origin private. Its API does
// not accept caller-controlled URLs, and redirects never receive credentials.
type Client struct {
	apiKey string
	origin string
	client *http.Client
	now    func() time.Time
}

var _ contract.Provider = (*Client)(nil)

func New(apiKey string) *Client {
	return &Client{
		apiKey: strings.TrimSpace(apiKey),
		origin: providerOrigin,
		client: &http.Client{
			Timeout: requestTimeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		now: time.Now,
	}
}

// Me reads account-wide counts only; it deliberately does not return the
// upstream account's other customers' active leases to the application.
func (c *Client) Me(ctx context.Context) (*contract.ProviderAccount, error) {
	data, meta, err := c.request(ctx, http.MethodGet, apiPath+"/me", "", contract.ControlRequest{})
	if err != nil {
		return nil, err
	}
	var response accountResponse
	if err := decodeResponse(data, &response); err != nil || (response.OK != nil && !*response.OK) {
		return nil, invalidResponse(meta, false)
	}
	available := intPointer(response.AvailableUses)
	remaining := intPointer(response.RemainingUses)
	if available == nil {
		available = intPointer(response.RemainingUses)
	}
	if available == nil {
		return nil, invalidResponse(meta, false)
	}
	return &contract.ProviderAccount{
		AvailableUses: available,
		RemainingUses: remaining,
		ReservedUses:  intPointer(response.ReservedUses),
	}, nil
}

// Create has no body and performs exactly one request. An ambiguous response
// must be reconciled by retrying this same key, never by inventing another key.
func (c *Client) Create(ctx context.Context, key string) (*contract.ProviderLease, error) {
	return c.lease(ctx, http.MethodPost, "", "", key, contract.ControlRequest{})
}

func (c *Client) Get(ctx context.Context, jobID string) (*contract.ProviderLease, error) {
	return c.lease(ctx, http.MethodGet, jobID, "", "", contract.ControlRequest{})
}

func (c *Client) Change(ctx context.Context, jobID, key string, control contract.ControlRequest) (*contract.ProviderLease, error) {
	return c.lease(ctx, http.MethodPost, jobID, "/change", key, control)
}

func (c *Client) Release(ctx context.Context, jobID, key string, control contract.ControlRequest) (*contract.ProviderLease, error) {
	return c.lease(ctx, http.MethodPost, jobID, "/release", key, control)
}

func (c *Client) lease(ctx context.Context, method, jobID, action, key string, control contract.ControlRequest) (*contract.ProviderLease, error) {
	path := apiPath + "/leases"
	if jobID == "" && (method != http.MethodPost || action != "") {
		return nil, requestError("invalid_request")
	}
	if jobID != "" {
		if !identifier(jobID, 128) {
			return nil, requestError("invalid_request")
		}
		path += "/" + url.PathEscape(jobID) + action
	}
	data, meta, err := c.request(ctx, method, path, key, control)
	if err != nil {
		return nil, err
	}
	mutation := method != http.MethodGet
	var response leaseResponse
	if err := decodeResponse(data, &response); err != nil || (response.OK != nil && !*response.OK) || response.Lease == nil {
		return nil, invalidResponse(meta, mutation)
	}
	lease := response.Lease
	// The documented minimal 202 create receipt contains only lease.job_id.
	// Keep that identifier for polling without treating acceptance as readiness.
	if lease.Status == "" && meta.status == http.StatusAccepted {
		lease.Status = "queued"
	}
	if !identifier(lease.JobID, 128) || !identifier(lease.Status, 64) || (jobID != "" && lease.JobID != jobID) || !validGeneration(lease.ExecutionGeneration) || !validGeneration(lease.LeaseGeneration) {
		return nil, invalidResponse(meta, mutation)
	}
	phone := strings.TrimSpace(lease.Phone)
	code := ""
	if lease.SMSCode != nil {
		code = strings.TrimSpace(*lease.SMSCode)
	}
	if !phoneValue(phone) || !codeValue(code) || (lease.PhoneReady && phone == "") {
		return nil, invalidResponse(meta, mutation)
	}
	// The public workflow requires a follow-up GET to confirm termination;
	// 202 and control replies are acknowledgements, not settlement receipts.
	// Preserve the hold when any billing/receipt evidence is absent.
	settledUnused := method == http.MethodGet && meta.status == http.StatusOK &&
		(lease.Status == "cancelled" || lease.Status == "error") &&
		lease.Pending != nil && !*lease.Pending &&
		lease.QuotaCharged != nil && !*lease.QuotaCharged &&
		lease.SMSCode != nil && code == "" &&
		lease.CodeReceivedAt.present && lease.CodeReceivedAt.value == nil
	if settledUnused && (isTrue(lease.CanChange) || isTrue(lease.CanRelease)) {
		return nil, invalidResponse(meta, mutation)
	}
	// SMS688's documented release receipt is GET status=cancelled. Its own
	// manual-sms-client.js treats that status as terminal even when the legacy
	// pending flag remains true (observed on 2026-12-04). Only normalize this
	// exact unused, non-actionable, generation-bearing cancellation receipt;
	// account-wide availability cannot prove settlement of an individual job.
	confirmedCancellation := method == http.MethodGet && meta.status == http.StatusOK &&
		lease.Status == "cancelled" && isTrue(lease.Pending) &&
		lease.QuotaCharged != nil && !*lease.QuotaCharged &&
		lease.SMSCode != nil && code == "" && lease.CodeReceivedAt.null &&
		lease.CanChange != nil && !*lease.CanChange &&
		lease.CanRelease != nil && !*lease.CanRelease &&
		lease.ExecutionGeneration != nil && lease.LeaseGeneration != nil
	settledUnused = settledUnused || confirmedCancellation
	return &contract.ProviderLease{
		JobID:               lease.JobID,
		Status:              lease.Status,
		PhoneNumber:         phone,
		PhoneReady:          lease.PhoneReady,
		SMSCode:             code,
		CodeReceivedAt:      lease.CodeReceivedAt.value,
		ExpiresAt:           lease.ExpiresAt.value,
		QuotaCharged:        lease.QuotaCharged,
		Pending:             (isTrue(lease.Pending) && !confirmedCancellation) || meta.status == http.StatusAccepted,
		CanChange:           lease.CanChange,
		CanRelease:          lease.CanRelease,
		ExecutionGeneration: lease.ExecutionGeneration,
		LeaseGeneration:     lease.LeaseGeneration,
		SettlementFinal:     settledUnused,
		RetryAfterSeconds:   meta.retryAfter,
	}, nil
}

func isTrue(value *bool) bool { return value != nil && *value }

type responseMeta struct {
	status     int
	retryAfter int
}

func (c *Client) request(ctx context.Context, method, path, key string, control contract.ControlRequest) ([]byte, responseMeta, error) {
	var meta responseMeta
	if !headerValue(c.apiKey, 4096) {
		return nil, meta, requestError("invalid_configuration")
	}
	mutation := method != http.MethodGet
	if (mutation && !headerValue(key, 128)) || !validGeneration(control.ExecutionGeneration) || !validGeneration(control.LeaseGeneration) {
		return nil, meta, requestError("invalid_request")
	}
	if ctx.Err() != nil {
		return nil, meta, requestError("request_cancelled")
	}
	req, err := http.NewRequestWithContext(ctx, method, c.origin+path, nil)
	if err != nil {
		return nil, meta, requestError("invalid_request")
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")
	if mutation {
		req.Header.Set("Idempotency-Key", key)
	}
	if control.ExecutionGeneration != nil {
		req.Header.Set("X-Execution-Generation", strconv.FormatInt(*control.ExecutionGeneration, 10))
	}
	if control.LeaseGeneration != nil {
		req.Header.Set("X-Phone-Lease-Generation", strconv.FormatInt(*control.LeaseGeneration, 10))
	}
	resp, err := c.client.Do(req)
	if err != nil {
		// Do not wrap HTTP errors: they can include request URLs or headers.
		return nil, meta, &contract.ProviderError{Code: "request_unconfirmed", Pending: mutation}
	}
	defer resp.Body.Close()
	meta.status = resp.StatusCode
	meta.retryAfter = retryAfterSeconds(resp.Header.Get("Retry-After"), c.now())
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return nil, meta, statusError(meta, mutation)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil || len(data) > maxBodyBytes {
		return nil, meta, invalidResponse(meta, mutation)
	}
	return data, meta, nil
}

func requestError(code string) *contract.ProviderError {
	return &contract.ProviderError{Code: code}
}

func invalidResponse(meta responseMeta, mutation bool) *contract.ProviderError {
	return &contract.ProviderError{Code: "invalid_response", HTTPStatus: meta.status, RetryAfterSeconds: meta.retryAfter, Pending: mutation}
}

func statusError(meta responseMeta, mutation bool) *contract.ProviderError {
	code := "upstream_error"
	ambiguous := mutation
	switch meta.status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		code, ambiguous = "invalid_request", false
	case http.StatusUnauthorized, http.StatusForbidden:
		code, ambiguous = "authentication_failed", false
	case http.StatusPaymentRequired:
		code, ambiguous = "insufficient_quota", false
	case http.StatusNotFound:
		code, ambiguous = "not_found", false
	case http.StatusConflict:
		code = "state_conflict"
	case http.StatusLocked:
		code, ambiguous = "provider_paused", false
	case http.StatusTooManyRequests:
		code, ambiguous = "rate_limited", false
	default:
		if meta.status >= 300 && meta.status < 400 {
			code = "redirect_blocked"
		}
	}
	return &contract.ProviderError{Code: code, HTTPStatus: meta.status, RetryAfterSeconds: meta.retryAfter, Pending: ambiguous}
}

func retryAfterSeconds(value string, now time.Time) int {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 128 {
		return 0
	}
	if seconds, err := strconv.ParseInt(value, 10, 32); err == nil {
		if seconds < 0 {
			return 0
		}
		return int(seconds)
	}
	when, err := http.ParseTime(value)
	if err != nil || !when.After(now) {
		return 0
	}
	seconds := math.Ceil(when.Sub(now).Seconds())
	if seconds > math.MaxInt32 {
		return math.MaxInt32
	}
	return int(seconds)
}

func headerValue(value string, max int) bool {
	if len(value) < 1 || len(value) > max {
		return false
	}
	for _, c := range value {
		if c < 33 || c > 126 {
			return false
		}
	}
	return true
}

func identifier(value string, max int) bool {
	if len(value) < 1 || len(value) > max {
		return false
	}
	for _, c := range value {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func validGeneration(value *int64) bool { return value == nil || *value >= 0 }

func phoneValue(value string) bool {
	if value == "" {
		return true
	}
	value = strings.TrimPrefix(value, "+")
	if len(value) < 5 || len(value) > 20 {
		return false
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func codeValue(value string) bool { return value == "" || identifier(value, 64) }
