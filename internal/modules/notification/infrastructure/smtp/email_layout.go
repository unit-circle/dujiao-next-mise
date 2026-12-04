package smtp

import (
	"net/mail"
	"net/url"
	"strings"
	"unicode"

	"github.com/dujiao-next/internal/i18n"
	"github.com/dujiao-next/internal/shared/mailbrand"
)

// These trusted template fragments are parsed together with each email's body.
// All customer/configuration values remain ordinary strings and are autoescaped.
const emailLayoutStart = `<!doctype html>
<html lang="{{.Locale}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="color-scheme" content="light"><title>{{.Title}}</title>
<style>@media(max-width:480px){.email-shell{padding:24px 12px!important}.email-padding{padding:24px 20px!important}.email-heading{font-size:23px!important}.email-brand{font-size:19px!important}.email-label{width:32%!important}.email-button{display:block!important;text-align:center!important;padding:14px 16px!important}}</style></head>
<body style="margin:0;padding:0;background:#f3f4f6;color:#192b36;font-family:Arial,'Microsoft YaHei',sans-serif;-webkit-text-size-adjust:100%">
<table role="presentation" cellpadding="0" cellspacing="0" width="100%" style="width:100%;border-collapse:collapse;background:#f3f4f6"><tr><td class="email-shell" align="center" style="padding:36px 16px 28px">
<!--[if mso]><table role="presentation" width="560" cellpadding="0" cellspacing="0"><tr><td><![endif]-->
<table role="presentation" cellpadding="0" cellspacing="0" width="100%" style="width:100%;max-width:560px;border-collapse:collapse;table-layout:fixed">
<tr><td style="padding:0 4px 16px"><table role="presentation" cellpadding="0" cellspacing="0" style="border-collapse:collapse"><tr>{{if .LogoURL}}<td style="padding:0 12px 0 0;vertical-align:middle"><img data-shop-logo src="{{.LogoURL}}" alt="{{.SiteName}}" width="36" height="36" style="display:block;width:36px;height:36px;object-fit:contain;border:0;border-radius:6px"></td>{{end}}<td class="email-brand" style="vertical-align:middle;font-size:19px;line-height:1.4;font-weight:700;color:#192b36;overflow-wrap:anywhere">{{.SiteName}}</td></tr></table></td></tr>
<tr><td><table role="presentation" cellpadding="0" cellspacing="0" width="100%" style="width:100%;table-layout:fixed;border-collapse:separate;border-spacing:0;background:#ffffff;border:1px solid #dfe5eb;border-radius:14px;overflow:hidden">
<tr><td style="height:4px;font-size:0;line-height:0;background:{{.Accent}};border-radius:14px 14px 0 0">&nbsp;</td></tr>
<tr><td class="email-padding" style="padding:30px 32px 34px">
<span data-email-status style="display:inline-block;padding:5px 12px;border:1px solid {{.BadgeBorder}};border-radius:999px;background:{{.BadgeBackground}};color:{{.BadgeColor}};font-size:12px;line-height:1.5;font-weight:600">&#9679;&nbsp; {{.Badge}}</span>
<h1 class="email-heading" style="margin:16px 0 18px;font-size:25px;line-height:1.4;letter-spacing:-.3px;font-weight:700;overflow-wrap:anywhere;color:#192b36">{{.Title}}</h1>`

const emailLayoutEnd = `
</td></tr></table></td></tr>
<tr><td style="padding:18px 4px 0;font-size:12px;line-height:1.8;color:#60717d;overflow-wrap:anywhere">{{.HelpText}}{{if .SupportURL}} <a href="{{.SupportURL}}" style="color:#17658c;text-decoration:underline">{{.SupportLabel}}</a>{{end}}{{if .SiteURL}}<div style="margin-top:5px">{{.SiteURL}}</div>{{end}}</td></tr>
</table><!--[if mso]></td></tr></table><![endif]-->
</td></tr></table></body></html>`

type emailLayoutData struct {
	Locale, Title, SiteName, SiteURL, LogoURL               string
	Accent, Badge, BadgeBorder, BadgeBackground, BadgeColor string
	HelpText, SupportURL, SupportLabel                      string
}

func newEmailLayout(locale, title, badge string, brand mailbrand.Brand) emailLayoutData {
	data := emailLayoutData{
		Locale: normalizeLocale(locale), Title: title, Badge: badge,
		SiteName: strings.TrimSpace(brand.SiteName),
		SiteURL:  strings.TrimSpace(brand.SiteURL),
		LogoURL:  mailbrand.SafeLogoURL(brand.SiteURL, brand.LogoURL),
		Accent:   "#1d6795", BadgeBorder: "#bfdbfe", BadgeBackground: "#eff6ff", BadgeColor: "#1d4f83",
	}
	switch data.Locale {
	case i18n.LocaleTW:
		data.HelpText, data.SupportLabel = "需要協助？", "查看幫助"
	case i18n.LocaleEN:
		data.HelpText, data.SupportLabel = "Need help?", "Visit help"
	default:
		data.HelpText, data.SupportLabel = "需要帮助？", "查看帮助"
	}
	if origin := safeEmailOrigin(brand.SiteURL); origin != "" {
		data.SupportURL = origin + "/blog"
	}
	if raw := strings.TrimSpace(brand.ReplyTo); !hasUnsafeEmailURLText(raw) {
		if address, err := mail.ParseAddress(raw); err == nil {
			data.SupportURL = (&url.URL{Scheme: "mailto", Opaque: address.Address}).String()
			data.SupportLabel = address.Address
		}
	}
	return data
}

func hasUnsafeEmailURLText(value string) bool {
	return strings.ContainsAny(value, "\\<>\"'`") || strings.IndexFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) >= 0
}

// A CTA is constructed from the resolved shop origin, never an upstream URL.
// Query strings, credentials, fragments and path-bearing base URLs are rejected.
func safeEmailOrigin(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || hasUnsafeEmailURLText(raw) {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return ""
	}
	return u.Scheme + "://" + u.Host
}
