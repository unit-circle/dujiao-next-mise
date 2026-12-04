package consumer

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/htmltext"
	notificationcontract "github.com/dujiao-next/internal/modules/notification/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

// buildOrderEmailItems reads purchase snapshots only. Like FillOrderItemsFromChildren,
// a populated parent Items slice is authoritative; traversing its children again would
// repeat the same purchased lines. Older orders without parent items use child items.
func buildOrderEmailItems(order *orderdomain.Order, locale string) []notificationcontract.OrderEmailItem {
	if order == nil {
		return nil
	}
	items := order.Items
	if len(items) == 0 {
		for _, child := range order.Children {
			items = append(items, child.Items...)
		}
	}
	locale = orderEmailLocale(locale)
	result := make([]notificationcontract.OrderEmailItem, 0, len(items))
	seen := make(map[uint]bool, len(items))
	for _, item := range items {
		if item.ID > 0 && seen[item.ID] {
			continue
		}
		if item.ID > 0 {
			seen[item.ID] = true
		}
		name := orderEmailPlainText(localizedInstructionsText(item.TitleJSON, locale))
		if name == "" {
			name = "商品"
			if locale == constants.LocaleEnUS {
				name = "Item"
			}
			if item.ProductID > 0 {
				name = fmt.Sprintf("%s #%d", name, item.ProductID)
			}
		}
		sku := orderEmailSpecText(item.SKUSnapshotJSON["spec_values"], locale, 0)
		if sku == "" {
			if code, ok := item.SKUSnapshotJSON["sku_code"].(string); ok && !strings.EqualFold(strings.TrimSpace(code), "DEFAULT") {
				sku = orderEmailPlainText(code)
			}
		}
		result = append(result, notificationcontract.OrderEmailItem{
			Name: name, SKU: sku, Quantity: item.Quantity, Amount: item.TotalPrice,
		})
	}
	return result
}

// Match the mail renderer's language choice, including regional aliases.
func orderEmailLocale(locale string) string {
	lower := strings.ToLower(strings.TrimSpace(locale))
	switch {
	case strings.HasPrefix(lower, "zh-tw"), strings.HasPrefix(lower, "zh-hk"), strings.HasPrefix(lower, "zh-mo"):
		return constants.LocaleZhTW
	case strings.HasPrefix(lower, "en"):
		return constants.LocaleEnUS
	default:
		return constants.LocaleZhCN
	}
}

func orderEmailPlainText(value string) string {
	return strings.Join(strings.Fields(htmltext.StripToPlainText(value)), " ")
}

// Only spec_values and sku_code are eligible for the email summary. Never format
// the whole SKU snapshot or manual-form submission, which may contain credentials.
func orderEmailSpecText(value any, locale string, depth int) string {
	if depth > 4 {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return orderEmailPlainText(typed)
	case json.Number:
		return orderEmailPlainText(typed.String())
	case float64, int, int64:
		return fmt.Sprint(typed)
	case []any:
		var parts []string
		for _, entry := range typed {
			if text := orderEmailSpecText(entry, locale, depth+1); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, " / ")
	case map[string]any:
		return orderEmailSpecMap(jsonmap.JSON(typed), locale, depth)
	case jsonmap.JSON:
		return orderEmailSpecMap(typed, locale, depth)
	default:
		return ""
	}
}

func orderEmailSpecMap(value jsonmap.JSON, locale string, depth int) string {
	for _, language := range []string{constants.LocaleZhCN, constants.LocaleZhTW, constants.LocaleEnUS} {
		if _, ok := value[language]; ok {
			return orderEmailPlainText(localizedInstructionsText(value, locale))
		}
	}
	keys := make([]string, 0, len(value))
	for key := range value {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var parts []string
	for _, key := range keys {
		text := orderEmailSpecText(value[key], locale, depth+1)
		if text == "" {
			continue
		}
		if label := orderEmailPlainText(key); label != "" {
			text = label + ": " + text
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, " / ")
}
