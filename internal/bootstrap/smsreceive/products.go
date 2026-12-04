package smsreceivebootstrap

import (
	"fmt"
	"strings"

	"github.com/dujiao-next/internal/app/container"
	productwrite "github.com/dujiao-next/internal/modules/catalog/product/application/write"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	smscontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsdomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type ProductInput struct {
	Title       string `json:"title"`
	CategoryID  uint   `json:"category_id"`
	PriceAmount string `json:"price_amount"`
	Uses        int    `json:"uses"`
	Mode        string `json:"mode"`
	Enabled     bool   `json:"enabled"`
}
type ProductView struct {
	AvailableUses     int          `json:"available_uses"`
	AvailableQuantity int          `json:"available_quantity"`
	CapacityReady     bool         `json:"capacity_ready"`
	CapacityReason    string       `json:"capacity_reason"`
	ID                uint         `json:"id"`
	SKUID             uint         `json:"sku_id"`
	Title             jsonmap.JSON `json:"title"`
	Slug              string       `json:"slug"`
	PriceAmount       string       `json:"price_amount"`
	CostPerUse        string       `json:"cost_per_use,omitempty"`
	Uses              int          `json:"uses"`
	Mode              string       `json:"mode"`
	Enabled           bool         `json:"enabled"`
	CategoryID        uint         `json:"category_id"`
}

func listProducts(c *container.Container, public bool) ([]ProductView, error) {
	offers, err := c.SMSReceiveService.ListOffers()
	if err != nil {
		return nil, err
	}
	cfg, err := c.SMSReceiveService.Settings()
	if err != nil {
		return nil, err
	}
	items := make([]ProductView, 0, len(offers))
	for _, offer := range offers {
		p, err := c.ProductRepo.GetAdminByID(idString(offer.ProductID))
		if err != nil {
			return nil, err
		}
		if p == nil {
			continue
		}
		for _, sku := range p.SKUs {
			if sku.ID != offer.SKUID {
				continue
			}
			enabled := offer.Enabled && p.IsActive && sku.IsActive
			if public && (!enabled || !cfg.Enabled || !cfg.APIKeySet) {
				continue
			}
			v := ProductView{ID: p.ID, SKUID: sku.ID, Title: p.TitleJSON, Slug: p.Slug, PriceAmount: sku.PriceAmount.StringFixed(2), Uses: offer.Uses, Mode: offer.Mode, Enabled: enabled, CategoryID: p.CategoryID}
			if cfg.Capacity != nil {
				v.AvailableUses = cfg.Capacity.AvailableUses
				v.CapacityReady = cfg.Capacity.Ready
				v.CapacityReason = cfg.Capacity.BlockedReason
				if offer.Uses > 0 {
					v.AvailableQuantity = v.AvailableUses / offer.Uses
				}
			}
			if !public {
				v.CostPerUse = cfg.CostPerUse
			}
			items = append(items, v)
		}
	}
	return items, nil
}

func writeProduct(c *container.Container, id uint, in ProductInput) (*ProductView, error) {
	in.Title = strings.TrimSpace(in.Title)
	price, err := decimal.NewFromString(in.PriceAmount)
	if err != nil || !price.IsPositive() || price.GreaterThan(decimal.NewFromInt(1000000)) || price.Exponent() < -2 || len([]rune(in.Title)) < 1 || len([]rune(in.Title)) > 120 || in.CategoryID == 0 || in.Uses < 1 || in.Uses > 1000000 || (in.Mode != "card" && in.Mode != "direct") {
		return nil, smscontract.ErrInvalid
	}
	cfg, err := c.SMSReceiveService.Settings()
	if err != nil {
		return nil, err
	}
	if in.Enabled && (!cfg.Enabled || !cfg.APIKeySet) {
		return nil, smscontract.ErrDisabled
	}
	cost, err := decimal.NewFromString(cfg.CostPerUse)
	if err != nil {
		return nil, err
	}
	cost = cost.Mul(decimal.NewFromInt(int64(in.Uses)))
	var existing *productdomain.Product
	var offer *smsdomain.Offer
	if id != 0 {
		// A registered offer is mandatory. This endpoint cannot bind or overwrite
		// any existing subscription, Codex, wholesale or manually stocked product.
		offers, e := c.SMSReceiveService.ListOffers()
		if e != nil {
			return nil, e
		}
		for i := range offers {
			if offers[i].ProductID == id {
				offer = &offers[i]
				break
			}
		}
		if offer == nil {
			return nil, smscontract.ErrNotFound
		}
		existing, err = c.ProductRepo.GetAdminByID(idString(id))
		if err != nil {
			return nil, err
		}
		if existing == nil || existing.IsMapped || len(existing.SKUs) != 1 || existing.SKUs[0].ID != offer.SKUID {
			return nil, smscontract.ErrConflict
		}
	}
	active := true
	inactive := false
	unlimited := -1
	maxQuantity := 1000
	title := map[string]interface{}{"zh-CN": in.Title, "zh-TW": in.Title, "en-US": in.Title}
	description := map[string]interface{}{
		"zh-CN": fmt.Sprintf("%d 次接码服务，%s。号码与验证码均在本店查看；未收到码且上游确认未扣次后，可保留次数重试。", in.Uses, map[string]string{"card": "本店卡密交付", "direct": "次数直接到账"}[in.Mode]),
		"zh-TW": fmt.Sprintf("%d 次接碼服務，號碼與驗證碼均在本店查看。未收到碼且上游確認未扣次後，可保留次數重試。", in.Uses),
		"en-US": fmt.Sprintf("%d SMS uses. Receive numbers and codes in this store. Retry with the same credit after the provider confirms an unsuccessful attempt was not charged.", in.Uses),
	}
	instructions := map[string]interface{}{
		"zh-CN": "请在本店[接码中心](/sms)兑换卡密或使用已到账次数。点击获取号码后，在需要验证的页面填写该号码，返回本店等待验证码。更换与停止按钮按号码当前状态开放。",
		"zh-TW": "請在本店[接碼中心](/sms)兌換卡密或使用次數。取得號碼後在驗證頁填入號碼，返回本店等待驗證碼。",
		"en-US": "Open the [SMS center](/sms) to redeem your store code or use your credits. Request a number, enter it on the verification page, then return here for the SMS code.",
	}
	input := productwrite.CreateProductInput{CategoryID: in.CategoryID, Slug: "sms-" + uuid.NewString(), TitleJSON: title, DescriptionJSON: description, ContentJSON: description, InstructionsJSON: instructions,
		AllowSMSEntitlementChange: true,
		PriceAmount:               price, CostPriceAmount: cost, PurchaseType: "member", FulfillmentType: "manual", StockDisplayMode: "hidden", ManualStockTotal: &unlimited, MaxPurchaseQuantity: &maxQuantity, IsActive: &inactive,
		SKUs: []productwrite.ProductSKUInput{{SKUCode: "SMS", SpecValuesJSON: map[string]interface{}{"sms_receive_uses": in.Uses, "sms_receive_mode": in.Mode}, PriceAmount: price, CostPriceAmount: cost, ManualStockTotal: &unlimited, IsActive: &active}},
	}
	if existing != nil {
		input.Slug = existing.Slug
		input.Images = existing.Images
		input.Tags = existing.Tags
		input.SeoMetaJSON = existing.SeoMetaJSON
		input.PaymentChannelIDs = productdomain.DecodePaymentChannelIDs(existing.PaymentChannelIDs)
		input.SortOrder = existing.SortOrder
		input.IsActive = &in.Enabled
		input.ManualStockTotal = nil
		input.SKUs[0].ID = offer.SKUID
		input.SKUs[0].ManualStockTotal = nil
		// Block new checkout while the dedicated package is being changed. Paid
		// orders always keep their immutable entitlement snapshot.
		paused := *offer
		paused.Enabled = false
		if _, err = c.SMSReceiveService.SaveOffer(paused); err != nil {
			return nil, err
		}
		existing, err = c.ProductWriteService.Update(idString(id), input)
	} else {
		existing, err = c.ProductWriteService.Create(input)
	}
	if err != nil {
		return nil, err
	}
	skus, err := c.ProductSKURepo.ListByProduct(existing.ID, false)
	if err != nil {
		return nil, err
	}
	if len(skus) != 1 {
		return nil, smscontract.ErrConflict
	}
	_, err = c.SMSReceiveService.SaveOffer(smsdomain.Offer{ProductID: existing.ID, SKUID: skus[0].ID, Uses: in.Uses, Mode: in.Mode, Enabled: in.Enabled})
	if err != nil {
		return nil, err
	}
	if err = c.ProductRepo.QuickUpdate(idString(existing.ID), map[string]interface{}{"is_active": in.Enabled}); err != nil {
		return nil, err
	}
	return &ProductView{ID: existing.ID, SKUID: skus[0].ID, Title: jsonmap.JSON(title), Slug: existing.Slug, PriceAmount: price.StringFixed(2), CostPerUse: cfg.CostPerUse, Uses: in.Uses, Mode: in.Mode, Enabled: in.Enabled, CategoryID: in.CategoryID}, nil
}
