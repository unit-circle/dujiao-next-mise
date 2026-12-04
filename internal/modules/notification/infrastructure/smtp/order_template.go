package smtp

import (
	"bytes"
	"fmt"
	"html/template"
	"net/url"
	"strings"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/i18n"
	notificationcontract "github.com/dujiao-next/internal/modules/notification/contract"
)

var orderEmailTemplate = template.Must(template.New("order").Parse(emailLayoutStart + `
{{if .Intro}}<p data-order-intro style="margin:0 0 22px;font-size:15px;line-height:1.85;color:#60717d">{{.Intro}}</p>{{end}}
<table data-order-summary role="presentation" cellpadding="0" cellspacing="0" width="100%" style="width:100%;table-layout:fixed;border-collapse:separate;border-spacing:0;border:1px solid #dfe5eb;border-radius:10px;background:#f7f9fb;overflow:hidden;font-size:14px;line-height:1.65">
<tr><td class="email-label" style="width:34%;padding:12px 16px;color:#60717d;vertical-align:top">{{.Labels.OrderNo}}</td><td style="padding:12px 16px;color:#192b36;overflow-wrap:anywhere">{{.OrderNo}}</td></tr>
{{range .Items}}
<tr><td style="padding:12px 16px;border-top:1px solid #dfe5eb;color:#60717d;vertical-align:top">{{$.Labels.Item}}</td><td style="padding:12px 16px;border-top:1px solid #dfe5eb;font-weight:600;overflow-wrap:anywhere">{{.Name}}</td></tr>
{{if .SKU}}<tr><td style="padding:12px 16px;border-top:1px solid #dfe5eb;color:#60717d;vertical-align:top">{{$.Labels.SKU}}</td><td style="padding:12px 16px;border-top:1px solid #dfe5eb;overflow-wrap:anywhere">{{.SKU}}</td></tr>{{end}}
<tr><td style="padding:12px 16px;border-top:1px solid #dfe5eb;color:#60717d">{{$.Labels.Quantity}}</td><td style="padding:12px 16px;border-top:1px solid #dfe5eb">{{.Quantity}}</td></tr>
<tr><td style="padding:12px 16px;border-top:1px solid #dfe5eb;color:#60717d">{{$.Labels.Subtotal}}</td><td style="padding:12px 16px;border-top:1px solid #dfe5eb;overflow-wrap:anywhere">{{.Amount}}</td></tr>
{{end}}
<tr><td style="padding:12px 16px;border-top:1px solid #dfe5eb;color:#60717d">{{.Labels.Total}}</td><td style="padding:12px 16px;border-top:1px solid #dfe5eb;font-weight:700;overflow-wrap:anywhere">{{.Amount}}</td></tr>
{{if .IsRefund}}<tr><td style="padding:12px 16px;border-top:1px solid #dfe5eb;color:#60717d">{{.Labels.Refund}}</td><td style="padding:12px 16px;border-top:1px solid #dfe5eb;font-weight:700;overflow-wrap:anywhere">{{.RefundAmount}}</td></tr>{{end}}
</table>
{{if .DetailURL}}<div style="margin-top:22px"><a data-order-cta class="email-button" href="{{.DetailURL}}" style="display:inline-block;padding:14px 22px;background:#1b6593;border:1px solid #1b6593;border-radius:8px;color:#ffffff;font-size:15px;font-weight:700;line-height:1.5;text-decoration:none">{{.CTALabel}}</a></div>
<div style="margin-top:13px;font-size:12px;line-height:1.8;overflow-wrap:anywhere;word-break:break-all"><a data-order-link href="{{.DetailURL}}" style="color:#60717d;text-decoration:underline">{{.DetailURL}}</a></div>{{end}}
{{if .Body}}<div data-order-body style="margin-top:24px;padding-top:20px;border-top:1px solid #e5e9ed;white-space:pre-wrap;overflow-wrap:anywhere;word-break:break-word;font-size:14px;line-height:1.85;color:#60717d">{{.Body}}</div>{{end}}
` + emailLayoutEnd))

type orderEmailLabels struct {
	OrderNo, Item, SKU, Quantity, Subtotal, Total, Refund, ViewOrder, ViewDelivery, ViewRecharge string
}

func orderLabels(locale string) orderEmailLabels {
	switch normalizeLocale(locale) {
	case i18n.LocaleTW:
		return orderEmailLabels{"訂單號", "商品", "規格", "數量", "商品金額", "訂單金額", "退款金額", "查看訂單", "查看兌換碼或交付詳情", "查看充值訂單"}
	case i18n.LocaleEN:
		return orderEmailLabels{"Order number", "Item", "Option", "Quantity", "Item total", "Order total", "Refund amount", "View order", "View codes or delivery details", "View recharge order"}
	default:
		return orderEmailLabels{"订单号", "商品", "规格", "数量", "商品金额", "订单金额", "退款金额", "查看订单", "查看兑换码或交付详情", "查看充值订单"}
	}
}

func appendDefaultOrderInstructions(input notificationcontract.OrderStatusEmailInput, body string) string {
	if instructions := strings.TrimSpace(input.Instructions); instructions != "" {
		return strings.TrimRight(body, "\n") + "\n\n" + instructions
	}
	return body
}

// Plain-text readers receive the same safe order facts and destination as HTML.
// The administrator's original body is retained verbatim at the beginning.
func buildOrderPlainBody(input notificationcontract.OrderStatusEmailInput, locale, body string) string {
	labels := orderLabels(locale)
	var result strings.Builder
	result.WriteString(body)
	for _, item := range input.Items {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = labels.Item
		}
		fmt.Fprintf(&result, "\n\n%s: %s", labels.Item, name)
		if strings.TrimSpace(item.SKU) != "" {
			fmt.Fprintf(&result, "\n%s: %s", labels.SKU, item.SKU)
		}
		fmt.Fprintf(&result, "\n%s: %d\n%s: %s %s", labels.Quantity, item.Quantity, labels.Subtotal, input.Currency, item.Amount.String())
	}
	if detailURL := orderEmailDetailURL(input); detailURL != "" {
		fmt.Fprintf(&result, "\n\n%s:\n%s", orderEmailCTALabel(input, locale), detailURL)
	}
	return result.String()
}

func orderEmailCTALabel(input notificationcontract.OrderStatusEmailInput, locale string) string {
	labels := orderLabels(locale)
	if input.DetailKind == "recharge" {
		return labels.ViewRecharge
	}
	status := strings.ToLower(strings.TrimSpace(input.Status))
	if status == constants.OrderStatusDelivered || status == constants.OrderStatusCompleted {
		return labels.ViewDelivery
	}
	return labels.ViewOrder
}

func orderEmailDetailURL(input notificationcontract.OrderStatusEmailInput) string {
	origin := safeEmailOrigin(input.MailBrand.SiteURL)
	orderNo := strings.TrimSpace(input.OrderNo)
	if origin == "" || orderNo == "" || orderNo == "." || orderNo == ".." || len(orderNo) > 256 || hasUnsafeEmailURLText(orderNo) {
		return ""
	}
	var path string
	switch input.DetailKind {
	case "", "order":
		path = "/orders/"
		if input.IsGuest {
			path = "/guest/orders/"
		}
	case "recharge":
		if input.IsGuest { // Wallet recharge is an authenticated-account resource.
			return ""
		}
		path = "/recharge-orders/"
	default:
		return ""
	}
	return origin + path + url.PathEscape(orderNo)
}

func buildOrderStatusHTML(input notificationcontract.OrderStatusEmailInput, locale, subject, body string) (string, error) {
	return renderOrderStatusHTML(input, locale, subject, "", body)
}

func renderOrderStatusHTML(input notificationcontract.OrderStatusEmailInput, locale, subject, intro, body string) (string, error) {
	status := strings.ToLower(strings.TrimSpace(input.Status))
	statusKey := "order.status." + status
	badge := i18n.T(normalizeLocale(locale), statusKey)
	if badge == statusKey {
		badge = input.Status
	}
	brand := input.MailBrand
	if strings.TrimSpace(brand.SiteName) == "" {
		brand.SiteName = input.SiteName
	}
	labels := orderLabels(locale)
	type itemView struct {
		Name, SKU, Amount string
		Quantity          int
	}
	data := struct {
		emailLayoutData
		Labels                                                          orderEmailLabels
		OrderNo, Amount, RefundAmount, Intro, Body, DetailURL, CTALabel string
		Items                                                           []itemView
		IsRefund                                                        bool
	}{
		emailLayoutData: newEmailLayout(locale, subject, badge, brand),
		Labels:          labels, OrderNo: input.OrderNo,
		Amount:       strings.TrimSpace(input.Currency + " " + input.Amount.String()),
		RefundAmount: strings.TrimSpace(input.Currency + " " + input.RefundAmount.String()),
		Intro:        intro, Body: body, DetailURL: orderEmailDetailURL(input), CTALabel: orderEmailCTALabel(input, locale),
		IsRefund: status == constants.OrderStatusRefunded || status == constants.OrderStatusPartiallyRefunded,
	}
	if status == constants.OrderStatusDelivered || status == constants.OrderStatusCompleted {
		data.Accent, data.BadgeBorder, data.BadgeBackground, data.BadgeColor = "#0d8279", "#a7f3d0", "#ecfdf5", "#047857"
	}
	for _, item := range input.Items {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = labels.Item
		}
		data.Items = append(data.Items, itemView{
			Name: name, SKU: item.SKU, Quantity: item.Quantity,
			Amount: strings.TrimSpace(input.Currency + " " + item.Amount.String()),
		})
	}
	var output bytes.Buffer
	if err := orderEmailTemplate.Execute(&output, data); err != nil {
		return "", err
	}
	return output.String(), nil
}
