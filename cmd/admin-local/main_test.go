package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLocalAdmin(t *testing.T) {
	const base = "/private/admin"
	const fullstack = `<head><base href="/private/admin/"></head>`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case base + "/users":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("ETag", "standalone")
			io.WriteString(w, `<head><script src="/assets/main.js"></script></head>`)
		case base + "/login":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, fullstack)
		case base + "/assets/main.js?v=1", base + "/assets/users.css", base + "/dj.svg", "/uploads/logo.png":
			io.WriteString(w, r.URL.RequestURI())
		case "/api/v1/admin/login":
			if r.Method == "POST" {
				w.WriteHeader(http.StatusUnauthorized)
				io.Copy(w, r.Body)
			}
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer upstream.Close()
	handler := localAdmin(base, upstream.Listener.Addr().String(), fstest.MapFS{
		"assets/index-abcDEF12.js": {Data: []byte("cached")},
		"assets/users.css":         {Data: []byte("stale")},
		"index.html":               {Data: []byte("stale")},
	})
	for _, tc := range []struct {
		path, want string
	}{
		{base + "/users", `<head><base href="/private/admin/"><script src="/assets/main.js"></script></head>`},
		{base + "/login", fullstack},
		{"/assets/main.js?v=1", base + "/assets/main.js?v=1"},
		{"/assets/index-abcDEF12.js", "cached"},
		{base + "/assets/index-abcDEF12.js", "cached"},
		{base + "/assets/users.css", base + "/assets/users.css"},
		{"/dj.svg", base + "/dj.svg"},
		{"/uploads/logo.png", "/uploads/logo.png"},
	} {
		req := httptest.NewRequest("GET", "http://"+listenAddr+tc.path, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != 200 || w.Body.String() != tc.want || w.Header().Get("ETag") != "" {
			t.Errorf("%s: %d %q", tc.path, w.Code, w.Body.String())
		}
	}
	req := httptest.NewRequest("POST", "http://"+listenAddr+"/api/v1/admin/login", strings.NewReader("fixture"))
	req.Header.Set("Origin", "http://"+listenAddr)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != 401 || w.Body.String() != "fixture" {
		t.Fatalf("API response changed: %d %q", w.Code, w.Body.String())
	}
	upstream.Close()
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "http://"+listenAddr+base+"/", nil))
	if w.Code != 502 {
		t.Fatalf("offline tunnel: %d", w.Code)
	}
}

func TestRejectUnrelatedRequests(t *testing.T) {
	handler := localAdmin("/admin", "127.0.0.1:0", nil)
	for _, tc := range []struct {
		host, origin, path string
		want               int
	}{
		{"other.example", "", "/admin/", 403},
		{listenAddr, "https://other.example", "/api/v1/admin/login", 403},
		{listenAddr, "", "/admin/../other", 400},
		{listenAddr, "", "/private", 404},
	} {
		req := httptest.NewRequest("GET", "http://"+tc.host+tc.path, nil)
		req.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("%s: got %d, want %d", tc.path, w.Code, tc.want)
		}
	}
}
