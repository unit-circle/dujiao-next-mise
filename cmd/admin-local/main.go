// Command admin-local serves an embedded admin SPA via an existing loopback tunnel.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	listenAddr = "127.0.0.1:18081"
	tunnelAddr = "127.0.0.1:18080"
)

func main() {
	adminPath := flag.String("admin-path", "", "admin mount path on the existing tunnel")
	staticDir := flag.String("static-dir", "", "optional trusted admin build directory for static assets")
	flag.Parse()
	base := "/" + strings.Trim(*adminPath, "/")
	if !regexp.MustCompile(`^/[a-zA-Z0-9._~@-]+(/[a-zA-Z0-9._~@-]+)*$`).MatchString(base) || path.Clean(base) != base {
		log.Fatal("invalid -admin-path")
	}
	var static fs.FS
	if *staticDir != "" {
		static = os.DirFS(*staticDir)
	}
	server := &http.Server{
		Addr:              listenAddr,
		Handler:           localAdmin(base, tunnelAddr, static),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	log.Fatal(server.ListenAndServe())
}

func localAdmin(base, upstream string, static fs.FS) http.Handler {
	asset := regexp.MustCompile(`^/assets/[a-zA-Z0-9._-]+-[a-zA-Z0-9_-]{8,}\.(js|css)$`)
	target := &url.URL{Scheme: "http", Host: upstream}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(target)
			u := p.Out.URL
			switch {
			case strings.HasPrefix(u.Path, "/assets/"), u.Path == "/dj.svg":
				// Standalone Vite builds also use root paths for lazy imports.
				u.Path, u.RawPath = base+u.Path, ""
			case strings.HasPrefix(u.Path, base+"/") && !strings.HasPrefix(u.Path, base+"/assets/"):
				p.Out.Header.Set("Accept-Encoding", "identity")
			}
		},
		ModifyResponse: func(res *http.Response) error {
			u := res.Request.URL
			if res.Request.Method != "GET" || res.StatusCode != http.StatusOK ||
				!strings.HasPrefix(u.Path, base+"/") || strings.HasPrefix(u.Path, base+"/assets/") ||
				!strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
				return nil
			}
			return patchIndex(res, base)
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "Local admin tunnel unavailable. Check 127.0.0.1:18080 and reload.", http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		site := r.Header.Get("Sec-Fetch-Site")
		if r.Host != listenAddr || (origin != "" && origin != "http://"+listenAddr) ||
			(site != "" && site != "same-origin" && site != "none" && r.Header.Get("Sec-Fetch-Mode") != "navigate") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		p := r.URL.Path
		if strings.Contains(p, "\\") || (p != "/" && path.Clean(p) != strings.TrimSuffix(p, "/")) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// Only cache Vite content-hashed files. New releases, HTML and API
		// responses always come from the tunnel on a cache miss.
		if static != nil && (r.Method == "GET" || r.Method == "HEAD") {
			name := strings.TrimPrefix(p, base+"/")
			if name == p {
				name = strings.TrimPrefix(p, "/")
			}
			if asset.MatchString("/" + name) {
				if info, err := fs.Stat(static, name); err == nil && info.Mode().IsRegular() {
					w.Header().Set("X-Content-Type-Options", "nosniff")
					http.ServeFileFS(w, r, static, name)
					return
				}
			}
		}
		switch {
		case p == "/", p == base:
			http.Redirect(w, r, base+"/", http.StatusFound)
		case strings.HasPrefix(p, base+"/"), strings.HasPrefix(p, "/assets/"), p == "/dj.svg",
			strings.HasPrefix(p, "/api/"), strings.HasPrefix(p, "/uploads/"):
			proxy.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

// The router reads <base> before resolving deep links. Keep fullstack builds intact.
func patchIndex(res *http.Response, base string) error {
	const maxIndex = 1 << 20
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxIndex+1))
	if err != nil {
		return err
	}
	if len(body) > maxIndex {
		return fmt.Errorf("admin index exceeds %d bytes", maxIndex)
	}
	if !bytes.Contains(body, []byte("<base ")) {
		body = bytes.Replace(body, []byte("<head>"), []byte(`<head><base href="`+base+`/">`), 1)
	}
	res.Body = io.NopCloser(bytes.NewReader(body))
	res.ContentLength = int64(len(body))
	res.Header.Set("Content-Length", strconv.Itoa(len(body)))
	res.Header.Set("Cache-Control", "no-store")
	res.Header.Del("ETag")
	res.Header.Del("Last-Modified")
	return nil
}
