package mailbrand

import (
	"context"
	"net/url"
	"path"
	"strings"
	"unicode"
)

// Brand describes the customer-visible identity used by one email.
type Brand struct {
	SiteName string
	SiteURL  string
	LogoURL  string
	FromName string
	ReplyTo  string
}

// SafeLogoURL reuses a configured same-origin raster logo without fetching it.
// Email clients receive an absolute HTTPS URL; unsupported sources fall back to
// the textual shop identity. In particular, a reseller cannot load the main
// shop's branding or a third-party tracking image through this field.
func SafeLogoURL(siteURL, rawLogo string) string {
	siteURL, rawLogo = strings.TrimSpace(siteURL), strings.TrimSpace(rawLogo)
	if rawLogo == "" || unsafeLogoText(siteURL) || unsafeLogoText(rawLogo) {
		return ""
	}
	base, err := url.Parse(siteURL)
	if err != nil || base.Scheme != "https" || base.Hostname() == "" || base.User != nil || base.Opaque != "" {
		return ""
	}
	logo, err := url.Parse(rawLogo)
	if err != nil || logo.User != nil || logo.Opaque != "" || logo.Fragment != "" || unsafeLogoText(logo.Path) {
		return ""
	}
	if !logo.IsAbs() {
		if logo.Host != "" || !strings.HasPrefix(rawLogo, "/") || strings.HasPrefix(rawLogo, "//") {
			return ""
		}
		logo = base.ResolveReference(logo)
	}
	port := func(u *url.URL) string {
		if u.Port() == "" {
			return "443"
		}
		return u.Port()
	}
	if logo.Scheme != "https" || !strings.EqualFold(logo.Hostname(), base.Hostname()) || port(logo) != port(base) {
		return ""
	}
	switch strings.ToLower(path.Ext(logo.Path)) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return logo.String()
	default:
		// SVG/data URLs are poorly supported by mail clients and are not needed
		// for the shop's existing uploaded PNG logo.
		return ""
	}
}

func unsafeLogoText(value string) bool {
	return strings.ContainsAny(value, "\\<>\"'`") || strings.IndexFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) >= 0
}

// Scope identifies the storefront whose brand must be used.
// A nil ResellerID represents the main storefront.
type Scope struct {
	ResellerID *uint
	Host       string
}

// Resolver resolves a safe email brand for a storefront scope.
type Resolver interface {
	ResolveEmailBrand(ctx context.Context, scope Scope) (Brand, error)
}

// ResellerFallback builds a tenant-safe brand without consulting global
// settings. It is used when a reseller has not configured a site name yet.
func ResellerFallback(host string) Brand {
	normalized := strings.TrimSpace(host)
	siteURL := ""
	if normalized != "" {
		siteURL = "https://" + normalized
	}
	return Brand{
		SiteName: normalized,
		SiteURL:  siteURL,
		FromName: normalized,
	}
}
