package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/config"
	"github.com/gin-gonic/gin"
)

func TestResolveAllowedOrigin(t *testing.T) {
	got := resolveAllowedOrigin("https://example.com", []string{"*"}, false)
	if got != "*" {
		t.Fatalf("wildcard without credentials should return *, got %s", got)
	}

	got = resolveAllowedOrigin("https://example.com", []string{"*"}, true)
	if got != "https://example.com" {
		t.Fatalf("wildcard with credentials should echo origin, got %s", got)
	}

	got = resolveAllowedOrigin("https://a.example.com", []string{"https://a.example.com", "https://b.example.com"}, false)
	if got != "https://a.example.com" {
		t.Fatalf("allow-list should return matched origin, got %s", got)
	}

	got = resolveAllowedOrigin("https://x.example.com", []string{"https://a.example.com"}, false)
	if got != "" {
		t.Fatalf("unmatched origin should be empty, got %s", got)
	}
}

func TestRequestIDMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(RequestIDMiddleware())
	r.GET("/ping", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"request_id": getRequestID(c)})
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set(requestIDHeader, "req-123")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status want 200 got %d", w.Code)
	}
	if w.Header().Get(requestIDHeader) != "req-123" {
		t.Fatalf("response request id want req-123 got %s", w.Header().Get(requestIDHeader))
	}
	var resp map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response failed: %v", err)
	}
	if resp["request_id"] != "req-123" {
		t.Fatalf("context request id want req-123 got %s", resp["request_id"])
	}

	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/ping", nil)
	r.ServeHTTP(w2, req2)
	generated := w2.Header().Get(requestIDHeader)
	if generated == "" {
		t.Fatalf("generated request id should not be empty")
	}
	if resp := strings.TrimSpace(generated); resp == "" {
		t.Fatalf("generated request id should not be blank")
	}
}

func TestJWTAuthMiddlewareMissingSecret(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(JWTAuthMiddleware("", nil))
	r.GET("/admin/ping", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/ping", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status want 200 got %d", w.Code)
	}
	var resp struct {
		StatusCode int `json:"status_code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response failed: %v", err)
	}
	if resp.StatusCode != 401 {
		t.Fatalf("status_code want 401 got %d", resp.StatusCode)
	}
}

func TestSecurityHeadersApplyBeforeCORSAndAllowRouteOverrides(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(SecurityHeadersMiddleware(), CORSMiddleware(config.CORSConfig{
		AllowedOrigins: []string{"https://shop.example.test"}, AllowCredentials: true,
	}))
	r.GET("/store", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.GET("/uploads/file.svg", func(c *gin.Context) {
		c.Header("Content-Security-Policy", "sandbox; script-src 'none'")
		c.Status(http.StatusOK)
	})
	r.GET("/oauth/callback", func(c *gin.Context) {
		c.Header("Referrer-Policy", "no-referrer")
		c.Status(http.StatusOK)
	})
	tests := []struct {
		method, path, origin                           string
		status                                         int
		csp, referrer, allowedOrigin, allowCredentials string
	}{
		{http.MethodGet, "/store", "https://shop.example.test", http.StatusOK, "", "", "https://shop.example.test", "true"},
		{http.MethodGet, "/not-found", "", http.StatusNotFound, "", "", "", ""},
		{http.MethodOptions, "/store", "https://untrusted.example.test", http.StatusNoContent, "", "", "", ""},
		{http.MethodOptions, "/store", "https://shop.example.test", http.StatusNoContent, "", "", "https://shop.example.test", "true"},
		{http.MethodGet, "/uploads/file.svg", "", http.StatusOK, "sandbox; script-src 'none'", "", "", ""},
		{http.MethodGet, "/oauth/callback", "", http.StatusOK, "", "no-referrer", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.method+" "+tc.path+" "+tc.origin, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			r.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("status: got %d want %d", w.Code, tc.status)
			}
			csp := tc.csp
			if csp == "" {
				csp = "base-uri 'self'; object-src 'none'; frame-ancestors 'none'"
			}
			referrer := tc.referrer
			if referrer == "" {
				referrer = "strict-origin-when-cross-origin"
			}
			for key, want := range map[string]string{
				"X-Frame-Options":                  "DENY",
				"X-Content-Type-Options":           "nosniff",
				"Referrer-Policy":                  referrer,
				"Permissions-Policy":               "camera=(), microphone=(), geolocation=()",
				"Content-Security-Policy":          csp,
				"Access-Control-Allow-Origin":      tc.allowedOrigin,
				"Access-Control-Allow-Credentials": tc.allowCredentials,
			} {
				if got := w.Header().Get(key); got != want {
					t.Errorf("%s: got %q want %q", key, got, want)
				}
			}
		})
	}
}

func TestCORSMiddlewareDoesNotCombineWildcardWithCredentials(t *testing.T) {
	r := gin.New()
	r.Use(CORSMiddleware(config.CORSConfig{AllowedOrigins: []string{"*"}, AllowCredentials: true}))
	r.GET("/store", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/store", nil))
	if w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("wildcard response unexpectedly carries a credentials grant")
	}
}
