package smtp

import (
	"bytes"
	"fmt"
	"html/template"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"
	"strings"

	"github.com/dujiao-next/internal/i18n"
	"github.com/dujiao-next/internal/shared/mailbrand"
)

// Inline styles and a table layout keep the code readable in email clients that
// strip document styles. The code remains a single selectable text node.
var verificationEmailTemplate = template.Must(template.New("verification").Parse(`<!doctype html>
<html lang="{{.Locale}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.Title}}</title></head>
<body style="margin:0;padding:0;background:#f1f5f9;color:#172b4d;font-family:Arial,'Microsoft YaHei',sans-serif">
<div style="display:none;max-height:0;overflow:hidden;opacity:0">{{.Title}} · {{.Expiry}}</div>
<table role="presentation" style="width:100%;border-collapse:collapse"><tr><td align="center" style="padding:28px 12px">
<table role="presentation" style="width:100%;max-width:520px;border-collapse:separate;border-spacing:0;border:1px solid #dce5ef;border-radius:16px;background:#ffffff;overflow:hidden">
<tr><td style="padding:26px 24px 20px;border-bottom:1px solid #e8eef5"><div style="font-size:15px;font-weight:700;color:#1971c2;overflow-wrap:anywhere">{{.SiteName}}</div><h1 style="margin:14px 0 0;font-size:24px;line-height:1.4;font-weight:700;color:#172b4d">{{.Title}}</h1></td></tr>
<tr><td style="padding:24px"><p style="margin:0 0 20px;font-size:15px;line-height:1.8;color:#4b5b73">{{.Purpose}}</p>
<table role="presentation" style="width:100%;border-collapse:separate;border-spacing:0"><tr><td align="center" style="padding:22px 10px;border:1px solid #a5d8ff;border-radius:12px;background:#edf7ff">
<div style="margin-bottom:10px;font-size:12px;line-height:1.5;font-weight:700;color:#1864ab">{{.CodeLabel}}</div>
<div data-verification-code style="font-family:Consolas,Menlo,monospace;font-size:36px;font-weight:700;line-height:1.4;letter-spacing:6px;color:#102a43;word-break:break-all;user-select:all">{{.Code}}</div>
</td></tr></table>
<p style="margin:18px 0 0;font-size:14px;line-height:1.8;font-weight:700;color:#1971c2">{{.Expiry}}</p>
<p style="margin:12px 0 0;font-size:13px;line-height:1.8;color:#66758b">{{.Safety}}</p>
</td></tr><tr><td style="padding:18px 24px;background:#f8fafc;border-top:1px solid #e8eef5;font-size:12px;line-height:1.8;color:#66758b;overflow-wrap:anywhere">{{.SiteName}}{{if .SiteURL}}<br>{{.SiteURL}}{{end}}</td></tr>
</table></td></tr></table></body></html>`))

func verificationExpiryText(locale string, minutes int) string {
	switch normalizeLocale(locale) {
	case i18n.LocaleTW:
		return fmt.Sprintf("有效期 %d 分鐘，請儘快完成驗證。", minutes)
	case i18n.LocaleEN:
		return fmt.Sprintf("Valid for %d minutes. Complete verification before it expires.", minutes)
	default:
		return fmt.Sprintf("有效期 %d 分钟，请尽快完成验证。", minutes)
	}
}

func buildVerifyCodeHTML(code, purpose, locale string, minutes int, brand mailbrand.Brand) (string, error) {
	normalized := normalizeLocale(locale)
	title, plainBody := buildVerifyCodeContent(code, purpose, normalized)
	purposeText := strings.SplitN(plainBody, "\n\n", 2)
	data := struct {
		Locale, Title, Purpose, Code, CodeLabel, Expiry, Safety, SiteName, SiteURL string
	}{
		Locale: normalized, Title: title, Code: code,
		Expiry:   verificationExpiryText(normalized, minutes),
		SiteName: strings.TrimSpace(brand.SiteName), SiteURL: strings.TrimSpace(brand.SiteURL),
	}
	if len(purposeText) > 1 {
		data.Purpose = purposeText[1]
	}
	switch normalized {
	case i18n.LocaleTW:
		data.CodeLabel = "您的驗證碼"
		data.Safety = "請勿將驗證碼告訴他人。如果不是您本人操作，請忽略這封郵件。"
	case i18n.LocaleEN:
		data.CodeLabel = "YOUR VERIFICATION CODE"
		data.Safety = "Never share this code. If you did not request it, you can ignore this email."
	default:
		data.CodeLabel = "您的验证码"
		data.Safety = "请勿将验证码告诉他人。如果不是您本人操作，请忽略这封邮件。"
	}
	var body bytes.Buffer
	if err := verificationEmailTemplate.Execute(&body, data); err != nil {
		return "", err
	}
	return body.String(), nil
}

func buildAlternativeEmailMessage(from, to, subject, plainBody, htmlBody, replyTo string) (string, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, part := range []struct{ contentType, content string }{
		{"text/plain; charset=UTF-8", plainBody},
		{"text/html; charset=UTF-8", htmlBody},
	} {
		header := textproto.MIMEHeader{}
		header.Set("Content-Type", part.contentType)
		header.Set("Content-Transfer-Encoding", "quoted-printable")
		partWriter, err := writer.CreatePart(header)
		if err != nil {
			return "", err
		}
		encoded := quotedprintable.NewWriter(partWriter)
		if _, err := encoded.Write([]byte(part.content)); err != nil {
			return "", err
		}
		if err := encoded.Close(); err != nil {
			return "", err
		}
	}
	if err := writer.Close(); err != nil {
		return "", err
	}
	var message bytes.Buffer
	writeStandardHeaders(&message, from, to, subject, replyTo)
	fmt.Fprintf(&message, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", writer.Boundary())
	message.Write(body.Bytes())
	return message.String(), nil
}
