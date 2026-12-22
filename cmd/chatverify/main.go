// Command chatverify is a minimal ChatGPT session verification gateway.
// It accepts POST {"session": <json>, "sku": "..."} and returns
// {"ok":true,"email":"...","plan":"..."} for use as recharge_config.verify_url.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	chatGPTSessionURL = "https://chatgpt.com/api/auth/session"
	chatGPTSubsURL    = "https://chatgpt.com/backend-api/subscriptions"
	requestTimeout    = 25 * time.Second
	maxBodyBytes      = 256 << 10
)

// planAliases maps ChatGPT subscription plan names to recharge offer plan_type.
var planAliases = map[string]string{
	"plus":       "plus",
	"pro100":     "pro_100",
	"pro200":     "pro_200",
	"pro500":     "pro_500",
	"chatgptpro": "pro_200", // fallback; refine per actual API response
	"codex":      "codex",
}

type verifyRequest struct {
	Session json.RawMessage `json:"session"`
	SKU     string          `json:"sku"`
}

type verifyResponse struct {
	OK    bool   `json:"ok"`
	Email string `json:"email,omitempty"`
	Plan  string `json:"plan,omitempty"`
	Error string `json:"error,omitempty"`
}

type chatSession struct {
	User struct {
		Email string `json:"email"`
		Name  string `json:"name"`
	} `json:"user"`
	Expires string `json:"expires"`
}

type subscription struct {
	PlanType string `json:"plan_type"`
	Status   string `json:"status"`
}

func main() {
	addr := os.Getenv("VERIFY_ADDR")
	if addr == "" {
		addr = "127.0.0.1:9090"
	}
	proxy := os.Getenv("HTTPS_PROXY")
	if proxy == "" {
		proxy = os.Getenv("https_proxy")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if proxy != "" {
		pu, err := url.Parse(proxy)
		if err != nil {
			log.Fatalf("invalid HTTPS_PROXY: %v", err)
		}
		transport.Proxy = http.ProxyURL(pu)
	}
	client := &http.Client{Transport: transport, Timeout: requestTimeout}

	mux := http.NewServeMux()
	mux.HandleFunc("/verify", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost {
			http.Error(w, `{"ok":false,"error":"method"}`, http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes))
		if err != nil {
			writeResp(w, verifyResponse{OK: false, Error: "read"})
			return
		}
		var req verifyRequest
		if json.Unmarshal(body, &req) != nil || len(req.Session) == 0 {
			writeResp(w, verifyResponse{OK: false, Error: "bad_request"})
			return
		}
		result := verifySession(r.Context(), client, req.Session)
		writeResp(w, result)
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	log.Printf("chatverify listening on %s (proxy=%q)", addr, proxy)
	log.Fatal(http.ListenAndServe(addr, mux))
}

func verifySession(ctx context.Context, client *http.Client, session json.RawMessage) verifyResponse {
	// session JSON from user is the authjs session object or a cookie string.
	// Try to extract accessToken / sessionToken for Authorization header.
	var sess map[string]json.RawMessage
	if json.Unmarshal(session, &sess) != nil {
		return verifyResponse{OK: false, Error: "session_parse"}
	}

	// Build a cookie header from common authjs cookie names if present.
	cookie := extractCookie(sess)

	// 1) Hit /api/auth/session to get user info.
	userInfo, err := fetchJSON(ctx, client, chatGPTSessionURL, cookie, nil)
	if err != nil {
		return verifyResponse{OK: false, Error: "session_fetch"}
	}
	var cs chatSession
	if json.Unmarshal(userInfo, &cs) != nil || cs.User.Email == "" {
		return verifyResponse{OK: false, Error: "no_email"}
	}

	// 2) Hit subscriptions endpoint for plan.
	plan := ""
	subBody, err := fetchJSON(ctx, client, chatGPTSubsURL, cookie, nil)
	if err == nil {
		var subs []subscription
		if json.Unmarshal(subBody, &subs) == nil && len(subs) > 0 {
			plan = normalizePlan(subs[0].PlanType)
		} else {
			// Some deployments return a single object.
			var one subscription
			if json.Unmarshal(subBody, &one) == nil {
				plan = normalizePlan(one.PlanType)
			}
		}
	}

	return verifyResponse{OK: true, Email: cs.User.Email, Plan: plan}
}

func extractCookie(sess map[string]json.RawMessage) string {
	// If user pasted raw cookie string instead of JSON object, handle it.
	var raw string
	for _, key := range []string{"cookie", "cookies", "sessionToken", "accessToken"} {
		if v, ok := sess[key]; ok {
			_ = json.Unmarshal(v, &raw)
			if raw != "" {
				break
			}
		}
	}
	if strings.HasPrefix(raw, "__Secure-next-auth.session-token=") || strings.HasPrefix(raw, "next-auth.session-token=") {
		return raw
	}
	// If it looks like a bare token, wrap it.
	if raw != "" && !strings.Contains(raw, "=") {
		return "__Secure-next-auth.session-token=" + raw
	}
	return raw
}

func fetchJSON(ctx context.Context, client *http.Client, rawURL, cookie string, extra map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
}

func normalizePlan(p string) string {
	p = strings.ToLower(strings.TrimSpace(p))
	if mapped, ok := planAliases[p]; ok {
		return mapped
	}
	return p
}

func writeResp(w http.ResponseWriter, r verifyResponse) {
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(r)
}
