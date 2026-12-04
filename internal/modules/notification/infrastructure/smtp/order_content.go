package smtp

import (
	"strings"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/i18n"
	notificationcontract "github.com/dujiao-next/internal/modules/notification/contract"
	settingsmessaging "github.com/dujiao-next/internal/modules/settings/schema/messaging"
)

func orderEmailScene(input notificationcontract.OrderStatusEmailInput, setting settingsmessaging.OrderEmailTemplateSetting) settingsmessaging.OrderEmailSceneTemplate {
	switch strings.ToLower(strings.TrimSpace(input.Status)) {
	case constants.OrderStatusPaid:
		return setting.Templates.Paid
	case constants.OrderStatusDelivered, constants.OrderStatusCompleted:
		if strings.TrimSpace(input.FulfillmentInfo) != "" {
			return setting.Templates.DeliveredWithContent
		}
		return setting.Templates.Delivered
	case constants.OrderStatusRefunded:
		return setting.Templates.Refunded
	case constants.OrderStatusPartiallyRefunded:
		return setting.Templates.PartiallyRefunded
	default:
		return setting.Templates.Default
	}
}

// Only an exact, known built-in body may use the compact HTML presentation.
// Custom bodies (including nearly identical ones) are preserved in full.
// Subject and plain-text body are never rewritten here.
func buildOrderStatusHTMLForTemplate(input notificationcontract.OrderStatusEmailInput, locale, subject, body string, setting *settingsmessaging.OrderEmailTemplateSetting) (string, error) {
	defaults := settingsmessaging.DefaultOrderEmailTemplateSetting()
	active := defaults
	if setting != nil {
		active = *setting
		actual := settingsmessaging.ResolveOrderEmailLocaleTemplate(orderEmailScene(input, active), normalizeLocale(locale))
		builtIn := settingsmessaging.ResolveOrderEmailLocaleTemplate(orderEmailScene(input, defaults), normalizeLocale(locale))
		if actual.Body != builtIn.Body {
			return buildOrderStatusHTML(input, locale, subject, body)
		}
	}
	intro, compactBody := compactDefaultOrderContent(input, locale, active)
	return renderOrderStatusHTML(input, locale, subject, intro, compactBody)
}

func compactDefaultOrderContent(input notificationcontract.OrderStatusEmailInput, locale string, setting settingsmessaging.OrderEmailTemplateSetting) (string, string) {
	status := strings.ToLower(strings.TrimSpace(input.Status))
	labels := struct{ updated, paid, delivered, refunded, partial, delivery, instructions, reason string }{}
	switch normalizeLocale(locale) {
	case i18n.LocaleTW:
		labels = struct{ updated, paid, delivered, refunded, partial, delivery, instructions, reason string }{"訂單狀態已更新，請查看訂單詳情。", "已收到您的付款，將盡快完成交付。", "您的商品已交付，感謝您的購買。", "訂單已退款，請查看退款詳情。", "訂單已部分退款，請查看退款詳情。", "交付內容", "使用說明", "退款原因"}
	case i18n.LocaleEN:
		labels = struct{ updated, paid, delivered, refunded, partial, delivery, instructions, reason string }{"Your order status has been updated. View the order for details.", "We have received your payment and will deliver soon.", "Your item has been delivered. Thank you for your purchase.", "Your order has been refunded. View the refund details below.", "Your order has been partially refunded. View the refund details below.", "Delivery content", "Usage instructions", "Refund reason"}
	default:
		labels = struct{ updated, paid, delivered, refunded, partial, delivery, instructions, reason string }{"订单状态已更新，请查看订单详情。", "我们已收到您的付款，将尽快完成交付。", "您的商品已交付，感谢您的购买。", "订单已退款，请查看退款详情。", "订单已部分退款，请查看退款详情。", "交付内容", "使用说明", "退款原因"}
	}
	intro := labels.updated
	var sections []string
	add := func(label, value string) {
		if value = strings.TrimSpace(value); value != "" {
			sections = append(sections, label+"\n"+value)
		}
	}
	switch status {
	case constants.OrderStatusPaid:
		intro = labels.paid
	case constants.OrderStatusDelivered, constants.OrderStatusCompleted:
		intro = labels.delivered
		add(labels.delivery, input.FulfillmentInfo)
		add(labels.instructions, input.Instructions)
	case constants.OrderStatusRefunded:
		intro = labels.refunded
		add(labels.reason, input.RefundReason)
	case constants.OrderStatusPartiallyRefunded:
		intro = labels.partial
		add(labels.reason, input.RefundReason)
	}
	if input.AttachmentName != "" {
		if tip := strings.TrimSpace(settingsmessaging.ResolveOrderEmailFulfillmentAttachmentTip(setting.FulfillmentAttachmentTip, normalizeLocale(locale))); tip != "" {
			sections = append(sections, tip)
		}
	}
	if input.IsGuest {
		if tip := strings.TrimSpace(settingsmessaging.ResolveOrderEmailGuestTip(setting.GuestTip, normalizeLocale(locale))); tip != "" {
			sections = append(sections, tip)
		}
	}
	return intro, strings.Join(sections, "\n\n")
}
