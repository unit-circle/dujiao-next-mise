package consumer

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	userstore "github.com/dujiao-next/internal/modules/identity/user/infrastructure/gormstore"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	settingsstore "github.com/dujiao-next/internal/modules/settings/infrastructure/gormstore"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	walletstore "github.com/dujiao-next/internal/modules/wallet/infrastructure/gormstore"
	"github.com/dujiao-next/internal/queue"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/mailbrand"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

func emailSnapshotAmount(value string) money.Amount {
	return money.FromDecimal(decimal.RequireFromString(value))
}

func TestHandleOrderStatusEmailIncludesLocalizedPurchaseSnapshots(t *testing.T) {
	for _, locale := range []struct{ code, name, sku string }{
		{"zh-CN", "订阅商品", "菲律宾"},
		{"zh-TW", "訂閱商品", "菲律賓"},
		{"en-US", "Subscription", "Philippines"},
	} {
		for _, fulfillment := range []string{constants.FulfillmentTypeAuto, constants.FulfillmentTypeUpstream} {
			t.Run(locale.code+"/"+fulfillment, func(t *testing.T) {
				item := orderdomain.OrderItem{
					ID: 11, OrderID: 21, ProductID: 18, SKUID: 37, Quantity: 5,
					TitleJSON: jsonmap.JSON{"zh-CN": "订阅商品", "zh-TW": "訂閱商品", "en-US": "Subscription"},
					SKUSnapshotJSON: jsonmap.JSON{"sku_code": "subscription-code", "spec_values": jsonmap.JSON{
						"zh-CN": "菲律宾", "zh-TW": "菲律賓", "en-US": "Philippines",
					}, "account_credential": "PRIVATE-SNAPSHOT-CREDENTIAL"},
					UnitPrice: emailSnapshotAmount("120.00"), OriginalTotalPrice: emailSnapshotAmount("600.00"),
					TotalPrice: emailSnapshotAmount("575.00"), CostPrice: emailSnapshotAmount("7777.77"),
					FulfillmentType: fulfillment, ManualFormSubmissionJSON: jsonmap.JSON{"session": "PRIVATE-SUBMITTED-SESSION"},
					InstructionsJSON: jsonmap.JSON{locale.code: "<p>Saved instructions</p>"},
				}
				if fulfillment == constants.FulfillmentTypeUpstream {
					item.Quantity = 1
					item.TotalPrice = emailSnapshotAmount("120.00")
					item.SKUSnapshotJSON["sku_code"] = "subscription-direct"
				}
				resellerID := uint(9)
				order := &orderdomain.Order{ID: 20, OrderNo: "ORDER-SNAPSHOT", GuestEmail: "buyer@example.test", GuestLocale: locale.code,
					Currency: "CNY", TotalAmount: item.TotalPrice, Items: []orderdomain.OrderItem{item},
					Children:    []orderdomain.Order{{ID: 21, Items: []orderdomain.OrderItem{item}}},
					Fulfillment: &fulfillmentdomain.Fulfillment{Payload: "SAVED-DELIVERY"}, ResellerID: &resellerID, ResellerDomain: "tenant.example.test"}
				sender := &orderStatusEmailSenderStub{}
				brand := &orderEmailBrandResolverStub{brand: mailbrand.Brand{
					SiteName: "Tenant Store", SiteURL: "https://tenant.example.test", LogoURL: "https://tenant.example.test/logo.png",
					FromName: "Tenant Store", ReplyTo: "support@tenant.example.test",
				}}
				worker := &Consumer{Container: &container.Container{EmailBrandResolver: brand},
					orderReader: orderStatusEmailWorkerOrderRepoStub{order: order}, emailSender: sender}
				task, err := queue.NewOrderStatusEmailTask(queue.OrderStatusEmailPayload{OrderID: order.ID, Status: constants.OrderStatusDelivered})
				if err != nil {
					t.Fatal(err)
				}
				if err := worker.handleOrderStatusEmail(context.Background(), task); err != nil {
					t.Fatal(err)
				}
				if sender.calls != 1 || sender.locale != locale.code || sender.to != order.GuestEmail || sender.input.DetailKind != "order" || len(sender.input.Items) != 1 {
					t.Fatalf("unexpected sender input: %+v", sender)
				}
				got := sender.input.Items[0]
				if got.Name != locale.name || got.SKU != locale.sku || got.Quantity != item.Quantity || got.Amount.String() != item.TotalPrice.String() {
					t.Fatalf("purchase snapshot mismatch: %+v", got)
				}
				if sender.input.MailBrand != brand.brand || brand.scope.ResellerID == nil || *brand.scope.ResellerID != resellerID ||
					sender.input.FulfillmentInfo != "SAVED-DELIVERY" || sender.input.Instructions != "Saved instructions" || !sender.input.IsGuest {
					t.Fatalf("brand or delivery context changed: %+v", sender.input)
				}
				serialized, err := json.Marshal(sender.input)
				if err != nil {
					t.Fatal(err)
				}
				for _, private := range []string{"PRIVATE-SNAPSHOT-CREDENTIAL", "PRIVATE-SUBMITTED-SESSION", "7777.77"} {
					if strings.Contains(string(serialized), private) {
						t.Fatalf("email input leaked private field %q", private)
					}
				}
			})
		}
	}
}

func TestBuildOrderEmailItemsDeduplicatesIdentityNotProduct(t *testing.T) {
	first := orderdomain.OrderItem{ID: 1, ProductID: 18, SKUID: 37, Quantity: 2, TotalPrice: emailSnapshotAmount("240.00")}
	second := first
	second.ID = 2
	for _, tc := range []struct {
		name  string
		order *orderdomain.Order
		count int
	}{
		{"nil", nil, 0},
		{"empty", &orderdomain.Order{}, 0},
		{"parent_summary", &orderdomain.Order{Items: []orderdomain.OrderItem{first}, Children: []orderdomain.Order{{Items: []orderdomain.OrderItem{first}}}}, 1},
		{"children_only_same_product_distinct_purchases", &orderdomain.Order{Children: []orderdomain.Order{{Items: []orderdomain.OrderItem{first}}, {Items: []orderdomain.OrderItem{second}}}}, 2},
		{"duplicate_loaded_identity", &orderdomain.Order{Children: []orderdomain.Order{{Items: []orderdomain.OrderItem{first}}, {Items: []orderdomain.OrderItem{first}}}}, 1},
		{"legacy_without_ids_keeps_distinct_lines", &orderdomain.Order{Items: []orderdomain.OrderItem{{ProductID: 18}, {ProductID: 18}}}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := buildOrderEmailItems(tc.order, "en-US")
			if len(got) != tc.count {
				t.Fatalf("want %d items, got %+v", tc.count, got)
			}
		})
	}
}

func TestBuildOrderEmailItemsFallbackAndStructuredSpecifications(t *testing.T) {
	for _, tc := range []struct {
		name, locale string
		item         orderdomain.OrderItem
		wantName     string
		wantSKU      string
	}{
		{name: "missing_chinese_snapshot", locale: "zh-CN", item: orderdomain.OrderItem{ProductID: 18}, wantName: "商品 #18"},
		{name: "missing_traditional_snapshot", locale: "zh-HK", item: orderdomain.OrderItem{ProductID: 18}, wantName: "商品 #18"},
		{name: "missing_english_snapshot", locale: "en-GB", item: orderdomain.OrderItem{ProductID: 18}, wantName: "Item #18"},
		{name: "missing_id", locale: "en-US", wantName: "Item"},
		{name: "fallback_language_and_saved_code", locale: "en-US", item: orderdomain.OrderItem{
			TitleJSON: jsonmap.JSON{"zh-CN": "<b>旧名称</b>"}, SKUSnapshotJSON: jsonmap.JSON{"sku_code": "saved-code"},
		}, wantName: "旧名称", wantSKU: "saved-code"},
		{name: "default_code_hidden", locale: "en-US", item: orderdomain.OrderItem{SKUSnapshotJSON: jsonmap.JSON{"sku_code": "DEFAULT"}}, wantName: "Item"},
		{name: "custom_codex_amount_from_snapshot", locale: "en-US", item: orderdomain.OrderItem{
			TitleJSON: jsonmap.JSON{"zh-CN": "Codex"}, SKUSnapshotJSON: jsonmap.JSON{"sku_code": "codex-credits-custom-direct", "spec_values": map[string]any{"Codex": "750"}},
		}, wantName: "Codex", wantSKU: "Codex: 750"},
		{name: "localized_named_dimensions", locale: "en-US", item: orderdomain.OrderItem{
			TitleJSON: jsonmap.JSON{"en-US": "<p>Saved &amp; safe</p>"}, SKUSnapshotJSON: jsonmap.JSON{"spec_values": jsonmap.JSON{
				"Region": map[string]any{"zh-CN": "菲律宾", "en-US": "Philippines"}, "Plan": "Plus",
			}},
		}, wantName: "Saved & safe", wantSKU: "Plan: Plus / Region: Philippines"},
		{name: "trilingual_alias", locale: "zh-TW", item: orderdomain.OrderItem{
			TitleJSON:       jsonmap.JSON{"zh-CN": "商品", "zh-TW": "商品繁體", "en-US": "Product"},
			SKUSnapshotJSON: jsonmap.JSON{"spec_values": jsonmap.JSON{"zh-CN": "美国", "zh-TW": "美國", "en-US": "US"}},
		}, wantName: "商品繁體", wantSKU: "美國"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := buildOrderEmailItems(&orderdomain.Order{Items: []orderdomain.OrderItem{tc.item}}, tc.locale)
			if len(items) != 1 || items[0].Name != tc.wantName || items[0].SKU != tc.wantSKU {
				t.Fatalf("want name=%q sku=%q, got %+v", tc.wantName, tc.wantSKU, items)
			}
		})
	}
}

func TestHandleOrderStatusEmailSummaryPreservesAttachmentAndRefundFacts(t *testing.T) {
	for _, status := range []string{constants.OrderStatusDelivered, constants.OrderStatusRefunded} {
		t.Run(status, func(t *testing.T) {
			payload := strings.TrimSpace(strings.Repeat("DELIVERY-LINE\n", fulfillmentdomain.PayloadMaxEmailLines+1))
			item := orderdomain.OrderItem{Quantity: 1, TotalPrice: emailSnapshotAmount("120.00"), InstructionsJSON: jsonmap.JSON{"en-US": "Instructions"}}
			order := &orderdomain.Order{ID: 20, OrderNo: "LONG-DELIVERY", GuestEmail: "buyer@example.test", GuestLocale: "en-US", Currency: "CNY",
				Items: []orderdomain.OrderItem{item}, TotalAmount: item.TotalPrice, RefundedAmount: emailSnapshotAmount("20.00"), Fulfillment: &fulfillmentdomain.Fulfillment{Payload: payload}}
			sender := &orderStatusEmailSenderStub{}
			worker := &Consumer{Container: &container.Container{}, orderReader: orderStatusEmailWorkerOrderRepoStub{order: order}, emailSender: sender}
			task, err := queue.NewOrderStatusEmailTask(queue.OrderStatusEmailPayload{OrderID: order.ID, Status: status})
			if err != nil {
				t.Fatal(err)
			}
			if err := worker.handleOrderStatusEmail(context.Background(), task); err != nil {
				t.Fatal(err)
			}
			input := sender.input
			if sender.calls != 1 || input.DetailKind != "order" || len(input.Items) != 1 || input.AttachmentName != "order_LONG-DELIVERY_delivery.txt" ||
				input.AttachmentContent != payload || input.FulfillmentInfo != "" || input.RefundAmount.String() != "20.00" {
				t.Fatalf("attachment/refund facts changed: %+v", input)
			}
			if (status == constants.OrderStatusDelivered) != (input.Instructions == "Instructions") {
				t.Fatalf("instructions incorrectly included for status %s", status)
			}
		})
	}
}

func TestWalletRechargeRefundEmailUsesRechargeDetailKind(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "recharge-email.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = raw.Close() })
	if err := db.AutoMigrate(&userdomain.User{}, &walletdomain.RechargeOrder{}, &walletdomain.Transaction{}, &settingsstore.SettingRecord{}); err != nil {
		t.Fatal(err)
	}
	user := userdomain.User{ID: 1, Email: "buyer@example.test", Locale: "en-US", Status: constants.UserStatusActive}
	recharge := walletdomain.RechargeOrder{ID: 1, RechargeNo: "RECHARGE-SUMMARY", UserID: 1, PaymentID: 1, Amount: emailSnapshotAmount("100.00"), Currency: "CNY", Status: constants.WalletRechargeStatusPartiallyRefunded}
	refund := walletdomain.Transaction{ID: 1, UserID: 1, RechargeOrderID: &recharge.ID, Type: constants.WalletTxnTypeAdminRefund,
		Direction: constants.WalletTxnDirectionOut, Amount: emailSnapshotAmount("20.00"), Reference: "summary-refund", Remark: "Saved refund reason"}
	for _, value := range []any{&user, &recharge, &refund} {
		if err := db.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	settings := settingsstore.New(db)
	if _, err := settings.Upsert(constants.SettingKeySMTPConfig, jsonmap.JSON{"enabled": true, "order_notification_enabled": true}); err != nil {
		t.Fatal(err)
	}
	sender := &orderStatusEmailSenderStub{}
	brand := &orderEmailBrandResolverStub{brand: mailbrand.Brand{SiteName: "Main Store", SiteURL: "https://shop.example.test"}}
	worker := &Consumer{Container: &container.Container{Config: &config.Config{Email: config.EmailConfig{Enabled: true}}, EmailBrandResolver: brand,
		SettingService: settingsapp.NewService(settings), WalletRepo: walletstore.New(db), UserStore: userstore.New(db)}, emailSender: sender}
	task, err := queue.NewWalletRechargeRefundEmailTask(queue.WalletRechargeRefundEmailPayload{RechargeID: 1, RefundID: 1, Status: constants.WalletRechargeStatusPartiallyRefunded})
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.handleWalletRechargeRefundEmail(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	input := sender.input
	if sender.calls != 1 || sender.locale != "en-US" || input.DetailKind != "recharge" || len(input.Items) != 0 ||
		input.OrderNo != recharge.RechargeNo || input.Amount.String() != "100.00" || input.RefundAmount.String() != "20.00" ||
		input.RefundReason != refund.Remark || input.MailBrand != brand.brand || input.IsGuest {
		t.Fatalf("unexpected recharge email input: %+v", sender)
	}
}
