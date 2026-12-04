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
var verificationEmailTemplate = template.Must(template.New("verification").Parse(emailLayoutStart + `
<p style="margin:0 0 22px;font-size:15px;line-height:1.85;color:#60717d">{{.Purpose}}</p>
<table role="presentation" cellpadding="0" cellspacing="0" width="100%" style="width:100%;border-collapse:separate;border-spacing:0"><tr><td align="center" style="padding:22px 10px;border:1px solid #dfe5eb;border-radius:10px;background:#f7f9fb">
<div style="margin-bottom:10px;font-size:12px;line-height:1.5;color:#60717d">{{.CodeLabel}}</div>
<div data-verification-code dir="ltr" style="font-family:Consolas,Menlo,monospace;font-size:36px;font-weight:700;line-height:1.45;letter-spacing:6px;color:#192b36;word-break:break-all;user-select:all">{{.Code}}</div>
</td></tr></table>
<p style="margin:18px 0 0;font-size:13px;line-height:1.8;font-weight:700;color:#1b6593">{{.Expiry}}</p>
<p style="margin:8px 0 0;font-size:13px;line-height:1.8;color:#60717d">{{.Instruction}}</p>
<div style="margin-top:24px;padding-top:18px;border-top:1px solid #e5e9ed;font-size:12px;line-height:1.85;color:#60717d"><strong>{{.SafetyLabel}}</strong><br>{{.Safety}}</div>
` + emailLayoutEnd))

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
	title, _ := buildVerifyCodeContent(code, purpose, normalized)
	data := struct {
		emailLayoutData
		Purpose, Code, CodeLabel, Expiry, Safety  string
		Eyebrow, Instruction, SafetyLabel, Footer string
	}{
		emailLayoutData: newEmailLayout(normalized, title, "", brand),
		Code:            code, Expiry: verificationExpiryText(normalized, minutes),
	}
	purposeKey := strings.ToLower(strings.TrimSpace(purpose))
	switch normalized {
	case i18n.LocaleTW:
		data.Eyebrow, data.CodeLabel = "帳戶安全驗證", "您的一次性驗證碼"
		data.Instruction = "返回驗證頁面，輸入或貼上完整驗證碼。"
		data.SafetyLabel, data.Footer = "安全提醒", "這是您本次帳戶操作的驗證通知。"
		data.Safety = "請勿將驗證碼告訴他人。如果不是您本人操作，請忽略這封郵件。"
		data.Purpose = map[string]string{
			"guest_order_claim": "您正在將此信箱的遊客訂單及可核實的待認領款項轉入已登入的帳戶。請確認由您本人發起後，再輸入下方驗證碼。",
			"wallet_withdrawal": "您正在確認錢包提現申請。輸入驗證碼後將凍結申請金額，等待管理員審核並人工打款。",
			"register":          "歡迎加入。請使用下方驗證碼，完成信箱驗證與帳戶註冊。",
			"reset":             "我們收到了重設密碼的請求。請使用下方驗證碼，繼續設定新密碼。",
			"telegram_bind":     "請使用下方驗證碼，確認將您的帳戶綁定至 Telegram。",
			"change_email_old":  "您正在更換信箱。請先驗證目前信箱，確認這是您本人操作。",
			"change_email_new":  "請驗證這個新信箱，以便完成信箱綁定或更換。",
		}[purposeKey]
		if data.Purpose == "" {
			data.Purpose = "請使用下方驗證碼，完成本次信箱驗證。"
		}
	case i18n.LocaleEN:
		data.Eyebrow, data.CodeLabel = "ACCOUNT SECURITY", "YOUR ONE-TIME CODE"
		data.Instruction = "Return to the verification page and enter or paste the complete code."
		data.SafetyLabel, data.Footer = "Keep your account safe", "A verification notice for your account request."
		data.Safety = "Never share this code. If you did not request it, you can ignore this email."
		data.Purpose = map[string]string{
			"register":          "Welcome. Use the code below to verify your email and finish creating your account.",
			"guest_order_claim": "You requested to claim guest orders and verified unclaimed funds for this email into your signed-in account. Only enter this code if you initiated the request.",
			"wallet_withdrawal": "You requested a wallet withdrawal. Entering this code freezes the requested amount for administrator review and manual payout.",
			"reset":             "We received a password reset request. Use the code below to continue setting a new password.",
			"telegram_bind":     "Use the code below to confirm linking your account to Telegram.",
			"change_email_old":  "You requested an email change. Verify your current email to confirm this action is yours.",
			"change_email_new":  "Verify this new email address to finish adding or changing your account email.",
		}[purposeKey]
		if data.Purpose == "" {
			data.Purpose = "Use the code below to complete this email verification."
		}
	default:
		data.Eyebrow, data.CodeLabel = "账户安全验证", "您的一次性验证码"
		data.Instruction = "返回验证页面，输入或粘贴完整验证码。"
		data.SafetyLabel, data.Footer = "安全提醒", "这是您本次账户操作的验证通知。"
		data.Safety = "请勿将验证码告诉他人。如果不是您本人操作，请忽略这封邮件。"
		data.Purpose = map[string]string{
			"register":          "欢迎加入。请使用下方验证码，完成邮箱验证与账户注册。",
			"guest_order_claim": "您正在将此邮箱的游客订单及可核实的待认领款项转入已登录的账户。请确认由您本人发起后，再输入下方验证码。",
			"wallet_withdrawal": "您正在确认钱包提现申请。输入验证码后将冻结申请金额，等待管理员审核并人工打款。",
			"reset":             "我们收到了重置密码的请求。请使用下方验证码，继续设置新密码。",
			"telegram_bind":     "请使用下方验证码，确认将您的账户绑定至 Telegram。",
			"change_email_old":  "您正在更换邮箱。请先验证当前邮箱，确认这是您本人操作。",
			"change_email_new":  "请验证这个新邮箱，以便完成邮箱绑定或更换。",
		}[purposeKey]
		if data.Purpose == "" {
			data.Purpose = "请使用下方验证码，完成本次邮箱验证。"
		}
	}
	data.Badge = data.Eyebrow
	var body bytes.Buffer
	if err := verificationEmailTemplate.Execute(&body, data); err != nil {
		return "", err
	}
	return body.String(), nil
}

func buildAlternativeEmailMessage(from, to, subject, plainBody, htmlBody, replyTo string) (string, error) {
	body, boundary, err := buildAlternativeEmailBody(plainBody, htmlBody)
	if err != nil {
		return "", err
	}
	var message bytes.Buffer
	writeStandardHeaders(&message, from, to, subject, replyTo)
	fmt.Fprintf(&message, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", boundary)
	message.Write(body)
	return message.String(), nil
}

func buildAlternativeEmailBody(plainBody, htmlBody string) ([]byte, string, error) {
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
			return nil, "", err
		}
		encoded := quotedprintable.NewWriter(partWriter)
		if _, err := encoded.Write([]byte(part.content)); err != nil {
			return nil, "", err
		}
		if err := encoded.Close(); err != nil {
			return nil, "", err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return body.Bytes(), writer.Boundary(), nil
}
