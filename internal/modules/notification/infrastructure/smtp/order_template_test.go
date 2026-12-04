package smtp

import (
	"encoding/json"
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
	notificationcontract "github.com/dujiao-next/internal/modules/notification/contract"
	settingsmessaging "github.com/dujiao-next/internal/modules/settings/schema/messaging"
	"github.com/dujiao-next/internal/shared/mailbrand"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

func syntheticOrderEmail() notificationcontract.OrderStatusEmailInput {
	return notificationcontract.OrderStatusEmailInput{
		OrderNo: "DEMO-20261204-001", DetailKind: "order", Status: constants.OrderStatusDelivered,
		Amount: money.FromDecimal(decimal.NewFromInt(120)), Currency: "CNY",
		SiteName: "unitcircle", SiteURL: "https://shop.example.test",
		MailBrand:       mailbrand.Brand{SiteName: "unitcircle", SiteURL: "https://shop.example.test", LogoURL: "/uploads/logo.png", ReplyTo: "support@example.test"},
		Items:           []notificationcontract.OrderEmailItem{{Name: "Plus", SKU: "菲律宾 / 直接交付", Quantity: 1, Amount: money.FromDecimal(decimal.NewFromInt(120))}},
		FulfillmentInfo: "演示订单已交付。", Instructions: "请在订单详情查看交付状态。",
	}
}

func TestOrderHTMLPreservesEverySceneAndLocale(t *testing.T) {
	settings := settingsmessaging.DefaultOrderEmailTemplateSetting()
	for _, locale := range []string{i18n.LocaleZH, i18n.LocaleTW, i18n.LocaleEN} {
		for _, status := range []string{constants.OrderStatusPaid, constants.OrderStatusFulfilling, constants.OrderStatusDelivered, constants.OrderStatusCompleted, constants.OrderStatusRefunded, constants.OrderStatusPartiallyRefunded} {
			t.Run(locale+"/"+status, func(t *testing.T) {
				input := syntheticOrderEmail()
				input.Status, input.IsGuest = status, true
				input.RefundAmount = money.FromDecimal(decimal.NewFromInt(20))
				input.RefundReason = "合成退款原因"
				subject, plain := buildOrderStatusContentFromTemplate(input, locale, settings)
				html, err := buildOrderStatusHTMLForTemplate(input, locale, subject, plain, &settings)
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range []string{subject, i18n.T(locale, "order.status."+status), "Plus", "菲律宾 / 直接交付", "CNY 120.00", orderLabels(locale).Quantity, `https://shop.example.test/guest/orders/DEMO-20261204-001`, `data-shop-logo`, `max-width:560px`, `background:#f3f4f6`, `mailto:support@example.test`} {
					if !strings.Contains(html, want) {
						t.Errorf("missing %q", want)
					}
				}
				guestTip := settingsmessaging.ResolveOrderEmailGuestTip(settings.GuestTip, locale)
				if !strings.Contains(html, guestTip) {
					t.Fatal("guest query instructions lost")
				}
				if status == constants.OrderStatusDelivered || status == constants.OrderStatusCompleted {
					if !strings.Contains(html, "background:#0d8279") || !strings.Contains(html, input.FulfillmentInfo) || !strings.Contains(html, input.Instructions) {
						t.Fatal("delivered status or contents lost")
					}
				} else if !strings.Contains(html, "background:#1d6795") {
					t.Fatal("non-delivered status lost blue styling")
				}
			})
		}
	}
}

func TestOrderHTMLCustomTextIsEscapedAndNotReplaced(t *testing.T) {
	input := syntheticOrderEmail()
	input.Items[0].Name = `<script>alert(1)</script>`
	input.Items[0].SKU = `<img src=x onerror=alert(1)>`
	input.MailBrand.SiteName = `<b>Custom & Shop</b>`
	input.MailBrand.LogoURL = "https://other.example.test/tracker.png"
	settings := settingsmessaging.DefaultOrderEmailTemplateSetting()
	settings.Templates.DeliveredWithContent.ZHCN.Subject = "自定义标题 {{order_no}}"
	settings.Templates.DeliveredWithContent.ZHCN.Body = "保留管理员正文\n{{fulfillment_info}}\n<script>unsafe</script>"
	input.FulfillmentInfo = "SYNTHETIC-CODE-12345"
	subject, body := buildOrderStatusContentFromTemplate(input, i18n.LocaleZH, settings)
	html, err := buildOrderStatusHTMLForTemplate(input, i18n.LocaleZH, subject, body, &settings)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"自定义标题 DEMO-20261204-001", "保留管理员正文", "SYNTHETIC-CODE-12345", input.Instructions, "&lt;script&gt;", "&lt;b&gt;Custom &amp; Shop&lt;/b&gt;"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{"<script>", "<img", "#ZgotmplZ", "tracker.png"} {
		if strings.Contains(html, bad) {
			t.Errorf("unsafe content rendered: %s", bad)
		}
	}
}

func TestOnlyExactDefaultBodyGetsCompactHTML(t *testing.T) {
	input := syntheticOrderEmail()
	input.IsGuest = true
	input.AttachmentName = "demo.txt"
	for _, locale := range []string{i18n.LocaleZH, i18n.LocaleTW, i18n.LocaleEN} {
		settings := settingsmessaging.DefaultOrderEmailTemplateSetting()
		subject, plain := buildOrderStatusContentFromTemplate(input, locale, settings)
		html, err := buildOrderStatusHTMLForTemplate(input, locale, subject, plain, &settings)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(html, "data-order-intro") || strings.Count(html, input.OrderNo) != 4 {
			t.Fatalf("%s built-in duplicated the order summary", locale)
		}
		for _, want := range []string{input.FulfillmentInfo, input.Instructions, settingsmessaging.ResolveOrderEmailGuestTip(settings.GuestTip, locale), settingsmessaging.ResolveOrderEmailFulfillmentAttachmentTip(settings.FulfillmentAttachmentTip, locale)} {
			if !strings.Contains(html, want) {
				t.Errorf("%s compact body lost %q", locale, want)
			}
		}
		if !strings.HasPrefix(buildOrderPlainBody(input, locale, plain), plain) {
			t.Fatal("plain text was rewritten")
		}
	}
	settings := settingsmessaging.DefaultOrderEmailTemplateSetting()
	settings.Templates.DeliveredWithContent.ZHCN.Body += "\n管理员补充一句"
	subject, plain := buildOrderStatusContentFromTemplate(input, i18n.LocaleZH, settings)
	html, err := buildOrderStatusHTMLForTemplate(input, i18n.LocaleZH, subject, plain, &settings)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "data-order-intro") || !strings.Contains(html, "订单号："+input.OrderNo) || !strings.Contains(html, "管理员补充一句") {
		t.Fatal("nearly-default custom body was simplified")
	}
	settings = settingsmessaging.DefaultOrderEmailTemplateSetting()
	settings.GuestTip.ZHCN = "自定义游客提示"
	settings.FulfillmentAttachmentTip.ZHCN = "自定义附件提示"
	subject, plain = buildOrderStatusContentFromTemplate(input, i18n.LocaleZH, settings)
	html, err = buildOrderStatusHTMLForTemplate(input, i18n.LocaleZH, subject, plain, &settings)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "自定义游客提示") || !strings.Contains(html, "自定义附件提示") {
		t.Fatal("compact body discarded custom tips")
	}
	settings = settingsmessaging.DefaultOrderEmailTemplateSetting()
	settings.Templates.DeliveredWithContent.ENUS.Body = "Custom English body"
	settings.Templates.DeliveredWithContent.ZHCN.Subject = "自定义标题仍需保留"
	subject, plain = buildOrderStatusContentFromTemplate(input, i18n.LocaleZH, settings)
	html, err = buildOrderStatusHTMLForTemplate(input, i18n.LocaleZH, subject, plain, &settings)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "data-order-intro") || !strings.Contains(html, "自定义标题仍需保留") || strings.Contains(html, "Custom English body") {
		t.Fatal("editing another locale or just the subject affected compact default body selection")
	}
}

func TestOrderEmailDetailURLsRemainOnResolvedStorefront(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		guest  bool
		prefix string
	}{
		{"", false, "/orders/"}, {"order", false, "/orders/"}, {"order", true, "/guest/orders/"}, {"recharge", false, "/recharge-orders/"}, {"recharge", true, ""}, {"supplier", false, ""},
	} {
		input := syntheticOrderEmail()
		input.DetailKind, input.IsGuest = tc.kind, tc.guest
		input.SiteURL = "https://attacker.example.test"
		input.MailBrand.SiteURL = "https://tenant.example.test/"
		input.OrderNo = "order/with?special#characters"
		want := ""
		if tc.prefix != "" {
			want = "https://tenant.example.test" + tc.prefix + "order%2Fwith%3Fspecial%23characters"
		}
		if got := orderEmailDetailURL(input); got != want {
			t.Errorf("%s guest=%v: %q != %q", tc.kind, tc.guest, got, want)
		}
	}
	for _, site := range []string{"", "//attacker.test", "javascript:alert(1)", "data:text/html,evil", "https://u:p@shop.test", "https://shop.test/path", "https://shop.test?token=secret", "https://shop.test#secret", "https://shop.test\\@evil.test", "https://shop.test/\nattack"} {
		input := syntheticOrderEmail()
		input.MailBrand.SiteURL = site
		if got := orderEmailDetailURL(input); got != "" {
			t.Errorf("unsafe origin %q -> %q", site, got)
		}
	}
	for _, orderNo := range []string{"", ".", "..", "unsafe\r\nheader", "bad\\path", strings.Repeat("x", 257)} {
		input := syntheticOrderEmail()
		input.OrderNo = orderNo
		if got := orderEmailDetailURL(input); got != "" {
			t.Errorf("unsafe order id accepted: %q", orderNo)
		}
	}
}

func TestOrderEmailUnknownKindHidesCTAAndHelpFallsBack(t *testing.T) {
	input := syntheticOrderEmail()
	input.DetailKind = "unknown"
	input.MailBrand.ReplyTo = "bad\r\nBcc: attacker@example.test"
	html, err := buildOrderStatusHTML(input, i18n.LocaleZH, "测试", "正文")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "data-order-cta") || strings.Contains(html, "mailto:") || !strings.Contains(html, `href="https://shop.example.test/blog"`) {
		t.Fatal("unsafe detail/help target")
	}
	input.DetailKind, input.IsGuest, input.Items = "recharge", false, nil
	html, err = buildOrderStatusHTML(input, i18n.LocaleZH, "充值退款", "正文")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "https://shop.example.test/recharge-orders/") || !strings.Contains(html, "查看充值订单") || strings.Contains(html, "查看兑换码") {
		t.Fatal("wallet recharge used a product delivery CTA")
	}
}

func readEmailAlternatives(t *testing.T, header mail.Header, reader io.Reader) []string {
	t.Helper()
	kind, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil || kind != "multipart/alternative" {
		t.Fatalf("want alternative, got %q: %v", kind, err)
	}
	mr := multipart.NewReader(reader, params["boundary"])
	var result []string
	for _, want := range []string{"text/plain", "text/html"} {
		part, err := mr.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		kind, _, err := mime.ParseMediaType(part.Header.Get("Content-Type"))
		if err != nil || kind != want {
			t.Fatalf("unexpected part %q %v", kind, err)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, strings.ReplaceAll(string(data), "\r\n", "\n"))
	}
	if _, err := mr.NextPart(); err != io.EOF {
		t.Fatalf("unexpected alternative part %v", err)
	}
	return result
}

func TestOrderEmailMIMENestsAlternativeAndPreservesAttachment(t *testing.T) {
	input := syntheticOrderEmail()
	input.AttachmentName, input.AttachmentContent = "演示交付.txt", strings.Repeat("SYNTHETIC-DELIVERY-CODE\n", 100)
	input.FulfillmentInfo = ""
	subject, plain := buildOrderStatusContentFromTemplate(input, i18n.LocaleZH, settingsmessaging.DefaultOrderEmailTemplateSetting())
	html, err := buildOrderStatusHTMLForTemplate(input, i18n.LocaleZH, subject, plain, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := buildOrderEmailMessage("shop@example.test", "buyer@example.test", subject, plain, html, input, i18n.LocaleZH)
	if err != nil {
		t.Fatal(err)
	}
	message, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	kind, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/mixed" {
		t.Fatalf("expected mixed: %q %v", kind, err)
	}
	mr := multipart.NewReader(message.Body, params["boundary"])
	part, err := mr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	bodies := readEmailAlternatives(t, mail.Header(part.Header), part)
	if bodies[0] != buildOrderPlainBody(input, i18n.LocaleZH, plain) || bodies[1] != html {
		t.Fatal("text/HTML changed in nested MIME")
	}
	if strings.Contains(bodies[0], "SYNTHETIC-DELIVERY-CODE") || strings.Contains(bodies[1], "SYNTHETIC-DELIVERY-CODE") {
		t.Fatal("long attachment leaked into the email body")
	}
	part, err = mr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	_, params, err = mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	if err != nil || params["filename"] != input.AttachmentName {
		t.Fatalf("attachment filename lost: %v", err)
	}
	content, err := io.ReadAll(part)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(content), "\r\n", "\n") != input.AttachmentContent {
		t.Fatal("attachment content changed")
	}
	if _, err := mr.NextPart(); err != io.EOF {
		t.Fatalf("unexpected mixed part %v", err)
	}
}

func TestOrderSendFunctionsUseHTMLOverLocalSMTP(t *testing.T) {
	for _, configured := range []bool{false, true} {
		t.Run(map[bool]string{false: "default", true: "configured"}[configured], func(t *testing.T) {
			input := syntheticOrderEmail()
			raw := captureSyntheticSMTP(t, func(service *Service) error {
				if !configured {
					return service.SendOrderStatusEmail("buyer@example.test", input, i18n.LocaleZH)
				}
				settings := settingsmessaging.DefaultOrderEmailTemplateSetting()
				settings.Templates.DeliveredWithContent.ZHCN.Body = "自定义交付正文 {{fulfillment_info}}"
				return service.SendOrderStatusEmailWithTemplate("buyer@example.test", input, i18n.LocaleZH, &settings)
			})
			message, err := mail.ReadMessage(strings.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			bodies := readEmailAlternatives(t, message.Header, message.Body)
			if strings.Contains(bodies[0], "<table") || !strings.Contains(bodies[1], "data-order-cta") || !strings.Contains(bodies[1], "data-shop-logo") {
				t.Fatal("order sender lost plain fallback or HTML layout")
			}
			if configured && (!strings.Contains(bodies[0], "自定义交付正文") || !strings.Contains(bodies[1], "自定义交付正文")) {
				t.Fatal("admin template was not preserved on the sending path")
			}
			for _, body := range bodies {
				for _, want := range []string{input.Instructions, "Plus", "菲律宾 / 直接交付", "120.00", orderEmailDetailURL(input)} {
					if !strings.Contains(body, want) {
						t.Errorf("sending path lost %q", want)
					}
				}
			}
		})
	}
}

func TestOrderAttachmentSenderAndCustomTextSenderStayDistinct(t *testing.T) {
	input := syntheticOrderEmail()
	input.AttachmentName, input.AttachmentContent, input.FulfillmentInfo = "delivery.txt", "SYNTHETIC-ATTACHMENT", ""
	raw := captureSyntheticSMTP(t, func(service *Service) error {
		return service.SendOrderStatusEmailWithTemplate("buyer@example.test", input, i18n.LocaleZH, nil)
	})
	message, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	kind, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/mixed" {
		t.Fatalf("attachment sender lost mixed MIME: %q %v", kind, err)
	}
	reader := multipart.NewReader(message.Body, params["boundary"])
	part, err := reader.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	bodies := readEmailAlternatives(t, mail.Header(part.Header), part)
	if !strings.Contains(bodies[1], "data-order-cta") || !strings.Contains(bodies[0], input.Instructions) || !strings.Contains(bodies[1], input.Instructions) {
		t.Fatal("attachment sender lost HTML CTA")
	}
	part, err = reader.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(part)
	if err != nil || string(data) != input.AttachmentContent {
		t.Fatalf("attachment lost: %v", err)
	}
	raw = captureSyntheticSMTP(t, func(service *Service) error {
		return service.SendCustomEmail("buyer@example.test", "普通通知", "原纯文字内容")
	})
	message, err = mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	kind, _, err = mime.ParseMediaType(message.Header.Get("Content-Type"))
	if err != nil || kind != "text/plain" {
		t.Fatalf("unrelated custom emails must stay text/plain: %q %v", kind, err)
	}
}

// This server is bound to loopback and accepts synthetic messages only.
func captureSyntheticSMTP(t *testing.T, send func(*Service) error) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	messages, errors := make(chan string, 1), make(chan error, 1)
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			errors <- err
			return
		}
		defer connection.Close()
		_ = connection.SetDeadline(time.Now().Add(5 * time.Second))
		protocol := textproto.NewConn(connection)
		_ = protocol.PrintfLine("220 local-test ESMTP")
		for {
			line, err := protocol.ReadLine()
			if err != nil {
				errors <- err
				return
			}
			switch {
			case strings.HasPrefix(line, "EHLO"), strings.HasPrefix(line, "HELO"), strings.HasPrefix(line, "MAIL FROM"), strings.HasPrefix(line, "RCPT TO"):
				_ = protocol.PrintfLine("250 OK")
			case line == "DATA":
				_ = protocol.PrintfLine("354 Send message")
				data, err := protocol.ReadDotBytes()
				if err != nil {
					errors <- err
					return
				}
				messages <- string(data)
				_ = protocol.PrintfLine("250 Accepted")
			case line == "QUIT":
				_ = protocol.PrintfLine("221 Bye")
				return
			default:
				_ = protocol.PrintfLine("500 Unsupported test command")
			}
		}
	}()
	service := New(&config.EmailConfig{Enabled: true, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, From: "shop@example.test"})
	if err := send(service); err != nil {
		t.Fatal(err)
	}
	select {
	case raw := <-messages:
		return raw
	case err := <-errors:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("local SMTP timed out")
	}
	return ""
}

// Optional synthetic previews only; no SMTP, API calls or external images are fetched.
func TestOrderEmailPreviews(t *testing.T) {
	dir := os.Getenv("MISE_ORDER_EMAIL_PREVIEW_DIR")
	if dir == "" {
		t.Skip("set MISE_ORDER_EMAIL_PREVIEW_DIR for synthetic local previews")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]string{}
	for _, scenario := range []string{"delivered", "paid", "guest", "attachment", "recharge-refunded", "long", "zh-TW", "en-US"} {
		input := syntheticOrderEmail()
		locale := i18n.LocaleZH
		if scenario == "zh-TW" {
			locale = i18n.LocaleTW
		}
		if scenario == "en-US" {
			locale = i18n.LocaleEN
		}
		if scenario == "long" {
			input.OrderNo = "DEMO-" + strings.Repeat("0123456789abcdef", 8)
			input.Items[0].Name = strings.Repeat("合成长商品名称与规格需要正确换行", 8)
			input.Items[0].SKU = strings.Repeat("SYNTHETIC-LONG-SKU-", 12)
			input.Items = append(input.Items, notificationcontract.OrderEmailItem{Name: "Codex", SKU: "750 额度 / 直接交付", Quantity: 1, Amount: money.FromDecimal(decimal.NewFromInt(35))})
			input.Amount = money.FromDecimal(decimal.NewFromInt(155))
		}
		if scenario == "paid" {
			input.Status, input.FulfillmentInfo, input.Instructions = constants.OrderStatusPaid, "", ""
		}
		if scenario == "guest" {
			input.IsGuest = true
		}
		if scenario == "attachment" {
			input.FulfillmentInfo = ""
			input.AttachmentName = "demo-delivery.txt"
			input.AttachmentContent = strings.Repeat("SYNTHETIC-CODE\n", 100)
		}
		if scenario == "recharge-refunded" {
			input.DetailKind = "recharge"
			input.Status = constants.OrderStatusRefunded
			input.Items = nil
			input.RefundAmount = input.Amount
			input.RefundReason = "合成充值退款"
		}
		for key, target := range map[string]*string{"MISE_EMAIL_PREVIEW_NAME": &input.MailBrand.SiteName, "MISE_EMAIL_PREVIEW_SITE": &input.MailBrand.SiteURL, "MISE_EMAIL_PREVIEW_LOGO": &input.MailBrand.LogoURL} {
			if v := os.Getenv(key); v != "" {
				*target = v
			}
		}
		input.SiteName, input.SiteURL = input.MailBrand.SiteName, input.MailBrand.SiteURL
		setting := settingsmessaging.DefaultOrderEmailTemplateSetting()
		subject, plain := buildOrderStatusContentFromTemplate(input, locale, setting)
		html, err := buildOrderStatusHTMLForTemplate(input, locale, subject, plain, &setting)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := buildOrderEmailMessage("shop@example.test", "buyer@example.test", subject, plain, html, input, locale)
		if err != nil {
			t.Fatal(err)
		}
		for suffix, content := range map[string]string{".html": html, ".eml": raw} {
			filename := "order-" + scenario + suffix
			if err := os.WriteFile(filepath.Join(dir, filename), []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			manifest[filename] = scenario + " / " + locale
		}
		if scenario == "delivered" {
			verification, err := buildVerifyCodeHTML("012345", constants.VerifyPurposeRegister, i18n.LocaleZH, 10, input.MailBrand)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "verification.html"), []byte(verification), 0600); err != nil {
				t.Fatal(err)
			}
			manifest["verification.html"] = "registration verification / zh-CN / synthetic code 012345"
		}
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}
