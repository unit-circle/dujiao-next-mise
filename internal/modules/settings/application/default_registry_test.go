package settingsapp

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/constants"
	settingsstorefront "github.com/dujiao-next/internal/modules/settings/schema/storefront"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

func TestDefaultSettingRegistryCoversLegacyNormalizedKeys(t *testing.T) {
	want := []string{
		constants.SettingKeyAffiliateConfig,
		constants.SettingKeyCallbackRoutesConfig,
		constants.SettingKeyDashboardConfig,
		settingsstorefront.DirectCheckoutCopyKey,
		constants.SettingKeyGoogleAuthConfig,
		constants.SettingKeyHomeAnnouncement,
		constants.SettingKeyNavConfig,
		constants.SettingKeyNotificationCenterConfig,
		constants.SettingKeyOrderConfig,
		constants.SettingKeyOrderRiskControlConfig,
		constants.SettingKeyPaymentConfig,
		constants.SettingKeyRegistrationConfig,
		constants.SettingKeySiteConfig,
		"sms_verification_config",
		constants.SettingKeyTelegramAuthConfig,
		constants.SettingKeyTelegramBotConfig,
		constants.SettingKeyUpstreamSyncConfig,
		constants.SettingKeyWalletConfig,
	}

	if got := defaultSettingRegistry.Keys(); !reflect.DeepEqual(got, want) {
		t.Fatalf("default registry keys mismatch\nwant: %#v\n got: %#v", want, got)
	}
}

func TestSettingServiceUpdateWithEffectsDescribesCacheImpact(t *testing.T) {
	tests := []struct {
		name       string
		key        string
		value      map[string]interface{}
		wantEffect Effect
	}{
		{
			name:       "google auth config invalidates public cache",
			key:        constants.SettingKeyGoogleAuthConfig,
			value:      map[string]interface{}{"enabled": true, "client_id": "client.apps.googleusercontent.com"},
			wantEffect: EffectInvalidatePublicConfigCache,
		},
		{
			name:       "site config invalidates public cache",
			key:        constants.SettingKeySiteConfig,
			value:      map[string]interface{}{},
			wantEffect: EffectInvalidatePublicConfigCache,
		},
		{
			name:       "wallet config is effect only",
			key:        constants.SettingKeyWalletConfig,
			value:      map[string]interface{}{constants.SettingFieldWalletOnlyPayment: true},
			wantEffect: EffectInvalidatePublicConfigCache,
		},
		{
			name:       "callback routes invalidate route cache",
			key:        constants.SettingKeyCallbackRoutesConfig,
			value:      map[string]interface{}{constants.SettingFieldPaymentCallback: "/api/custom/callback"},
			wantEffect: EffectInvalidateCallbackRoutesCache,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repo := newMockSettingRepo()
			service := NewService(repo)
			result, err := service.UpdateWithEffects(test.key, test.value)
			if err != nil {
				t.Fatalf("update setting: %v", err)
			}
			if !result.HasEffect(test.wantEffect) {
				t.Fatalf("expected effect %q, got %#v", test.wantEffect, result.Effects)
			}
		})
	}

	repo := newMockSettingRepo()
	service := NewService(repo)
	result, err := service.UpdateWithEffects("custom_extension_config", map[string]interface{}{"enabled": true})
	if err != nil {
		t.Fatalf("update unknown setting: %v", err)
	}
	if len(result.Effects) != 0 {
		t.Fatalf("unknown setting emitted effects: %#v", result.Effects)
	}
}

func TestSettingServiceUpdateKeepsUnknownKeyPassThroughBehavior(t *testing.T) {
	repo := newMockSettingRepo()
	service := NewService(repo)
	input := map[string]interface{}{
		"nested": map[string]interface{}{"enabled": true},
		"count":  float64(3),
	}

	got, err := service.Update("custom_extension_config", input)
	if err != nil {
		t.Fatalf("update unknown setting: %v", err)
	}
	if !reflect.DeepEqual(got, jsonmap.JSON(input)) {
		t.Fatalf("unknown setting changed during pass-through: %#v", got)
	}
	if saved := repo.store["custom_extension_config"]; !reflect.DeepEqual(saved, jsonmap.JSON(input)) {
		t.Fatalf("unknown setting persisted with a different shape: %#v", saved)
	}
}

func TestPaymentFeeConfigDefaultsSafeAndNormalizesSwitches(t *testing.T) {
	repo := newMockSettingRepo()
	service := NewService(repo)

	if got := service.GetPaymentFeeConfig(); got != (PaymentFeeConfig{}) {
		t.Fatalf("default payment fee config must be safe: %#v", got)
	}

	stored, err := service.Update(constants.SettingKeyPaymentConfig, map[string]interface{}{
		constants.SettingFieldCustomerFeeEnabled:         "true",
		constants.SettingFieldReuseLegacyOrderFeePayment: 1,
		"unexpected": true,
	})
	if err != nil {
		t.Fatalf("update payment fee config: %v", err)
	}
	want := jsonmap.JSON{
		constants.SettingFieldCustomerFeeEnabled:         true,
		constants.SettingFieldReuseLegacyOrderFeePayment: true,
	}
	if !reflect.DeepEqual(stored, want) {
		t.Fatalf("normalized payment config mismatch: %#v", stored)
	}
	if got := service.GetPaymentFeeConfig(); got != (PaymentFeeConfig{CustomerFeeEnabled: true, ReuseLegacyOrderFeePayment: true}) {
		t.Fatalf("payment fee config mismatch: %#v", got)
	}
}

func TestCheckoutCopySaveProjectsPublicConfigAndPreservesOtherSettings(t *testing.T) {
	s := NewService(newMockSettingRepo())
	site := map[string]interface{}{"currency": "CNY"}
	if _, err := s.UpdateWithEffects(constants.SettingKeySiteConfig, site); err != nil {
		t.Fatal(err)
	}
	before, _ := s.GetByKey(constants.SettingKeySiteConfig)
	copy := jsonmap.JSON{"zh-CN": map[string]interface{}{"title": "结算", "intro": "请确认订单信息。", "deliveryTopNote": "请确认商品。\n有疑问请联系客服。"}}
	result, err := s.UpdateWithEffects(settingsstorefront.DirectCheckoutCopyKey, copy)
	if err != nil || !result.HasEffect(EffectInvalidatePublicConfigCache) {
		t.Fatalf("save/cache invalidation: %v %#v", err, result)
	}
	config, err := s.GetConfig(map[string]interface{}{"currency": "USD"})
	if err != nil || !reflect.DeepEqual(config[settingsstorefront.DirectCheckoutCopyKey], copy) || config["currency"] != "CNY" {
		t.Fatalf("public copy/config: %v %#v", err, config)
	}
	after, _ := s.GetByKey(constants.SettingKeySiteConfig)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("copy update modified site settings")
	}
	if _, err := s.UpdateWithEffects(settingsstorefront.DirectCheckoutCopyKey, jsonmap.JSON{}); err != nil {
		t.Fatal(err)
	}
	config, err = s.GetConfig(nil)
	if err != nil || !reflect.DeepEqual(config[settingsstorefront.DirectCheckoutCopyKey], jsonmap.JSON{}) {
		t.Fatal("reset did not remove overrides", err)
	}
}

func TestCheckoutCopyRejectsInvalidUpdatesWithoutReplacingSavedCopy(t *testing.T) {
	s := NewService(newMockSettingRepo())
	valid := jsonmap.JSON{"zh-CN": map[string]interface{}{"title": "结算"}}
	if _, err := s.UpdateWithEffects(settingsstorefront.DirectCheckoutCopyKey, valid); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []jsonmap.JSON{
		{"unknown": map[string]interface{}{}},
		{"zh-CN": "wrong type"},
		{"zh-CN": map[string]interface{}{"price": "1"}},
		{"zh-CN": map[string]interface{}{"title": true}},
		{"zh-CN": map[string]interface{}{"title": strings.Repeat("中", 101)}},
	} {
		if _, err := s.UpdateWithEffects(settingsstorefront.DirectCheckoutCopyKey, bad); err == nil {
			t.Errorf("accepted invalid update: %#v", bad)
		}
		got, _ := s.GetByKey(settingsstorefront.DirectCheckoutCopyKey)
		if !reflect.DeepEqual(got, valid) {
			t.Fatal("invalid update changed saved copy")
		}
	}
}

func TestCheckoutCopyWorksWithoutSiteConfig(t *testing.T) {
	s := NewService(newMockSettingRepo())
	copy := jsonmap.JSON{"en-US": map[string]interface{}{"title": "Checkout"}}
	if _, err := s.UpdateWithEffects(settingsstorefront.DirectCheckoutCopyKey, copy); err != nil {
		t.Fatal(err)
	}
	config, err := s.GetConfig(nil)
	if err != nil || !reflect.DeepEqual(config[settingsstorefront.DirectCheckoutCopyKey], copy) {
		t.Fatal("copy without site config unavailable", err)
	}
}

func TestCheckoutCopyPersistenceAndCacheInvalidation(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)
	want := jsonmap.JSON{
		"zh-CN": map[string]interface{}{
			"title":           "确认订单",
			"deliveryTopNote": "note:v1:[\"第一行\\n\",[\"帮助\",\"https://example.org/api/auth/session?access_token=demo\"]]",
		},
		"en-US": map[string]interface{}{"title": "Checkout"},
	}
	result, err := svc.UpdateWithEffects(settingsstorefront.DirectCheckoutCopyKey, want)
	if err != nil || !result.HasEffect(EffectInvalidatePublicConfigCache) {
		t.Fatalf("save failed or public cache not invalidated: %#v, %v", result, err)
	}
	got, err := svc.GetByKey(settingsstorefront.DirectCheckoutCopyKey)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("copy changed on save/reload: %#v, %v", got, err)
	}
	for _, invalid := range []map[string]interface{}{
		{"zh-CN": map[string]interface{}{"amount": "1"}},
		{"fr-FR": map[string]interface{}{"title": "test"}},
		{"zh-CN": map[string]interface{}{"title": 42}},
		{"zh-CN": map[string]interface{}{"deliveryTopNote": strings.Repeat("字", 1001)}},
		{"zh-CN": "invalid shape"},
	} {
		if _, err := svc.UpdateWithEffects(settingsstorefront.DirectCheckoutCopyKey, invalid); err == nil {
			t.Fatalf("invalid copy accepted: %#v", invalid)
		}
		if !reflect.DeepEqual(repo.store[settingsstorefront.DirectCheckoutCopyKey], want) {
			t.Fatal("failed save changed persisted copy")
		}
	}
	if _, err := svc.UpdateWithEffects(settingsstorefront.DirectCheckoutCopyKey, map[string]interface{}{}); err != nil {
		t.Fatalf("reset to defaults failed: %v", err)
	}
}
