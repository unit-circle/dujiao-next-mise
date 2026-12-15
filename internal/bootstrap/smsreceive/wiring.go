package smsreceivebootstrap

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/i18n"
	"github.com/dujiao-next/internal/logger"
	fulfillmentapp "github.com/dujiao-next/internal/modules/fulfillment/application"
	orderrefund "github.com/dujiao-next/internal/modules/order/application/refund"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	smsapp "github.com/dujiao-next/internal/modules/smsreceive/application"
	smscontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsdomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	smsstore "github.com/dujiao-next/internal/modules/smsreceive/infrastructure/gormstore"
	"github.com/dujiao-next/internal/modules/smsreceive/infrastructure/sms688client"
	"github.com/dujiao-next/internal/modules/smsreceive/infrastructure/smspoolclient"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	walletstore "github.com/dujiao-next/internal/modules/wallet/infrastructure/gormstore"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type integration struct{ c *container.Container }

// Install runs during application assembly, before requests or workers start.
func Install(c *container.Container) *smsapp.Service {
	if c.SMSReceiveService != nil {
		return c.SMSReceiveService
	}
	d := integration{c}
	c.SMSReceiveService = smsapp.NewService(smsapp.Options{
		NumberPayments: numberPayments{d},
		Currency:       func() (string, error) { return c.SettingService.GetSiteCurrency("CNY") },
		Store:          smsstore.NewWithWallet(gormdb.DB, func(tx *gorm.DB) walletcontract.Repository { return walletstore.New(tx) }), Wallet: c.WalletService, AppSecretKey: c.Config.App.SecretKey, Orders: d,
		ProviderFactory:        func(key string) smscontract.Provider { return sms688client.New(key) },
		PricingProviderFactory: func(key string) smscontract.PricingProvider { return smspoolclient.New(key) },
		NumberProviderFactory:  func(key string) smscontract.NumberProvider { return smspoolclient.New(key) },
	})
	if c.PaymentService != nil {
		c.PaymentService.PaidEntitlements = d
	}
	if c.OrderService != nil {
		c.OrderService.SetLocalProductGuard(d.CheckProduct)
	}
	if c.OrderRefundService != nil {
		c.OrderRefundService.SetEntitlementRefundGuard(d)
	}
	return c.SMSReceiveService
}

func snapshotEntitlement(item orderdomain.OrderItem) (int, string) {
	uses, mode, _, err := smscontract.ParseEntitlementSpec(item.SKUSnapshotJSON["spec_values"])
	if err != nil {
		return 0, ""
	}
	return uses, mode
}

func (d integration) ReadCapacityOrders(ctx context.Context) ([]smscontract.CapacityOrder, error) {
	var result []smscontract.CapacityOrder
	seen := map[uint]bool{}
	var visit func(orderdomain.Order)
	visit = func(o orderdomain.Order) {
		if seen[o.ID] {
			return
		}
		seen[o.ID] = true
		if len(o.Children) > 0 {
			for _, child := range o.Children {
				visit(child)
			}
			return
		}
		if o.Status != constants.OrderStatusPendingPayment && o.Status != constants.OrderStatusPaid && o.Status != constants.OrderStatusFulfilling && o.Status != constants.OrderStatusDelivered && o.Status != constants.OrderStatusCompleted && o.Status != constants.OrderStatusPartiallyRefunded {
			return
		}
		v := smscontract.CapacityOrder{OrderID: o.ID, UserID: o.UserID, ExpiresAt: o.ExpiresAt, Paid: o.PaidAt != nil}
		for _, item := range o.Items {
			uses, mode := snapshotEntitlement(item)
			if uses > 0 {
				v.Items = append(v.Items, smscontract.PaidItem{ProductID: item.ProductID, SKUID: item.SKUID, Quantity: item.Quantity, Uses: uses, Mode: mode})
			}
		}
		if len(v.Items) > 0 {
			result = append(result, v)
		}
	}
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rows, total, err := d.c.OrderStore.ListAdmin(ordercontract.ListFilter{Page: page, PageSize: 100, SortBy: "id", SortOrder: "asc"})
		if err != nil {
			return nil, err
		}
		for _, o := range rows {
			visit(o)
		}
		if len(rows) == 0 || page*100 >= int(total) {
			break
		}
	}
	return result, nil
}

func (d integration) ReadPaidOrder(_ context.Context, id uint) (*smscontract.PaidOrder, error) {
	o, err := d.c.OrderStore.GetByID(id)
	if err != nil || o == nil {
		return nil, err
	}
	p := &smscontract.PaidOrder{ID: o.ID, OrderNo: o.OrderNo, UserID: o.UserID,
		Paid:     o.PaidAt != nil && (o.Status == constants.OrderStatusPaid || o.Status == constants.OrderStatusFulfilling || o.Status == constants.OrderStatusDelivered || o.Status == constants.OrderStatusCompleted || o.Status == constants.OrderStatusPartiallyRefunded),
		Refunded: o.Status == constants.OrderStatusRefunded || o.RefundedAmount.Decimal.GreaterThanOrEqual(o.TotalAmount.Decimal),
	}
	for _, item := range o.Items {
		uses, mode := snapshotEntitlement(item)
		p.Items = append(p.Items, smscontract.PaidItem{ProductID: item.ProductID, SKUID: item.SKUID, Quantity: item.Quantity, Uses: uses, Mode: mode})
	}
	return p, nil
}

// CheckProduct only applies to separately registered SMS products. Normal catalog
// pricing, stock and availability are intentionally untouched.
func (d integration) CheckProduct(productID, skuID uint) error {
	offer, err := d.c.SMSReceiveService.GetOffer(productID, skuID)
	if err != nil {
		return err
	}
	if offer == nil {
		offers, err := d.c.SMSReceiveService.ListOffers()
		if err != nil {
			return err
		}
		for _, registered := range offers {
			if registered.ProductID == productID {
				return smscontract.ErrDisabled
			}
		}
		return nil
	}
	cfg, err := d.c.SMSReceiveService.Settings()
	if err != nil {
		return err
	}
	if !cfg.Enabled || !cfg.APIKeySet || !offer.Enabled {
		return smscontract.ErrDisabled
	}
	sku, err := d.c.ProductSKURepo.GetByID(skuID)
	if err != nil {
		return err
	}
	if sku == nil {
		return smscontract.ErrDisabled
	}
	uses, mode := snapshotEntitlement(orderdomain.OrderItem{SKUSnapshotJSON: jsonmap.JSON{"spec_values": sku.SpecValuesJSON}})
	if uses != offer.Uses || mode != offer.Mode {
		return smscontract.ErrDisabled
	}
	if err := d.c.SMSReceiveService.EnsureCapacity(context.Background()); err != nil {
		return err
	}
	capacity, err := d.c.SMSReceiveService.Capacity()
	if err != nil {
		return err
	}
	if !capacity.Ready {
		return smscontract.ErrCapacityUnavailable
	}
	if capacity.AvailableUses < uses {
		return smscontract.ErrCapacity
	}
	return nil
}

func (d integration) DeliverPaidOrder(id uint) error {
	o, err := d.c.OrderStore.GetByID(id)
	if err != nil {
		return err
	}
	if o != nil && o.ServiceKind == "smspool" {
		if o.PaidAt == nil {
			return smscontract.ErrInvalid
		}
		return d.c.SMSReceiveService.WakeNumberPayment(o.UserID, o.ServiceReference)
	}
	_, err = d.deliver(context.Background(), id)
	return err
}

func (d integration) deliver(ctx context.Context, id uint) (*smscontract.Delivery, error) {
	o, err := d.c.OrderStore.GetByID(id)
	if err != nil {
		return nil, err
	}
	if o == nil {
		return nil, smscontract.ErrNotFound
	}
	result := &smscontract.Delivery{URL: "/sms"}
	if len(o.Children) > 0 {
		for _, child := range o.Children {
			v, e := d.deliver(ctx, child.ID)
			if e != nil {
				return nil, e
			}
			if !v.Handled {
				continue
			}
			result.Handled = true
			result.Uses += v.Uses
			result.Codes = append(result.Codes, v.Codes...)
			if result.Mode == "" {
				result.Mode = v.Mode
			} else if result.Mode != v.Mode {
				result.Mode = "mixed"
			}
		}
		return result, nil
	}
	marked := false
	for _, item := range o.Items {
		uses, _ := snapshotEntitlement(item)
		if uses > 0 {
			marked = true
		}
	}
	if !marked {
		return result, nil
	}
	for _, item := range o.Items {
		uses, _ := snapshotEntitlement(item)
		if uses == 0 {
			return nil, smscontract.ErrInvalid
		}
	}
	result, err = d.c.SMSReceiveService.DeliverPaidOrder(ctx, id)
	if err != nil || !result.Handled {
		return result, err
	}
	if o.Status == constants.OrderStatusPaid || o.Status == constants.OrderStatusFulfilling {
		locale := o.GuestLocale
		if d.c.UserStore != nil {
			if user, e := d.c.UserStore.GetByID(o.UserID); e == nil && user != nil {
				locale = user.Locale
			}
		}
		payload := fmt.Sprintf(i18n.T(locale, "sms_receive.delivery_direct"), result.Uses)
		if len(result.Codes) > 0 {
			payload = fmt.Sprintf(i18n.T(locale, "sms_receive.delivery_card"), strings.Join(result.Codes, "\n"))
		}
		_, err = d.c.FulfillmentService.CreateSystem(fulfillmentapp.CreateSystemInput{OrderID: id, Payload: payload,
			DeliveryData: jsonmap.JSON{"sms_receive": true, "url": "/sms", "mode": result.Mode, "uses": result.Uses}})
		if err != nil {
			current, readErr := d.c.OrderStore.GetByID(id)
			if readErr != nil || current == nil || (current.Status != constants.OrderStatusDelivered && current.Status != constants.OrderStatusCompleted) {
				return nil, err
			}
		}
	}
	return result, nil
}

func idString(id uint) string { return strconv.FormatUint(uint64(id), 10) }

func (d integration) CheckRefundAllowed(id uint) error {
	o, err := d.c.OrderStore.GetByID(id)
	if err != nil {
		return err
	}
	if o == nil {
		return smscontract.ErrNotFound
	}
	if o.ServiceKind == "smspool" {
		return smscontract.ErrRefundBlocked
	}
	for _, item := range o.Items {
		if uses, _ := snapshotEntitlement(item); uses > 0 {
			return d.c.SMSReceiveService.CheckRefundAllowed(id)
		}
	}
	return nil
}

func (d integration) CheckApprovedRefund(id uint, key string, amount money.Amount) error {
	o, err := d.c.OrderStore.GetByID(id)
	if err != nil {
		return err
	}
	if o == nil {
		return smscontract.ErrNotFound
	}
	if o.ServiceKind == "smspool" {
		return d.checkNumberRefund(o, key, amount)
	}
	for _, item := range o.Items {
		if uses, _ := snapshotEntitlement(item); uses > 0 {
			hold, e := d.c.SMSReceiveService.RefundHold(key)
			if e != nil {
				return e
			}
			if hold.OrderID != id || hold.State != "approved" {
				return smscontract.ErrRefundBlocked
			}
		}
	}
	return nil
}

type Worker struct {
	c           *container.Container
	lastOrderID uint
	mu          sync.Mutex
	cancel      context.CancelFunc
	done        chan struct{}
}

func NewWorker(c *container.Container) *Worker { return &Worker{c: c} }
func (*Worker) Name() string                   { return "sms-receive-reconciliation" }
func (w *Worker) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	w.mu.Lock()
	w.cancel = cancel
	w.done = make(chan struct{})
	done := w.done
	w.mu.Unlock()
	defer cancel()
	defer close(done)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := w.c.SMSReceiveService.EnsureCapacity(ctx); err != nil && ctx.Err() == nil {
				logger.Warnw("sms_receive_capacity_pending")
			}
			deliveryCtx, deliveryStop := context.WithTimeout(ctx, 15*time.Second)
			if err := w.recoverDeliveries(deliveryCtx); err != nil && ctx.Err() == nil {
				logger.Warnw("sms_receive_delivery_recovery_pending")
			}
			deliveryStop()
			work, stop := context.WithTimeout(ctx, 55*time.Second)
			if _, err := w.c.SMSReceiveService.Reconcile(work, 20); err != nil && ctx.Err() == nil {
				logger.Warnw("sms_receive_reconciliation_pending")
			}
			stop()
			numberCtx, numberStop := context.WithTimeout(ctx, 55*time.Second)
			if err := w.recoverNumberPayments(numberCtx); err != nil && ctx.Err() == nil {
				logger.Warnw("sms_number_payment_recovery_pending")
			}
			if err := w.c.SMSReceiveService.ReconcileNumbers(numberCtx, 20); err != nil && ctx.Err() == nil {
				logger.Warnw("sms_number_reconciliation_pending")
			}
			numberStop()
		}
	}
}
func (w *Worker) recoverDeliveries(ctx context.Context) error {
	var ids []uint
	err := gormdb.DB.WithContext(ctx).Table("orders").Distinct("orders.id").
		Joins("JOIN order_items ON order_items.order_id = orders.id").
		Joins("JOIN sms_receive_offers ON sms_receive_offers.product_id = order_items.product_id AND sms_receive_offers.sku_id = order_items.sku_id").
		Where("orders.status IN ? AND orders.paid_at IS NOT NULL AND orders.refunded_amount = 0 AND orders.id > ?", []string{constants.OrderStatusPaid, constants.OrderStatusFulfilling}, w.lastOrderID).
		Where("NOT EXISTS (SELECT 1 FROM sms_receive_deliveries WHERE sms_receive_deliveries.order_id = orders.id AND sms_receive_deliveries.revoked = ?)", true).
		Order("orders.id").Limit(30).Pluck("orders.id", &ids).Error
	if err != nil {
		return err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		w.lastOrderID = id
		if _, err := (integration{w.c}).deliver(ctx, id); err != nil {
			logger.Warnw("sms_receive_order_delivery_pending", "order_id", id)
		}
	}
	if len(ids) < 30 {
		w.lastOrderID = 0
	}
	return nil
}
func (w *Worker) Stop(ctx context.Context) error {
	w.mu.Lock()
	cancel, done := w.cancel, w.done
	w.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type numberPayments struct{ integration }

func numberOrderNo(o *smsdomain.NumberOrder) string   { return "SN" + strings.ReplaceAll(o.ID, "-", "") }
func numberRefundKey(o *smsdomain.NumberOrder) string { return "aftersales:sms:" + o.ID }

func (d numberPayments) readOrder(o *smsdomain.NumberOrder) (*orderdomain.Order, error) {
	v, err := d.c.OrderStore.GetAnyByOrderNoAndUser(numberOrderNo(o), o.UserID)
	if err != nil || v == nil {
		return v, err
	}
	amount, err := decimal.NewFromString(o.PriceCNY)
	if err != nil || v.ServiceKind != "smspool" || v.ServiceReference != o.ID || v.UserID != o.UserID || v.Currency != "CNY" || !v.TotalAmount.Decimal.Equal(amount) || v.ParentID != nil {
		return nil, smscontract.ErrInvalid
	}
	return v, nil
}
func paymentView(v *orderdomain.Order) *smscontract.NumberPayment {
	return &smscontract.NumberPayment{OrderNo: v.OrderNo, PaidAt: v.PaidAt, Paid: v.PaidAt != nil, Closed: v.Status == constants.OrderStatusCanceled || v.CanceledAt != nil, Refunded: v.TotalAmount.Decimal.IsPositive() && v.RefundedAmount.Decimal.GreaterThanOrEqual(v.TotalAmount.Decimal)}
}
func (d numberPayments) Read(o *smsdomain.NumberOrder) (*smscontract.NumberPayment, error) {
	v, err := d.readOrder(o)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, smscontract.ErrNotFound
	}
	return paymentView(v), nil
}
func (d numberPayments) Ensure(o *smsdomain.NumberOrder) (*smscontract.NumberPayment, error) {
	v, err := d.readOrder(o)
	if err != nil {
		return nil, err
	}
	if v != nil {
		return paymentView(v), nil
	}
	amount, err := decimal.NewFromString(o.PriceCNY)
	if err != nil || !amount.IsPositive() || o.UserID == 0 || o.PaymentExpiresAt == nil {
		return nil, smscontract.ErrInvalid
	}
	var level *uint
	if d.c.UserStore != nil {
		u, e := d.c.UserStore.GetByID(o.UserID)
		if e != nil {
			return nil, e
		}
		if u == nil {
			return nil, smscontract.ErrNotFound
		}
		level = &u.MemberLevelID
	}
	price := money.FromDecimal(amount)
	v = &orderdomain.Order{OrderNo: numberOrderNo(o), UserID: o.UserID, MemberLevelID: level, ServiceKind: "smspool", ServiceReference: o.ID, Status: constants.OrderStatusPendingPayment, Currency: "CNY", OriginalAmount: price, TotalAmount: price, ExpiresAt: o.PaymentExpiresAt, CreatedAt: o.CreatedAt, UpdatedAt: time.Now()}
	items := []orderdomain.OrderItem{{TitleJSON: jsonmap.JSON{"zh-CN": "短信接码 · " + o.CountryName, "zh-TW": "簡訊接碼 · " + o.CountryName, "en-US": "SMS verification · " + o.CountryName}, SKUSnapshotJSON: jsonmap.JSON{"sms_number_id": o.ID}, Quantity: 1, FulfillmentType: constants.FulfillmentTypeManual, OriginalUnitPrice: price, UnitPrice: price, OriginalTotalPrice: price, TotalPrice: price}}
	err = d.c.OrderStore.WithinTransaction(func(tx ordercontract.Transaction) error { return tx.Orders().Create(v, items) })
	if err != nil {
		// Another retry may have won the unique order number; validate its snapshot.
		existing, e := d.readOrder(o)
		if e != nil || existing == nil {
			return nil, err
		}
		v = existing
	}
	return paymentView(v), nil
}
func (d numberPayments) Cancel(o *smsdomain.NumberOrder) error {
	v, err := d.readOrder(o)
	if err != nil {
		return err
	}
	if v == nil {
		return smscontract.ErrNotFound
	}
	if v.Status == constants.OrderStatusCanceled {
		return nil
	}
	_, err = d.c.OrderService.CancelOrder(v.ID, o.UserID)
	return err
}
func (d numberPayments) Refund(o *smsdomain.NumberOrder) error {
	v, err := d.readOrder(o)
	if err != nil {
		return err
	}
	if v == nil || d.c.OrderRefundService == nil {
		return smscontract.ErrNotFound
	}
	_, _, _, err = d.c.OrderRefundService.AdminRefundToWallet(orderrefund.AdminRefundToWalletInput{OrderID: v.ID, Amount: v.TotalAmount, Remark: "SMS number not delivered; verified refund to wallet", IdempotencyKey: numberRefundKey(o)})
	return err
}
func (d numberPayments) Deliver(o *smsdomain.NumberOrder) error {
	v, err := d.readOrder(o)
	if err != nil {
		return err
	}
	if v == nil {
		return smscontract.ErrNotFound
	}
	if v.Status == constants.OrderStatusDelivered || v.Status == constants.OrderStatusCompleted {
		return nil
	}
	url := "/sms?number_id=" + o.ID
	_, err = d.c.FulfillmentService.CreateSystem(fulfillmentapp.CreateSystemInput{OrderID: v.ID, Payload: url, DeliveryData: jsonmap.JSON{"sms_number": true, "url": url}})
	if err != nil {
		current, e := d.readOrder(o)
		if e == nil && current != nil && (current.Status == constants.OrderStatusDelivered || current.Status == constants.OrderStatusCompleted) {
			return nil
		}
	}
	return err
}
func (d integration) checkNumberRefund(o *orderdomain.Order, key string, amount money.Amount) error {
	n, err := d.c.SMSReceiveService.GetNumber(o.UserID, o.ServiceReference)
	if err != nil {
		return err
	}
	if key != numberRefundKey(n) || (n.Status != "refund_pending" && n.Status != "refunded") || !amount.Decimal.Equal(o.TotalAmount.Decimal) {
		return smscontract.ErrRefundBlocked
	}
	_, err = (numberPayments{d}).readOrder(n)
	return err
}

// Recover a lost post-commit callback, including a late payment on an already
// cancelled reservation. No allocation happens while handling this scan.
func (w *Worker) recoverNumberPayments(ctx context.Context) error {
	var rows []struct {
		UserID uint
		ID     string
	}
	err := gormdb.DB.WithContext(ctx).Table("sms_number_orders n").Select("n.user_id, n.id").Joins("JOIN orders o ON o.service_reference = n.id AND o.service_kind = ?", "smspool").Where("o.paid_at IS NOT NULL AND n.status IN ?", []string{"pending_payment", "cancelled"}).Order("n.created_at").Limit(30).Scan(&rows).Error
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err = w.c.SMSReceiveService.WakeNumberPayment(row.UserID, row.ID); err != nil {
			return err
		}
	}
	return nil
}
