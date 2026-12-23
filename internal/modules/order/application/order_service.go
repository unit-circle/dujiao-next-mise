package application

import (
	"crypto/sha256"
	"errors"
	teamcontract "github.com/dujiao-next/internal/modules/accountteam/contract"
	couponapp "github.com/dujiao-next/internal/modules/coupon/application"
	smscontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	affiliatedomain "github.com/dujiao-next/internal/modules/affiliate/domain"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	couponcontract "github.com/dujiao-next/internal/modules/coupon/contract"
	coupondomain "github.com/dujiao-next/internal/modules/coupon/domain"
	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
	memberlevelapp "github.com/dujiao-next/internal/modules/memberlevel/application"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	orderriskcontract "github.com/dujiao-next/internal/modules/orderrisk/contract"
	promotioncontract "github.com/dujiao-next/internal/modules/promotion/contract"
	resellercontract "github.com/dujiao-next/internal/modules/reseller/contract"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	walletapp "github.com/dujiao-next/internal/modules/wallet/application"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"

	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/jsonslice"
	"github.com/dujiao-next/internal/shared/misequote"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/dujiao-next/internal/shared/serial"

	"github.com/shopspring/decimal"
)

// OrderService 订单服务
type OrderService struct {
	localProductGuard       func(productID, skuID uint) error
	orderStore              ordercontract.Store
	userRepo                usercontract.Store
	productRepo             productcontract.Repository
	productSKURepo          productcontract.SKURepository
	couponRepo              couponcontract.Repository
	couponUsageRepo         couponcontract.UsageRepository
	promotionRepo           promotioncontract.Repository
	queueClient             ordercontract.Queue
	settingService          *settingsapp.Service
	defaultEmailConfig      config.EmailConfig
	walletService           *walletapp.Service
	affiliateSvc            AffiliateOrderLifecycle
	memberLevelService      OrderMemberLevelService
	resellerPricingResolver *ResellerPricingResolver
	resellerAccounting      resellerAccountingTransactions
	riskControlSvc          orderriskcontract.Controller
	productMappingService   upstreamStockEnsurer
	expireMinutes           int
}

// SetLocalProductGuard validates dedicated local entitlements before inventory
// or wallet transactions begin. A nil guard preserves the original catalog flow.
func (s *OrderService) SetLocalProductGuard(guard func(productID, skuID uint) error) {
	s.localProductGuard = guard
}

type OrderMemberLevelService interface {
	ResolveMemberPrice(levelID, productID, skuID uint, basePrice decimal.Decimal) (decimal.Decimal, decimal.Decimal)
	LoadUserPriceBook(userID uint) (memberlevelapp.UserPriceBook, error)
	OnOrderPaid(userID uint, amount decimal.Decimal) error
}

// AffiliateOrderLifecycle 是订单域调用推广返利用例的最小端口。
type AffiliateOrderLifecycle interface {
	ResolveOrderAffiliateSnapshot(userID uint, rawCode, rawVisitorKey string) (*uint, string, error)
	HandleOrderPaid(orderID uint) error
	HandleOrderCanceled(orderID uint, reason string) error
}

// resellerAccountingTransactions 是订单事务内调用分销账务用例的最小端口。
type resellerAccountingTransactions interface {
	PostOrderProfitForOrder(store resellercontract.AccountingLedgerStore, order *orderdomain.Order) error
	HandleRefundDeduct(
		store resellercontract.AccountingLedgerStore,
		order *orderdomain.Order,
		refundRecord *orderdomain.OrderRefundRecord,
		refundedBefore decimal.Decimal,
	) error
}

// upstreamStockEnsurer 是下单校验依赖的最小 Catalog Mapping 用例端口。
type upstreamStockEnsurer interface {
	EnsureUpstreamStockForOrder(localSKUID uint, quantity int) error
}

// OrderServiceOptions 订单服务构造参数
type OrderServiceOptions struct {
	OrderStore              ordercontract.Store
	UserStore               usercontract.Store
	ProductStore            productcontract.Repository
	ProductSKUStore         productcontract.SKURepository
	CouponStore             couponcontract.Repository
	CouponUsageStore        couponcontract.UsageRepository
	PromotionRepo           promotioncontract.Repository
	Queue                   ordercontract.Queue
	SettingService          *settingsapp.Service
	DefaultEmailConfig      config.EmailConfig
	WalletService           *walletapp.Service
	AffiliateService        AffiliateOrderLifecycle
	MemberLevelService      OrderMemberLevelService
	ResellerPricingResolver *ResellerPricingResolver
	ResellerAccounting      resellerAccountingTransactions
	RiskControlService      orderriskcontract.Controller
	ProductMappingService   upstreamStockEnsurer
	ExpireMinutes           int
}

// SetProductMappingService 注入商品映射服务（用于下单前上游库存兜底校验）。
// 由 provider 在 ProductMappingService 构造之后调用，避免构造顺序耦合。
func (s *OrderService) SetProductMappingService(svc upstreamStockEnsurer) {
	if s == nil {
		return
	}
	s.productMappingService = svc
}

// NewOrderService 创建订单服务
func NewOrderService(opts OrderServiceOptions) *OrderService {
	return &OrderService{
		orderStore:              opts.OrderStore,
		userRepo:                opts.UserStore,
		productRepo:             opts.ProductStore,
		productSKURepo:          opts.ProductSKUStore,
		couponRepo:              opts.CouponStore,
		couponUsageRepo:         opts.CouponUsageStore,
		promotionRepo:           opts.PromotionRepo,
		queueClient:             opts.Queue,
		settingService:          opts.SettingService,
		defaultEmailConfig:      opts.DefaultEmailConfig,
		walletService:           opts.WalletService,
		affiliateSvc:            opts.AffiliateService,
		memberLevelService:      opts.MemberLevelService,
		resellerPricingResolver: opts.ResellerPricingResolver,
		resellerAccounting:      opts.ResellerAccounting,
		riskControlSvc:          opts.RiskControlService,
		productMappingService:   opts.ProductMappingService,
		expireMinutes:           opts.ExpireMinutes,
	}
}

// CreateOrderInput 创建订单输入
type CreateOrderInput struct {
	AccountTeamID       uint
	UserID              uint
	Tenant              resellercontract.TenantContext
	Items               []CreateOrderItem
	CouponCode          string
	AffiliateCode       string
	AffiliateVisitorKey string
	ClientIP            string
	ManualFormData      map[string]jsonmap.JSON
	SkipRiskControl     bool // 完全跳过风控（下游订单）
	SkipIPRiskControl   bool // 跳过 IP 维度风控（渠道/Bot 订单）
}

// CreateGuestOrderInput 游客创建订单输入
type CreateGuestOrderInput struct {
	Email               string
	OrderPassword       string
	Locale              string
	Tenant              resellercontract.TenantContext
	Items               []CreateOrderItem
	CouponCode          string
	AffiliateCode       string
	AffiliateVisitorKey string
	ClientIP            string
	ManualFormData      map[string]jsonmap.JSON
}

// CreateOrderItem 创建订单项输入
type CreateOrderItem struct {
	ProductID       uint
	SKUID           uint
	Quantity        int
	FulfillmentType string
}

// childOrderPlan 子订单计划数据
type childOrderPlan struct {
	Product           *productdomain.Product
	SKU               *productdomain.ProductSKU
	Item              orderdomain.OrderItem
	FixedOrderNo      string
	TotalAmount       decimal.Decimal
	MemberDiscount    decimal.Decimal
	PromotionDiscount decimal.Decimal
	WholesaleDiscount decimal.Decimal
	CouponDiscount    decimal.Decimal
	Currency          string
}

var allowedTransitions = map[string]map[string]bool{
	constants.OrderStatusPendingPayment: {
		constants.OrderStatusPaid:     true,
		constants.OrderStatusCanceled: true,
	},
	constants.OrderStatusPaid: {
		constants.OrderStatusFulfilling:         true,
		constants.OrderStatusPartiallyDelivered: true,
		constants.OrderStatusDelivered:          true,
		constants.OrderStatusPartiallyRefunded:  true,
		constants.OrderStatusRefunded:           true,
	},
	constants.OrderStatusFulfilling: {
		constants.OrderStatusPartiallyDelivered: true,
		constants.OrderStatusDelivered:          true,
		constants.OrderStatusPartiallyRefunded:  true,
		constants.OrderStatusRefunded:           true,
	},
	constants.OrderStatusPartiallyDelivered: {
		constants.OrderStatusDelivered:         true,
		constants.OrderStatusCompleted:         true,
		constants.OrderStatusPartiallyRefunded: true,
		constants.OrderStatusRefunded:          true,
	},
	constants.OrderStatusDelivered: {
		constants.OrderStatusCompleted:         true,
		constants.OrderStatusPartiallyRefunded: true,
		constants.OrderStatusRefunded:          true,
	},
	constants.OrderStatusCompleted: {
		constants.OrderStatusPartiallyRefunded: true,
		constants.OrderStatusRefunded:          true,
	},
	constants.OrderStatusPartiallyRefunded: {
		constants.OrderStatusRefunded: true,
	},
}

// CreateOrder 创建订单
func (s *OrderService) CreateOrder(input CreateOrderInput) (*orderdomain.Order, error) {
	if input.UserID == 0 {
		return nil, ErrInvalidOrderItem
	}
	return s.createOrder(orderCreateParams{
		UserID:              input.UserID,
		AccountTeamID:       input.AccountTeamID,
		Tenant:              input.Tenant,
		Items:               input.Items,
		CouponCode:          input.CouponCode,
		AffiliateCode:       input.AffiliateCode,
		AffiliateVisitorKey: input.AffiliateVisitorKey,
		ClientIP:            input.ClientIP,
		ManualFormData:      input.ManualFormData,
		SkipRiskControl:     input.SkipRiskControl,
		SkipIPRiskControl:   input.SkipIPRiskControl,
	})
}

// CreateGuestOrder 游客创建订单
func (s *OrderService) CreateGuestOrder(input CreateGuestOrderInput) (*orderdomain.Order, error) {
	email, err := normalizeGuestEmail(input.Email)
	if err != nil {
		return nil, err
	}
	password := strings.TrimSpace(input.OrderPassword)
	if err := validateGuestPassword(password); err != nil {
		return nil, err
	}
	locale := strings.TrimSpace(input.Locale)
	return s.createOrder(orderCreateParams{
		UserID:              0,
		GuestEmail:          email,
		GuestPassword:       password,
		GuestLocale:         locale,
		Tenant:              input.Tenant,
		Items:               input.Items,
		CouponCode:          input.CouponCode,
		AffiliateCode:       input.AffiliateCode,
		AffiliateVisitorKey: input.AffiliateVisitorKey,
		ClientIP:            input.ClientIP,
		IsGuest:             true,
		ManualFormData:      input.ManualFormData,
	})
}

type orderCreateParams struct {
	AccountTeamID            uint
	MiseBinding              *misequote.Binding
	MiseBindings             []misequote.Binding
	OrderNo                  string
	UserID                   uint
	GuestEmail               string
	GuestPassword            string
	GuestLocale              string
	Tenant                   resellercontract.TenantContext
	Items                    []CreateOrderItem
	CouponCode               string
	AffiliateCode            string
	AffiliateVisitorKey      string
	ClientIP                 string
	RiskIP                   string
	RiskPaymentExpireMinutes int
	RiskCheckResult          orderriskcontract.CheckResult
	IsGuest                  bool
	ManualFormData           map[string]jsonmap.JSON
	SkipManualFormCheck      bool
	SkipRiskControl          bool
	SkipIPRiskControl        bool
}

// OrderPreview 订单金额预览
type OrderPreview struct {
	Currency                string             `json:"currency"`
	OriginalAmount          money.Amount       `json:"original_amount"`
	MemberDiscountAmount    money.Amount       `json:"member_discount_amount"`
	DiscountAmount          money.Amount       `json:"discount_amount"`
	PromotionDiscountAmount money.Amount       `json:"promotion_discount_amount"`
	WholesaleDiscountAmount money.Amount       `json:"wholesale_discount_amount"`
	TotalAmount             money.Amount       `json:"total_amount"`
	Items                   []OrderPreviewItem `json:"items"`
}

// OrderPreviewItem 订单项金额预览
type OrderPreviewItem struct {
	ProductID          uint              `json:"product_id"`
	SKUID              uint              `json:"sku_id"`
	TitleJSON          jsonmap.JSON      `json:"title"`
	SKUSnapshotJSON    jsonmap.JSON      `json:"sku_snapshot"`
	Tags               jsonslice.Strings `json:"tags"`
	OriginalUnitPrice  money.Amount      `json:"original_unit_price"`
	UnitPrice          money.Amount      `json:"unit_price"`
	Quantity           int               `json:"quantity"`
	OriginalTotalPrice money.Amount      `json:"original_total_price"`
	TotalPrice         money.Amount      `json:"total_price"`
	MemberDiscount     money.Amount      `json:"member_discount_amount"`
	CouponDiscount     money.Amount      `json:"coupon_discount_amount"`
	PromotionDiscount  money.Amount      `json:"promotion_discount_amount"`
	WholesaleDiscount  money.Amount      `json:"wholesale_discount_amount"`
	FulfillmentType    string            `json:"fulfillment_type"`
}

type orderBuildResult struct {
	Plans                   []childOrderPlan
	OrderItems              []orderdomain.OrderItem
	OriginalAmount          decimal.Decimal
	MemberDiscountAmount    decimal.Decimal
	PromotionDiscountAmount decimal.Decimal
	WholesaleDiscountAmount decimal.Decimal
	DiscountAmount          decimal.Decimal
	TotalAmount             decimal.Decimal
	Currency                string
	OrderPromotionID        *uint
	MemberLevelID           *uint
	AppliedCoupon           *coupondomain.Coupon
}

// PreviewOrder 用户订单金额预览
func (s *OrderService) PreviewOrder(input CreateOrderInput) (*OrderPreview, error) {
	if input.UserID == 0 {
		return nil, ErrInvalidOrderItem
	}
	params := orderCreateParams{
		UserID:              input.UserID,
		Tenant:              input.Tenant,
		Items:               input.Items,
		CouponCode:          input.CouponCode,
		AffiliateCode:       input.AffiliateCode,
		AffiliateVisitorKey: input.AffiliateVisitorKey,
		ClientIP:            input.ClientIP,
		ManualFormData:      input.ManualFormData,
		SkipManualFormCheck: true,
	}
	if err := s.checkOrderRisk(&params, false); err != nil {
		return nil, err
	}
	return s.previewOrder(params)
}

// PreviewGuestOrder 游客订单金额预览
func (s *OrderService) PreviewGuestOrder(input CreateGuestOrderInput) (*OrderPreview, error) {
	params := orderCreateParams{
		GuestEmail:          input.Email,
		GuestPassword:       input.OrderPassword,
		GuestLocale:         input.Locale,
		Tenant:              input.Tenant,
		Items:               input.Items,
		CouponCode:          input.CouponCode,
		AffiliateCode:       input.AffiliateCode,
		AffiliateVisitorKey: input.AffiliateVisitorKey,
		ClientIP:            input.ClientIP,
		IsGuest:             true,
		ManualFormData:      input.ManualFormData,
		SkipManualFormCheck: true,
	}
	if err := s.checkOrderRisk(&params, false); err != nil {
		return nil, err
	}
	return s.previewOrder(params)
}

func (s *OrderService) previewOrder(input orderCreateParams) (*OrderPreview, error) {
	result, err := s.buildOrderResult(input)
	if err != nil {
		return nil, err
	}
	if s.resellerPricingResolver != nil {
		if _, err := s.resellerPricingResolver.ApplyToOrderBuildResult(input.Tenant, input.UserID, result); err != nil {
			return nil, err
		}
	} else if isResellerOrderContext(input.Tenant) {
		return nil, ErrResellerProductNotListed
	}
	items := make([]OrderPreviewItem, 0, len(result.Plans))
	for _, plan := range result.Plans {
		item := plan.Item
		items = append(items, OrderPreviewItem{
			ProductID:          item.ProductID,
			SKUID:              item.SKUID,
			TitleJSON:          item.TitleJSON,
			SKUSnapshotJSON:    item.SKUSnapshotJSON,
			Tags:               item.Tags,
			OriginalUnitPrice:  item.OriginalUnitPrice,
			UnitPrice:          item.UnitPrice,
			Quantity:           item.Quantity,
			OriginalTotalPrice: item.OriginalTotalPrice,
			TotalPrice:         item.TotalPrice,
			MemberDiscount:     item.MemberDiscount,
			CouponDiscount:     item.CouponDiscount,
			PromotionDiscount:  item.PromotionDiscount,
			WholesaleDiscount:  item.WholesaleDiscount,
			FulfillmentType:    item.FulfillmentType,
		})
	}
	return &OrderPreview{
		Currency:                result.Currency,
		OriginalAmount:          money.FromDecimal(result.OriginalAmount),
		MemberDiscountAmount:    money.FromDecimal(result.MemberDiscountAmount),
		DiscountAmount:          money.FromDecimal(result.DiscountAmount),
		PromotionDiscountAmount: money.FromDecimal(result.PromotionDiscountAmount),
		WholesaleDiscountAmount: money.FromDecimal(result.WholesaleDiscountAmount),
		TotalAmount:             money.FromDecimal(result.TotalAmount),
		Items:                   items,
	}, nil
}

func (s *OrderService) createOrder(input orderCreateParams) (*orderdomain.Order, error) {
	if s.queueClient == nil || !s.queueClient.Enabled() {
		return nil, ErrQueueUnavailable
	}

	if err := s.checkOrderRisk(&input, true); err != nil {
		return nil, err
	}

	result, err := s.buildOrderResult(input)
	if err != nil {
		return nil, err
	}
	if s.localProductGuard != nil {
		for _, item := range result.OrderItems {
			if err := s.localProductGuard(item.ProductID, item.SKUID); err != nil {
				return nil, err
			}
		}
	}
	var pricingCtx *resellercontract.OrderPricingContext
	if s.resellerPricingResolver != nil {
		pricingCtx, err = s.resellerPricingResolver.ApplyToOrderBuildResult(input.Tenant, input.UserID, result)
		if err != nil {
			return nil, err
		}
	} else if isResellerOrderContext(input.Tenant) {
		return nil, ErrResellerProductNotListed
	}

	// 仅允许钱包余额支付时，在创建订单（锁库存）前预校验余额是否充足
	if s.settingService != nil && s.settingService.GetWalletOnlyPayment() {
		if input.UserID == 0 {
			// 游客无钱包，wallet-only 模式下不允许下单
			return nil, walletcontract.ErrOnlyPaymentRequired
		}
		if s.walletService == nil {
			return nil, walletcontract.ErrOnlyPaymentRequired
		}
		account, accErr := s.walletService.GetAccount(input.UserID)
		if accErr != nil {
			return nil, walletcontract.ErrOnlyPaymentRequired
		}
		if account.Balance.Decimal.LessThan(result.TotalAmount) {
			return nil, walletcontract.ErrInsufficientBalance
		}
	}

	affiliateCode := affiliatedomain.NormalizeCode(input.AffiliateCode)
	affiliateVisitorKey := strings.TrimSpace(input.AffiliateVisitorKey)
	var affiliateProfileID *uint
	if pricingCtx != nil {
		affiliateCode = ""
		affiliateVisitorKey = ""
	} else if s.affiliateSvc != nil {
		resolvedID, resolvedCode, resolveErr := s.affiliateSvc.ResolveOrderAffiliateSnapshot(input.UserID, affiliateCode, affiliateVisitorKey)
		if resolveErr != nil {
			return nil, resolveErr
		}
		affiliateProfileID = resolvedID
		affiliateCode = resolvedCode
	}

	if len(input.Items) == 0 && len(input.MiseBindings) == 0 {
		return nil, ErrInvalidOrderItem
	}
	if s.productSKURepo == nil {
		return nil, ErrProductSKUInvalid
	}
	if input.IsGuest && input.GuestEmail == "" {
		return nil, ErrGuestEmailRequired
	}
	if input.IsGuest {
		if err := validateGuestPassword(input.GuestPassword); err != nil {
			return nil, err
		}
	}

	expireMinutes := s.resolveExpireMinutes()
	if input.RiskPaymentExpireMinutes > 0 {
		expireMinutes = input.RiskPaymentExpireMinutes
	}
	now := time.Now()
	expiresAt := now.Add(time.Duration(expireMinutes) * time.Minute)
	orderNo := generateOrderNo()
	if input.MiseBinding != nil {
		orderNo = input.MiseBinding.OrderNo()
		deadline := input.MiseBinding.Quote.ExpiresAt.Add(-30 * time.Second)
		if !deadline.After(now) {
			return nil, ErrInvalidOrderItem
		}
		if deadline.Before(expiresAt) {
			expiresAt = deadline
		}
	} else if len(input.MiseBindings) > 0 {
		orderNo = input.OrderNo
		for _, b := range input.MiseBindings {
			deadline := b.Quote.ExpiresAt.Add(-30 * time.Second)
			if !deadline.After(now) {
				return nil, ErrInvalidOrderItem
			}
			if deadline.Before(expiresAt) {
				expiresAt = deadline
			}
		}
	}
	order := &orderdomain.Order{
		OrderNo:                 orderNo,
		AccountTeamID:           input.AccountTeamID,
		UserID:                  input.UserID,
		GuestEmail:              input.GuestEmail,
		GuestPassword:           input.GuestPassword,
		GuestLocale:             input.GuestLocale,
		Status:                  constants.OrderStatusPendingPayment,
		Currency:                result.Currency,
		OriginalAmount:          money.FromDecimal(result.OriginalAmount),
		MemberDiscountAmount:    money.FromDecimal(result.MemberDiscountAmount),
		DiscountAmount:          money.FromDecimal(result.DiscountAmount),
		PromotionDiscountAmount: money.FromDecimal(result.PromotionDiscountAmount),
		WholesaleDiscountAmount: money.FromDecimal(result.WholesaleDiscountAmount),
		TotalAmount:             money.FromDecimal(result.TotalAmount),
		WalletPaidAmount:        money.FromDecimal(decimal.Zero),
		OnlinePaidAmount:        money.FromDecimal(result.TotalAmount),
		RefundedAmount:          money.FromDecimal(decimal.Zero),
		MemberLevelID:           result.MemberLevelID,
		CouponID:                nil,
		PromotionID:             result.OrderPromotionID,
		AffiliateProfileID:      affiliateProfileID,
		AffiliateCode:           affiliateCode,
		ExpiresAt:               &expiresAt,
		ClientIP:                strings.TrimSpace(input.ClientIP),
		RiskIP:                  input.RiskIP,
		CreatedAt:               now,
		UpdatedAt:               now,
	}
	if pricingCtx != nil {
		resellerID := pricingCtx.ResellerID
		order.ResellerID = &resellerID
		order.ResellerDomain = pricingCtx.Domain
		order.ResellerProfitAmount = money.FromDecimal(pricingCtx.EffectiveProfit)
	}

	if result.AppliedCoupon != nil {
		order.CouponID = &result.AppliedCoupon.ID
	}

	err = s.orderStore.WithinTransaction(func(tx ordercontract.Transaction) error {
		orderStore := tx.Orders()
		productSKURepo := tx.ProductSKUs()
		if s.riskControlSvc != nil && !input.SkipRiskControl {
			if err := s.riskControlSvc.CheckPendingOrderAllowed(buildRiskCheckInput(input, false), input.RiskCheckResult, orderStore); err != nil {
				return err
			}
		}
		if err := orderStore.Create(order, nil); err != nil {
			return err
		}

		for idx := range result.Plans {
			plan := result.Plans[idx]
			childProfit := decimal.Zero
			if pricingCtx != nil && idx < len(pricingCtx.Items) && pricingCtx.ProfitEligible {
				childProfit = pricingCtx.Items[idx].ProfitAmount
			}
			childOrder := &orderdomain.Order{
				OrderNo:                 childOrderNo(order.OrderNo, plan, idx+1),
				ParentID:                &order.ID,
				AccountTeamID:           order.AccountTeamID,
				UserID:                  order.UserID,
				GuestEmail:              order.GuestEmail,
				GuestPassword:           input.GuestPassword,
				GuestLocale:             order.GuestLocale,
				Status:                  constants.OrderStatusPendingPayment,
				Currency:                plan.Currency,
				OriginalAmount:          money.FromDecimal(plan.TotalAmount),
				MemberDiscountAmount:    money.FromDecimal(plan.MemberDiscount),
				DiscountAmount:          money.FromDecimal(plan.CouponDiscount),
				PromotionDiscountAmount: money.FromDecimal(plan.PromotionDiscount),
				WholesaleDiscountAmount: money.FromDecimal(plan.WholesaleDiscount),
				TotalAmount:             money.FromDecimal(normalizeOrderAmount(plan.TotalAmount.Sub(plan.CouponDiscount))),
				WalletPaidAmount:        money.FromDecimal(decimal.Zero),
				OnlinePaidAmount:        money.FromDecimal(normalizeOrderAmount(plan.TotalAmount.Sub(plan.CouponDiscount))),
				RefundedAmount:          money.FromDecimal(decimal.Zero),
				CouponID:                nil,
				PromotionID:             plan.Item.PromotionID,
				AffiliateProfileID:      affiliateProfileID,
				AffiliateCode:           affiliateCode,
				ExpiresAt:               &expiresAt,
				ClientIP:                order.ClientIP,
				RiskIP:                  order.RiskIP,
				CreatedAt:               now,
				UpdatedAt:               now,
			}
			if pricingCtx != nil {
				resellerID := pricingCtx.ResellerID
				childOrder.ResellerID = &resellerID
				childOrder.ResellerDomain = pricingCtx.Domain
				childOrder.ResellerProfitAmount = money.FromDecimal(childProfit)
			}
			if result.AppliedCoupon != nil && plan.CouponDiscount.GreaterThan(decimal.Zero) {
				childOrder.CouponID = &result.AppliedCoupon.ID
			}
			items := []orderdomain.OrderItem{plan.Item}
			if err := orderStore.Create(childOrder, items); err != nil {
				return err
			}
			capacityOrder := *childOrder
			capacityOrder.Items = items
			if err := ReserveSMSCapacity(tx, &capacityOrder); err != nil {
				return err
			}
			if len(items) > 0 {
				result.Plans[idx].Item = items[0]
				plan.Item = items[0]
				if pricingCtx != nil {
					pricingCtx.BindCreatedOrderItem(idx, childOrder.ID, items[0].ID)
				}
			}

			if strings.TrimSpace(plan.Item.FulfillmentType) == constants.FulfillmentTypeAuto {
				secretRepo := tx.CardSecrets()
				rows, err := secretRepo.ListAvailableByProductForUpdate(plan.Item.ProductID, plan.Item.SKUID, plan.Item.Quantity)
				if err != nil {
					return err
				}
				if len(rows) < plan.Item.Quantity {
					return ErrCardSecretInsufficient
				}
				ids := make([]uint, 0, len(rows))
				for _, row := range rows {
					ids = append(ids, row.ID)
				}
				affected, err := secretRepo.Reserve(ids, childOrder.ID, now)
				if err != nil {
					return err
				}
				if int(affected) != len(ids) {
					return ErrCardSecretInsufficient
				}
			}
			if strings.TrimSpace(plan.Item.FulfillmentType) == constants.FulfillmentTypeManual &&
				plan.SKU != nil &&
				productdomain.ShouldEnforceManualSKUStock(plan.Product, plan.SKU) {
				affected, err := productSKURepo.ReserveManualStock(plan.Item.SKUID, plan.Item.Quantity)
				if err != nil {
					return err
				}
				if affected == 0 {
					return ErrManualStockInsufficient
				}
			}
		}

		if result.AppliedCoupon != nil {
			couponRepo := tx.Coupons()
			usageRepo := tx.CouponUsages()
			lockedCoupon, err := couponRepo.GetByIDForUpdate(result.AppliedCoupon.ID)
			if err != nil {
				return err
			}
			if lockedCoupon == nil {
				return couponcontract.ErrNotFound
			}
			if lockedCoupon.UsageLimit > 0 && lockedCoupon.UsedCount >= lockedCoupon.UsageLimit {
				return couponcontract.ErrUsageLimit
			}
			if lockedCoupon.PerUserLimit > 0 && input.UserID != 0 {
				count, err := usageRepo.CountByUser(lockedCoupon.ID, input.UserID)
				if err != nil {
					return err
				}
				if int(count) >= lockedCoupon.PerUserLimit {
					return couponcontract.ErrPerUserLimit
				}
			}
			usage := &coupondomain.CouponUsage{
				CouponID:       result.AppliedCoupon.ID,
				UserID:         input.UserID,
				OrderID:        order.ID,
				DiscountAmount: money.FromDecimal(result.DiscountAmount),
				CreatedAt:      now,
			}
			if err := usageRepo.Create(usage); err != nil {
				return err
			}
			if err := couponRepo.IncrementUsedCount(result.AppliedCoupon.ID, 1); err != nil {
				return err
			}
		}
		if order.AccountTeamID > 0 {
			teams, teamErr := TeamOrders(tx)
			if teamErr != nil {
				return teamErr
			}
			if _, teamErr = teams.ReservePurchase(teamcontract.ReserveInput{TeamID: order.AccountTeamID, ActorUserID: order.UserID, OrderID: order.ID, Currency: order.Currency, Amount: order.TotalAmount, Now: now}); teamErr != nil {
				return teamErr
			}
		}
		if pricingCtx != nil {
			resellerRepo := tx.ResellerOrders()
			if err := resellerRepo.CreateOrderSnapshot(pricingCtx.BuildSnapshot(order.ID, now)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		for _, teamErr := range []error{teamcontract.ErrForbidden, teamcontract.ErrLimitExceeded, teamcontract.ErrConflict, teamcontract.ErrInvalid} {
			if errors.Is(err, teamErr) {
				return nil, err
			}
		}
		for _, smsErr := range []error{smscontract.ErrCapacity, smscontract.ErrCapacityUnavailable, smscontract.ErrDisabled, smscontract.ErrConflict} {
			if errors.Is(err, smsErr) {
				return nil, err
			}
		}
		for _, couponErr := range []error{
			couponcontract.ErrNotFound,
			couponcontract.ErrUsageLimit,
			couponcontract.ErrPerUserLimit,
		} {
			if errors.Is(err, couponErr) {
				return nil, err
			}
		}
		for _, riskErr := range []error{
			orderriskcontract.ErrClientIPUnavailable,
			orderriskcontract.ErrTooManyPendingOrders,
			orderriskcontract.ErrProductQuantityLimit,
			orderriskcontract.ErrPendingProductQuantityLimit,
			orderriskcontract.ErrOrderRateLimited,
		} {
			if errors.Is(err, riskErr) {
				return nil, err
			}
		}
		if errors.Is(err, ErrCardSecretInsufficient) {
			return nil, ErrCardSecretInsufficient
		}
		if errors.Is(err, ErrManualStockInsufficient) {
			return nil, ErrManualStockInsufficient
		}
		return nil, ErrOrderCreateFailed
	}

	if s.queueClient != nil {
		if err := s.queueClient.EnqueueTimeoutCancel(order.ID, time.Until(expiresAt)); err != nil {
			logger.Errorw("order_enqueue_timeout_cancel_failed",
				"order_id", order.ID,
				"order_no", order.OrderNo,
				"error", err,
			)
			full, fetchErr := s.orderStore.GetByID(order.ID)
			if fetchErr != nil {
				logger.Errorw("order_fetch_for_timeout_rollback_failed",
					"order_id", order.ID,
					"order_no", order.OrderNo,
					"error", fetchErr,
				)
			} else if full != nil {
				if cancelErr := s.cancelOrderWithChildren(full, true); cancelErr != nil {
					logger.Errorw("order_timeout_rollback_cancel_failed",
						"order_id", order.ID,
						"order_no", order.OrderNo,
						"error", cancelErr,
					)
				}
			}
			return nil, ErrQueueUnavailable
		}
	}

	full, err := s.orderStore.GetByID(order.ID)
	if err == nil && full != nil {
		FillOrderItemsFromChildren(full)
		return full, nil
	}
	FillOrderItemsFromChildren(order)
	return order, nil
}

func (s *OrderService) checkOrderRisk(input *orderCreateParams, consumeRateLimit bool) error {
	if input == nil {
		return nil
	}
	input.ClientIP = strings.TrimSpace(input.ClientIP)
	input.RiskIP = orderriskcontract.NormalizeRiskIP(input.ClientIP)
	input.RiskPaymentExpireMinutes = 0
	input.RiskCheckResult = orderriskcontract.CheckResult{}
	if s.riskControlSvc == nil || input.SkipRiskControl {
		return nil
	}
	result, err := s.riskControlSvc.CheckOrderAllowed(buildRiskCheckInput(*input, consumeRateLimit))
	if err != nil {
		return err
	}
	input.RiskIP = result.RiskIP
	input.RiskPaymentExpireMinutes = result.PaymentExpireMinutes
	input.RiskCheckResult = result
	return nil
}

func buildRiskCheckInput(input orderCreateParams, consumeRateLimit bool) orderriskcontract.CheckInput {
	items := make([]orderriskcontract.OrderItem, 0, len(input.Items))
	for _, item := range input.Items {
		items = append(items, orderriskcontract.OrderItem{ProductID: item.ProductID, Quantity: item.Quantity})
	}
	return orderriskcontract.CheckInput{
		UserID:           input.UserID,
		ClientIP:         input.ClientIP,
		RiskIP:           input.RiskIP,
		IsGuest:          input.IsGuest,
		SkipIPCheck:      input.SkipIPRiskControl,
		ConsumeRateLimit: consumeRateLimit,
		Items:            items,
	}
}

func generateOrderNo() string {
	return serial.Generate("DJ")
}

// guestPasswordMinLength 游客订单密码最小长度
const guestPasswordMinLength = 6

func validateGuestPassword(password string) error {
	password = strings.TrimSpace(password)
	if password == "" {
		return ErrGuestPasswordRequired
	}
	if len([]rune(password)) < guestPasswordMinLength {
		return ErrGuestPasswordTooShort
	}
	return nil
}

// CreateMiseOrder accepts a binding produced by the server-side quote gateway.
// It is deliberately absent from generic cart and guest request DTOs.
func (s *OrderService) CreateMiseOrder(binding misequote.Binding, clientIP string) (*orderdomain.Order, error) {
	if binding.UserID == 0 || binding.Quote.ID == "" {
		return nil, ErrInvalidOrderItem
	}
	if old, err := s.orderStore.GetByOrderNoAndUser(binding.OrderNo(), binding.UserID); err != nil {
		return nil, err
	} else if old != nil {
		if old.AccountTeamID != binding.AccountTeamID {
			return nil, teamcontract.ErrConflict
		}
		return old, nil
	}
	result, err := s.createOrder(orderCreateParams{CouponCode: binding.CouponCode, AccountTeamID: binding.AccountTeamID, UserID: binding.UserID, ClientIP: clientIP, Items: []CreateOrderItem{{ProductID: binding.ProductID, SKUID: binding.SKUID, Quantity: 1}}, MiseBinding: &binding})
	if err != nil {
		// A simultaneous retry may have committed the unique quote order first.
		if old, readErr := s.orderStore.GetByOrderNoAndUser(binding.OrderNo(), binding.UserID); readErr == nil && old != nil && old.AccountTeamID == binding.AccountTeamID {
			return old, nil
		}
	}
	return result, err
}

// CreateMiseBatchOrder accepts 1-10 server-side quote bindings and creates one
// parent order with one child per binding. The parent order number is derived
// from the sorted child order numbers so retries replay deterministically.
func (s *OrderService) CreateMiseBatchOrder(bindings []misequote.Binding, clientIP string) (*orderdomain.Order, error) {
	if len(bindings) == 0 || len(bindings) > 10 {
		return nil, ErrInvalidOrderItem
	}
	userID := bindings[0].UserID
	accountTeamID := bindings[0].AccountTeamID
	currency := bindings[0].Quote.Currency
	for i := range bindings {
		b := &bindings[i]
		if b.UserID == 0 || b.Quote.ID == "" || b.UserID != userID || b.AccountTeamID != accountTeamID || b.Quote.Currency != currency {
			return nil, ErrInvalidOrderItem
		}
	}
	// Deterministic parent order number: hash of sorted child order numbers.
	childNos := make([]string, len(bindings))
	for i := range bindings {
		childNos[i] = bindings[i].ChildOrderNo()
	}
	sort.Strings(childNos)
	parentNo := fmt.Sprintf("MQB%x", sha256.Sum256([]byte(strings.Join(childNos, "|"))))[:40]
	if old, err := s.orderStore.GetAnyByOrderNoAndUser(parentNo, userID); err != nil {
		return nil, err
	} else if old != nil {
		if old.AccountTeamID != accountTeamID {
			return nil, teamcontract.ErrConflict
		}
		return old, nil
	}
	items := make([]CreateOrderItem, 0, len(bindings))
	for i := range bindings {
		items = append(items, CreateOrderItem{ProductID: bindings[i].ProductID, SKUID: bindings[i].SKUID, Quantity: 1})
	}
	result, err := s.createOrder(orderCreateParams{UserID: userID, AccountTeamID: accountTeamID, ClientIP: clientIP, OrderNo: parentNo, MiseBindings: bindings, Items: items})
	if err != nil {
		if old, readErr := s.orderStore.GetAnyByOrderNoAndUser(parentNo, userID); readErr == nil && old != nil && old.AccountTeamID == accountTeamID {
			return old, nil
		}
	}
	return result, err
}

// buildMisePlan validates one binding and produces its child order plan
// without touching coupons or aggregating totals.
func (s *OrderService) buildMisePlan(b *misequote.Binding, input orderCreateParams) (childOrderPlan, error) {
	if b == nil || b.UserID != input.UserID || input.IsGuest || (b.Quote.Currency != "CNY" && b.Quote.Currency != "USD") || !b.Quote.ExpiresAt.After(time.Now().Add(45*time.Second)) {
		return childOrderPlan{}, ErrInvalidOrderItem
	}
	if !misequote.ValidateCodexSelection(b.Quote.SKU, b.Quote.CodexCredits) {
		return childOrderPlan{}, ErrInvalidOrderItem
	}
	if resolveSiteCurrency(s.settingService) != "CNY" {
		return childOrderPlan{}, ErrProductPriceInvalid
	}
	price, err := decimal.NewFromString(b.Retail)
	if err != nil || !price.GreaterThan(decimal.Zero) || !price.Equal(price.Round(2)) {
		return childOrderPlan{}, ErrProductPriceInvalid
	}
	cost, err := b.Quote.CostCNY()
	if err != nil || price.LessThan(cost) {
		return childOrderPlan{}, ErrProductPriceInvalid
	}
	p, err := s.productRepo.GetByID(strconv.FormatUint(uint64(b.ProductID), 10))
	if err != nil {
		return childOrderPlan{}, err
	}
	if p == nil || !p.IsActive {
		return childOrderPlan{}, ErrProductNotAvailable
	}
	if err := productdomain.ValidatePurchaseQuantity(p, 1); err != nil {
		return childOrderPlan{}, ErrInvalidOrderItem
	}
	sku, err := s.productSKURepo.GetByID(b.SKUID)
	if err != nil {
		return childOrderPlan{}, err
	}
	if sku == nil || !sku.IsActive || sku.ProductID != p.ID {
		return childOrderPlan{}, ErrProductSKUInvalid
	}
	if b.Quote.CodexCredits > 0 {
		code, fixed := misequote.CodexFixedCode(b.Quote.CodexCredits)
		if !fixed {
			code = misequote.CodexAnchorCode
		}
		if sku.SKUCode != code {
			return childOrderPlan{}, ErrProductSKUInvalid
		}
	}
	customPrice, custom, err := b.Quote.CodexCustomPrice()
	if err != nil {
		return childOrderPlan{}, ErrProductPriceInvalid
	}
	if custom {
		if sku.SKUCode != misequote.CodexAnchorCode || !price.Equal(customPrice) {
			return childOrderPlan{}, ErrProductPriceInvalid
		}
	} else if priceForUpgrade, upgrade, priceErr := b.Quote.UpgradePrice(); priceErr != nil {
		return childOrderPlan{}, priceErr
	} else if upgrade {
		if p.Slug != "chatgpt-plan-upgrade" || !price.Equal(priceForUpgrade) {
			return childOrderPlan{}, ErrProductPriceInvalid
		}
	} else if !price.Equal(sku.PriceAmount.Decimal.Round(2)) {
		return childOrderPlan{}, ErrProductPriceInvalid
	}
	now := time.Now()
	item := orderdomain.OrderItem{ProductID: p.ID, SKUID: sku.ID, TitleJSON: p.TitleJSON, SKUSnapshotJSON: jsonmap.JSON{"sku_id": sku.ID, "sku_code": b.Quote.SKU, "spec_values": sku.SpecValuesJSON}, Quantity: 1, OriginalUnitPrice: money.FromDecimal(price), UnitPrice: money.FromDecimal(price), CostPrice: money.FromDecimal(cost), OriginalTotalPrice: money.FromDecimal(price), TotalPrice: money.FromDecimal(price), FulfillmentType: constants.FulfillmentTypeUpstream, CreatedAt: now, UpdatedAt: now}
	if b.Quote.CodexCredits > 0 {
		item.SKUSnapshotJSON[misequote.CodexCreditsInput] = b.Quote.CodexCredits
	}
	if custom {
		item.SKUSnapshotJSON["spec_values"] = jsonmap.JSON{"Codex": strconv.Itoa(b.Quote.CodexCredits)}
	}
	return childOrderPlan{Product: p, SKU: sku, Item: item, TotalAmount: price, Currency: "CNY"}, nil
}

func (s *OrderService) buildMiseOrder(input orderCreateParams) (*orderBuildResult, error) {
	b := input.MiseBinding
	plan, err := s.buildMisePlan(b, input)
	if err != nil {
		return nil, err
	}
	result := &orderBuildResult{Plans: []childOrderPlan{plan}, OrderItems: []orderdomain.OrderItem{plan.Item}, OriginalAmount: plan.TotalAmount, TotalAmount: plan.TotalAmount, Currency: "CNY"}
	if err := s.applyMiseCoupon(result, input); err != nil {
		return nil, err
	}
	return result, nil
}

// buildMiseBatchOrder validates every binding, sums the plans into one parent
// order, and assigns each child its deterministic MQ<hash>-01 order number.
// Batch orders never apply coupons.
func (s *OrderService) buildMiseBatchOrder(input orderCreateParams) (*orderBuildResult, error) {
	bindings := input.MiseBindings
	if len(bindings) == 0 || len(bindings) > 10 {
		return nil, ErrInvalidOrderItem
	}
	plans := make([]childOrderPlan, 0, len(bindings))
	items := make([]orderdomain.OrderItem, 0, len(bindings))
	original := decimal.Zero
	for i := range bindings {
		plan, err := s.buildMisePlan(&bindings[i], input)
		if err != nil {
			return nil, err
		}
		plan.FixedOrderNo = bindings[i].ChildOrderNo()
		plans = append(plans, plan)
		items = append(items, plan.Item)
		original = original.Add(plan.TotalAmount)
	}
	total := original.Round(2)
	if !total.GreaterThan(decimal.Zero) {
		return nil, ErrInvalidOrderAmount
	}
	return &orderBuildResult{Plans: plans, OrderItems: items, OriginalAmount: original, TotalAmount: total, Currency: "CNY"}, nil
}

// PreviewMiseOrder uses the same price and coupon rules as order creation,
// without reserving coupon usage, inventory or money.
func (s *OrderService) PreviewMiseOrder(binding misequote.Binding) (*ordercontract.DirectQuoteResult, error) {
	result, err := s.buildMiseOrder(orderCreateParams{UserID: binding.UserID, CouponCode: binding.CouponCode, MiseBinding: &binding})
	if err != nil {
		return nil, err
	}
	return &ordercontract.DirectQuoteResult{Amount: result.TotalAmount.StringFixed(2), OriginalAmount: result.OriginalAmount.StringFixed(2), DiscountAmount: result.DiscountAmount.StringFixed(2)}, nil
}

func (s *OrderService) applyMiseCoupon(result *orderBuildResult, input orderCreateParams) error {
	code := strings.TrimSpace(input.CouponCode)
	if code == "" {
		return nil
	}
	if len(code) > 128 || s.couponRepo == nil || s.couponUsageRepo == nil {
		return couponcontract.ErrInvalid
	}
	var level uint
	if s.userRepo != nil {
		user, err := s.userRepo.GetByID(input.UserID)
		if err != nil {
			return err
		}
		if user != nil {
			level = user.MemberLevelID
		}
	}
	item := result.Plans[0].Item
	discount, coupon, err := couponapp.NewService(s.couponRepo, s.couponUsageRepo).ApplyCoupon(money.FromDecimal(result.OriginalAmount), code, input.UserID,
		[]couponcontract.EligibilityItem{{ProductID: item.ProductID, SKUID: item.SKUID, Quantity: 1, TotalPrice: item.TotalPrice}}, false, level)
	if err != nil {
		return err
	}
	if err := applyCouponDiscountToItems(result.Plans, coupon, discount.Decimal.Round(2)); err != nil {
		return err
	}
	result.DiscountAmount = result.Plans[0].CouponDiscount
	result.TotalAmount = result.OriginalAmount.Sub(result.DiscountAmount).Round(2)
	if !result.TotalAmount.GreaterThan(decimal.Zero) {
		return ErrInvalidOrderAmount
	}
	result.AppliedCoupon = coupon
	result.Plans[0].Item.CouponDiscount = money.FromDecimal(result.DiscountAmount)
	result.OrderItems[0] = result.Plans[0].Item
	return nil
}
