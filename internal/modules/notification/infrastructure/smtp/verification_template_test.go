package smtp

import (
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/i18n"
	"github.com/dujiao-next/internal/shared/mailbrand"
)

func TestVerificationHTMLBrandForEveryPurposeAndLocale(t *testing.T) {
	purposes := []string{constants.VerifyPurposeRegister, constants.VerifyPurposeReset, constants.VerifyPurposeTelegramBind, constants.VerifyPurposeChangeEmailOld, constants.VerifyPurposeChangeEmailNew, "guest_order_claim", "wallet_withdrawal"}
	for _, locale := range []string{i18n.LocaleZH, i18n.LocaleTW, i18n.LocaleEN} {
		for _, purpose := range purposes {
			t.Run(locale+"/"+purpose, func(t *testing.T) {
				brand := mailbrand.Brand{SiteName: "Example & Shop", SiteURL: "https://shop.example.test", LogoURL: "/uploads/logo.png"}
				html, err := buildVerifyCodeHTML("012345", purpose, locale, 7, brand)
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range []string{`data-shop-logo src="https://shop.example.test/uploads/logo.png"`, `alt="Example &amp; Shop"`, `lang="` + locale + `"`, verificationExpiryText(locale, 7), "@media(max-width:480px)", "max-width:560px"} {
					if !strings.Contains(html, want) {
						t.Errorf("missing %q", want)
					}
				}
				if strings.Count(html, ">012345</div>") != 1 || strings.Contains(html, "0 1 2 3 4 5") {
					t.Fatal("the verification code must remain one complete, selectable text node")
				}
			})
		}
		oldHTML, _ := buildVerifyCodeHTML("012345", constants.VerifyPurposeChangeEmailOld, locale, 7, mailbrand.Brand{})
		newHTML, _ := buildVerifyCodeHTML("012345", constants.VerifyPurposeChangeEmailNew, locale, 7, mailbrand.Brand{})
		if oldHTML == newHTML {
			t.Fatalf("%s email-change purposes must remain distinguishable", locale)
		}
	}
}

func TestVerificationHTMLRejectsUnsafeLogoAtRenderBoundary(t *testing.T) {
	for _, logo := range []string{"https://other.example.test/logo.png", "javascript:alert(1)", "data:image/png;base64,AAAA", "/logo.svg", `/logo.png" onerror="alert(1)`} {
		html, err := buildVerifyCodeHTML("012345", constants.VerifyPurposeRegister, i18n.LocaleZH, 7, mailbrand.Brand{SiteName: "Example Shop", SiteURL: "https://shop.example.test", LogoURL: logo})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(html, "<img") || strings.Contains(html, "#ZgotmplZ") {
			t.Fatalf("unsafe or unsupported logo was rendered: %q", logo)
		}
		if !strings.Contains(html, "Example Shop") {
			t.Fatal("textual brand must survive an unavailable logo")
		}
	}
}

// Optional local preview only: no SMTP, API calls, or image retrieval occurs.
func TestVerificationEmailPreview(t *testing.T) {
	destination := os.Getenv("MISE_EMAIL_PREVIEW")
	if destination == "" {
		t.Skip("set MISE_EMAIL_PREVIEW to render a local synthetic preview")
	}
	value := func(key, fallback string) string {
		if v := os.Getenv(key); v != "" {
			return v
		}
		return fallback
	}
	brand := mailbrand.Brand{SiteName: value("MISE_EMAIL_PREVIEW_NAME", "Example Shop"), SiteURL: value("MISE_EMAIL_PREVIEW_SITE", "https://shop.example.test"), LogoURL: value("MISE_EMAIL_PREVIEW_LOGO", "/uploads/logo.png")}
	html, err := buildVerifyCodeHTML("012345", constants.VerifyPurposeRegister, i18n.LocaleZH, 10, brand)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destination, []byte(html), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestVerificationHTMLPurposeExpiryAndEscaping(t *testing.T) {
	for _, tc := range []struct{ locale, purpose, title, expiry string }{
		{i18n.LocaleZH, constants.VerifyPurposeRegister, "注册验证码", "有效期 7 分钟"},
		{i18n.LocaleTW, constants.VerifyPurposeReset, "重置密碼驗證碼", "有效期 7 分鐘"},
		{i18n.LocaleEN, constants.VerifyPurposeChangeEmailNew, "Change Email Code", "Valid for 7 minutes"},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			html, err := buildVerifyCodeHTML("012345", tc.purpose, tc.locale, 7, mailbrand.Brand{SiteName: `<img src=x onerror=alert(1)>`, SiteURL: "https://shop.example.test"})
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{tc.title, tc.expiry, ">012345</div>", "font-size:36px", "name=\"viewport\"", "https://shop.example.test", "&lt;img"} {
				if !strings.Contains(html, want) {
					t.Errorf("missing required email content %q", want)
				}
			}
			if strings.Contains(html, "<img") || strings.Contains(html, "Dujiao-Next") {
				t.Error("email contains unescaped markup or an unrelated brand")
			}
		})
	}
}

func TestAlternativeEmailRoundTrip(t *testing.T) {
	plain := "验证码：012345\n有效期 7 分钟"
	html := "<h1>验证码</h1><strong>012345</strong>"
	raw, err := buildAlternativeEmailMessage("shop@example.test", "buyer@example.test", "验证码", plain, html, "support@example.test")
	if err != nil {
		t.Fatal(err)
	}
	message, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	contentType, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	if err != nil || contentType != "multipart/alternative" {
		t.Fatalf("unexpected content type: %s (%v)", contentType, err)
	}
	if message.Header.Get("Reply-To") != "support@example.test" {
		t.Fatal("reply-to was not preserved")
	}
	reader := multipart.NewReader(message.Body, params["boundary"])
	for _, want := range []string{plain, html} {
		part, err := reader.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(part)
		if err != nil {
			t.Fatal(err)
		}
		if strings.ReplaceAll(string(body), "\r\n", "\n") != want {
			t.Fatal("email text changed during MIME encoding")
		}
	}
	if _, err := reader.NextPart(); err != io.EOF {
		t.Fatalf("unexpected extra MIME part: %v", err)
	}
}

func TestVerifyCodeSkipsPlaceholderWithoutSMTP(t *testing.T) {
	if err := (&Service{}).SendVerifyCode("telegram_6059928735@login.local", "012345", "register", i18n.LocaleZH, mailbrand.Brand{}); err != nil {
		t.Fatalf("placeholder recipient should be skipped: %v", err)
	}
}

func TestSendVerifyCodeUsesConfiguredExpiryAndAlternativeParts(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	message := make(chan string, 1)
	serverError := make(chan error, 1)
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			serverError <- err
			return
		}
		defer connection.Close()
		_ = connection.SetDeadline(time.Now().Add(5 * time.Second))
		protocol := textproto.NewConn(connection)
		_ = protocol.PrintfLine("220 local-test ESMTP")
		for {
			line, err := protocol.ReadLine()
			if err != nil {
				serverError <- err
				return
			}
			switch {
			case strings.HasPrefix(line, "EHLO"), strings.HasPrefix(line, "HELO"), strings.HasPrefix(line, "MAIL FROM"), strings.HasPrefix(line, "RCPT TO"):
				_ = protocol.PrintfLine("250 OK")
			case line == "DATA":
				_ = protocol.PrintfLine("354 Send message")
				data, err := protocol.ReadDotBytes()
				if err != nil {
					serverError <- err
					return
				}
				message <- string(data)
				_ = protocol.PrintfLine("250 Accepted")
			case line == "QUIT":
				_ = protocol.PrintfLine("221 Bye")
				return
			default:
				_ = protocol.PrintfLine("500 Unsupported test command")
			}
		}
	}()
	service := New(&config.EmailConfig{
		Enabled: true, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		From: "mailer@example.test", VerifyCode: config.VerifyCodeConfig{ExpireMinutes: 7},
	})
	if err := service.SendVerifyCode("buyer@example.test", "012345", constants.VerifyPurposeRegister, i18n.LocaleZH, mailbrand.Brand{
		SiteName: "测试商店", SiteURL: "https://shop.example.test", LogoURL: "/uploads/logo.png",
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-serverError:
		t.Fatal(err)
	case raw := <-message:
		mailMessage, err := mail.ReadMessage(strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		kind, params, err := mime.ParseMediaType(mailMessage.Header.Get("Content-Type"))
		if err != nil || kind != "multipart/alternative" {
			t.Fatalf("verification mail should have two content formats: %s %v", kind, err)
		}
		reader := multipart.NewReader(mailMessage.Body, params["boundary"])
		for range 2 {
			part, err := reader.NextPart()
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(part)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"012345", "有效期 7 分钟", "测试商店"} {
				if !strings.Contains(string(body), want) {
					t.Errorf("SMTP delivery lost %q", want)
				}
			}
			if strings.HasPrefix(part.Header.Get("Content-Type"), "text/html") && !strings.Contains(string(body), `data-shop-logo src="https://shop.example.test/uploads/logo.png"`) {
				t.Error("HTML logo was lost on the real SMTP delivery path")
			}
			if strings.HasPrefix(part.Header.Get("Content-Type"), "text/plain") && strings.Contains(string(body), "<img") {
				t.Error("plain-text fallback must not contain HTML markup")
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("local SMTP server did not receive the test message")
	}
}
