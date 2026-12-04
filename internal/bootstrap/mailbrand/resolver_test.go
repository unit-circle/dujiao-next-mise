package mailbrandwiring

import (
	"context"
	"errors"
	"testing"

	resellercontract "github.com/dujiao-next/internal/modules/reseller/contract"
	resellerdomain "github.com/dujiao-next/internal/modules/reseller/domain"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/mailbrand"
)

type mainBrandReaderStub struct {
	brand settingsapp.SiteBrand
	err   error
	calls int
}

func (s *mainBrandReaderStub) GetSiteBrand() (settingsapp.SiteBrand, error) {
	s.calls++
	return s.brand, s.err
}

type resellerSiteConfigReaderStub struct {
	config *resellerdomain.SiteConfig
	err    error
	calls  int
}

func (s *resellerSiteConfigReaderStub) GetSiteConfigByResellerID(_ uint) (*resellerdomain.SiteConfig, error) {
	s.calls++
	return s.config, s.err
}

func TestResolverUsesRequestTenantWithoutReadingMainBrand(t *testing.T) {
	main := &mainBrandReaderStub{brand: settingsapp.SiteBrand{
		SiteName: "Main Store",
		SiteURL:  "https://main.example.test",
		SiteLogo: "/uploads/main.png",
	}}
	resellers := &resellerSiteConfigReaderStub{config: &resellerdomain.SiteConfig{
		SiteName:    "White Label Store",
		Logo:        "/uploads/reseller.png",
		SupportJSON: jsonmap.JSON{"email": "support@shop.example.test"},
	}}
	resolver := New(main, resellers)
	tenant := resellercontract.ResellerTenantContext("shop.example.test", 7, 70, "primary.example.test")
	ctx := resellercontract.WithTenantContext(context.Background(), tenant)

	got, err := resolver.ResolveEmailBrand(ctx, mailbrand.Scope{})
	if err != nil {
		t.Fatalf("resolve reseller email brand failed: %v", err)
	}
	if main.calls != 0 {
		t.Fatalf("reseller resolution must not read main brand, calls=%d", main.calls)
	}
	if got.SiteName != "White Label Store" || got.SiteURL != "https://shop.example.test" {
		t.Fatalf("unexpected reseller brand: %+v", got)
	}
	if got.LogoURL != "https://shop.example.test/uploads/reseller.png" {
		t.Fatalf("expected the request tenant's own logo, got %q", got.LogoURL)
	}
	if got.FromName != "White Label Store" || got.ReplyTo != "support@shop.example.test" {
		t.Fatalf("unexpected reseller headers: %+v", got)
	}
}

func TestResolverIncludesConfiguredMainLogo(t *testing.T) {
	main := &mainBrandReaderStub{brand: settingsapp.SiteBrand{
		SiteName: "Main Store", SiteURL: "https://main.example.test", SiteLogo: "/uploads/main.png",
	}}
	got, err := New(main, nil).ResolveEmailBrand(context.Background(), mailbrand.Scope{})
	if err != nil || got.LogoURL != "https://main.example.test/uploads/main.png" {
		t.Fatalf("main shop logo was not resolved: %+v %v", got, err)
	}
}

func TestEmailLogoOnlyAllowsConfiguredSameOriginRaster(t *testing.T) {
	for _, tc := range []struct{ name, site, logo, want string }{
		{"relative PNG", "https://shop.example.test/shop/", "/uploads/logo.png", "https://shop.example.test/uploads/logo.png"},
		{"absolute JPEG", "https://shop.example.test", "https://SHOP.example.test/logo.jpg", "https://SHOP.example.test/logo.jpg"},
		{"HTTPS default port", "https://shop.example.test:443", "https://shop.example.test/logo.PNG", "https://shop.example.test/logo.PNG"},
		{"empty", "https://shop.example.test", "", ""},
		{"no site", "", "/uploads/logo.png", ""},
		{"HTTP site", "http://shop.example.test", "/uploads/logo.png", ""},
		{"HTTP image", "https://shop.example.test", "http://shop.example.test/logo.png", ""},
		{"cross origin", "https://shop.example.test", "https://other.example.test/logo.png", ""},
		{"lookalike hostname", "https://shop.example.test", "https://shop.example.test.evil.test/logo.png", ""},
		{"different port", "https://shop.example.test", "https://shop.example.test:8443/logo.png", ""},
		{"protocol relative", "https://shop.example.test", "//other.example.test/logo.png", ""},
		{"same-host protocol relative", "https://shop.example.test", "//shop.example.test/logo.png", ""},
		{"unrooted image", "https://shop.example.test", "uploads/logo.png", ""},
		{"data image", "https://shop.example.test", "data:image/png;base64,AAAA", ""},
		{"script", "https://shop.example.test", "javascript:alert(1)", ""},
		{"local file", "https://shop.example.test", "file:///tmp/logo.png", ""},
		{"credentials", "https://shop.example.test", "https://user:password@shop.example.test/logo.png", ""},
		{"base credentials", "https://user:password@shop.example.test", "/logo.png", ""},
		{"SVG", "https://shop.example.test", "/uploads/logo.svg", ""},
		{"fragment", "https://shop.example.test", "/uploads/logo.png#fragment", ""},
		{"attribute injection", "https://shop.example.test", "/logo.png\" onerror=\"alert(1)", ""},
		{"encoded control", "https://shop.example.test", "/logo%0a.png", ""},
		{"backslash", "https://shop.example.test", "/\\other.example.test/logo.png", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := mailbrand.SafeLogoURL(tc.site, tc.logo); got != tc.want {
				t.Fatalf("logo normalization = %q, want %q", got, tc.want)
			}
		})
	}
	resellerID := uint(7)
	main := &mainBrandReaderStub{brand: settingsapp.SiteBrand{SiteLogo: "/main.png"}}
	resolver := New(main, &resellerSiteConfigReaderStub{config: &resellerdomain.SiteConfig{Logo: "https://main.example.test/main.png"}})
	got, err := resolver.ResolveEmailBrand(context.Background(), mailbrand.Scope{ResellerID: &resellerID, Host: "reseller.example.test"})
	if err != nil || got.LogoURL != "" || main.calls != 0 {
		t.Fatalf("cross-tenant logo must be omitted without consulting the main shop: %+v %v", got, err)
	}
}

func TestResolverReturnsSafeResellerFallbackWhenConfigMissing(t *testing.T) {
	main := &mainBrandReaderStub{brand: settingsapp.SiteBrand{
		SiteName: "Main Store",
		SiteURL:  "https://main.example.test",
	}}
	resolver := New(main, &resellerSiteConfigReaderStub{})
	resellerID := uint(9)

	got, err := resolver.ResolveEmailBrand(context.Background(), mailbrand.Scope{
		ResellerID: &resellerID,
		Host:       "fallback.example.test",
	})
	if err != nil {
		t.Fatalf("resolve fallback failed: %v", err)
	}
	if main.calls != 0 {
		t.Fatalf("fallback must not read main brand, calls=%d", main.calls)
	}
	if got.SiteName != "fallback.example.test" || got.SiteURL != "https://fallback.example.test" || got.FromName != "fallback.example.test" {
		t.Fatalf("unexpected safe fallback: %+v", got)
	}
}

func TestResolverFailsClosedOnResellerConfigReadError(t *testing.T) {
	main := &mainBrandReaderStub{brand: settingsapp.SiteBrand{
		SiteName: "Main Store",
		SiteURL:  "https://main.example.test",
	}}
	wantErr := errors.New("database unavailable")
	resolver := New(main, &resellerSiteConfigReaderStub{err: wantErr})
	resellerID := uint(11)

	got, err := resolver.ResolveEmailBrand(context.Background(), mailbrand.Scope{
		ResellerID: &resellerID,
		Host:       "safe.example.test",
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected reseller read error, got brand=%+v err=%v", got, err)
	}
	if main.calls != 0 {
		t.Fatalf("failed reseller resolution must not read main brand, calls=%d", main.calls)
	}
	if got.SiteName != "safe.example.test" || got.SiteURL != "https://safe.example.test" {
		t.Fatalf("error result should remain tenant-safe: %+v", got)
	}
}
