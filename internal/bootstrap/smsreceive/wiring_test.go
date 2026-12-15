package smsreceivebootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	carddomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	coupondomain "github.com/dujiao-next/internal/modules/coupon/domain"
	orderrefund "github.com/dujiao-next/internal/modules/order/application/refund"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/google/uuid"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dujiao-next/internal/app/container"
	catalogbootstrap "github.com/dujiao-next/internal/bootstrap/catalogproduct"
	categorydomain "github.com/dujiao-next/internal/modules/catalog/category/domain"
	categorystore "github.com/dujiao-next/internal/modules/catalog/category/infrastructure/gormstore"
	productwrite "github.com/dujiao-next/internal/modules/catalog/product/application/write"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	productstore "github.com/dujiao-next/internal/modules/catalog/product/store/gormstore"
	fulfillmentapp "github.com/dujiao-next/internal/modules/fulfillment/application"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	fulfillmentstore "github.com/dujiao-next/internal/modules/fulfillment/infrastructure/gormstore"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	orderstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	paymentapp "github.com/dujiao-next/internal/modules/payment/application"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	paymentstore "github.com/dujiao-next/internal/modules/payment/infrastructure/gormstore"
	promotiondomain "github.com/dujiao-next/internal/modules/promotion/domain"
	promotionstore "github.com/dujiao-next/internal/modules/promotion/infrastructure/gormstore"
	smsapp "github.com/dujiao-next/internal/modules/smsreceive/application"
	smscontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsdomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	smsstore "github.com/dujiao-next/internal/modules/smsreceive/infrastructure/gormstore"
	walletapp "github.com/dujiao-next/internal/modules/wallet/application"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	walletstore "github.com/dujiao-next/internal/modules/wallet/infrastructure/gormstore"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type capacityProvider struct{ smscontract.Provider }

func (capacityProvider) Me(context.Context) (*smscontract.ProviderAccount, error) {
	n, z := 1000000, 0
	return &smscontract.ProviderAccount{AvailableUses: &n, RemainingUses: &n, ReservedUses: &z}, nil
}

func (capacityProvider) Create(_ context.Context, key string) (*smscontract.ProviderLease, error) {
	return &smscontract.ProviderLease{JobID: "fake-" + key, Status: "waiting", Pending: true}, nil
}

func TestPartialRefundLeavesUnrefundedUsesSpendableThroughOrderAdapter(t *testing.T) {
	c, db := fixture(t)
	input := packageInput("direct")
	input.Uses = 5
	p, e := writeProduct(c, 0, input)
	if e != nil {
		t.Fatal(e)
	}
	o := paidOrder(t, c, p, 42, 1)
	if _, e = (integration{c}).deliver(context.Background(), o.ID); e != nil {
		t.Fatal(e)
	}
	in := smscontract.RefundFreezeInput{RequestKey: "aftersales:partial", OrderID: o.ID, UserID: 42, Uses: 2}
	if _, e = c.SMSReceiveService.FreezeRefund(context.Background(), in); e != nil {
		t.Fatal(e)
	}
	if _, e = c.SMSReceiveService.ApproveRefund(context.Background(), in.RequestKey); e != nil {
		t.Fatal(e)
	}
	if e = db.Model(&orderdomain.Order{}).Where("id = ?", o.ID).Updates(map[string]any{"status": "partially_refunded", "refunded_amount": "6.00"}).Error; e != nil {
		t.Fatal(e)
	}
	if e = (integration{c}).CheckApprovedRefund(o.ID, in.RequestKey, money.FromDecimal(decimal.NewFromInt(6))); e != nil {
		t.Fatal(e)
	}
	if e = (integration{c}).CheckRefundAllowed(o.ID); !errors.Is(e, smscontract.ErrRefundBlocked) {
		t.Fatal("partial approval bypassed ordinary refund guard")
	}
	if _, e = c.SMSReceiveService.Start(context.Background(), 42, "unrefunded-remainder"); e != nil {
		t.Fatal(e)
	}
	v, e := c.SMSReceiveService.Me(42)
	if e != nil || v.AvailableUses != 2 || v.ReservedUses != 1 || v.RefundedUses != 2 {
		t.Fatalf("remaining entitlement %+v %v", v, e)
	}
}

func TestCapacityBootstrapIncludesOldUnpaidAndPaidUndeliveredOrders(t *testing.T) {
	c, db := fixture(t)
	input := packageInput("direct")
	input.Uses = 3
	p, e := writeProduct(c, 0, input)
	if e != nil {
		t.Fatal(e)
	}
	paid := paidOrder(t, c, p, 42, 1)
	pending := paidOrder(t, c, p, 42, 2)
	if e = db.Model(&orderdomain.Order{}).Where("id = ?", pending.ID).Updates(map[string]any{"status": "pending_payment", "paid_at": nil}).Error; e != nil {
		t.Fatal(e)
	}
	if e = db.Delete(&smsdomain.Capacity{}, 1).Error; e != nil {
		t.Fatal(e)
	}
	if _, e = c.SMSReceiveService.SyncCapacity(context.Background()); e != nil {
		t.Fatal(e)
	}
	v, e := c.SMSReceiveService.Capacity()
	if e != nil || v.HeldUses != 6 || v.CommittedUses != 3 {
		t.Fatalf("legacy order capacity %+v %v", v, e)
	}
	if _, e = (integration{c}).deliver(context.Background(), paid.ID); e != nil {
		t.Fatal(e)
	}
	v, e = c.SMSReceiveService.Capacity()
	if e != nil || v.HeldUses != 6 || v.CommittedUses != 3 {
		t.Fatalf("delivery counted twice %+v %v", v, e)
	}
}

func fixture(t *testing.T) (*container.Container, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:sms-wiring-%d?mode=memory&cache=shared", time.Now().UnixNano())), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sql, _ := db.DB()
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { sql.Close() })
	models := append(smsdomain.MigrationModels(), &categorydomain.Category{}, &productdomain.Product{}, &productdomain.ProductSKU{}, &orderdomain.Order{}, &orderdomain.OrderItem{}, &fulfillmentdomain.Fulfillment{})
	if err = db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	if err = db.Create(&categorydomain.Category{ID: 1, Slug: "test", NameJSON: jsonmap.JSON{"zh-CN": "test"}, IsActive: true}).Error; err != nil {
		t.Fatal(err)
	}
	c := &container.Container{ProductRepo: productstore.NewProductStore(db), ProductSKURepo: productstore.NewSKUStore(db), CategoryRepo: categorystore.NewCategoryStore(db), OrderStore: orderstore.New(db, "fixture-only-secret"), FulfillmentStore: fulfillmentstore.New(db)}
	c.ProductWriteService = catalogbootstrap.New(catalogbootstrap.Dependencies{Products: c.ProductRepo, SKUs: c.ProductSKURepo, Categories: c.CategoryRepo}).Write
	c.FulfillmentService = fulfillmentapp.New(fulfillmentapp.Options{OrderStore: c.OrderStore, FulfillmentStore: c.FulfillmentStore})
	c.SMSReceiveService = smsapp.NewService(smsapp.Options{Store: smsstore.New(db), AppSecretKey: "fixture-only-secret", Orders: integration{c}, ProviderFactory: func(string) smscontract.Provider { return capacityProvider{} }})
	if _, err = c.SMSReceiveService.UpdateSettings(smscontract.SettingsInput{Enabled: true, APIKey: "fixture-not-a-real-key", CostPerUse: "1"}); err != nil {
		t.Fatal(err)
	}
	if _, err = c.SMSReceiveService.SyncCapacity(context.Background()); err != nil {
		t.Fatal(err)
	}
	return c, db
}
func packageInput(mode string) ProductInput {
	return ProductInput{Title: "SMS test", CategoryID: 1, PriceAmount: "15.00", Uses: 10, Mode: mode, Enabled: true}
}

func TestSMSProductManagementCannotChangeExistingCatalog(t *testing.T) {
	c, db := fixture(t)
	p := productdomain.Product{ID: 100, CategoryID: 1, Slug: "existing-plus", TitleJSON: jsonmap.JSON{"zh-CN": "Plus"}, PriceAmount: money.FromDecimal(decimal.NewFromInt(120)), FulfillmentType: "manual", PurchaseType: "member", ManualStockTotal: 37, ManualStockLocked: 2, ManualStockSold: 13, IsActive: true}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	sku := productdomain.ProductSKU{ID: 100, ProductID: p.ID, SKUCode: "PH", PriceAmount: p.PriceAmount, ManualStockTotal: 37, ManualStockLocked: 2, ManualStockSold: 13, IsActive: true}
	if err := db.Create(&sku).Error; err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(p)
	beforeSKU, _ := json.Marshal(sku)
	if _, err := writeProduct(c, p.ID, packageInput("direct")); !errors.Is(err, smscontract.ErrNotFound) {
		t.Fatalf("foreign catalog edit accepted: %v", err)
	}
	created, err := writeProduct(c, 0, packageInput("direct"))
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == p.ID || created.SKUID == sku.ID {
		t.Fatal("reused existing product")
	}
	if err = db.Model(&productdomain.ProductSKU{}).Where("id = ?", created.SKUID).Updates(map[string]any{"manual_stock_locked": 3, "manual_stock_sold": 7}).Error; err != nil {
		t.Fatal(err)
	}
	edit := packageInput("card")
	edit.Uses = 20
	edit.PriceAmount = "25.00"
	if _, err = writeProduct(c, created.ID, edit); err != nil {
		t.Fatal(err)
	}
	var after productdomain.Product
	var afterSKU productdomain.ProductSKU
	db.First(&after, p.ID)
	db.First(&afterSKU, sku.ID)
	a, _ := json.Marshal(after)
	b, _ := json.Marshal(afterSKU)
	if string(before) != string(a) || string(beforeSKU) != string(b) {
		t.Fatal("existing catalog price, stock or settings changed")
	}
	var smsSKU productdomain.ProductSKU
	db.First(&smsSKU, created.SKUID)
	if smsSKU.ManualStockTotal != -1 || smsSKU.ManualStockLocked != 3 || smsSKU.ManualStockSold != 7 {
		t.Fatalf("editing package reset inventory: %+v", smsSKU)
	}
}

var testOrderSequence atomic.Uint64

func paidOrder(t *testing.T, c *container.Container, p *ProductView, user uint, quantity int) *orderdomain.Order {
	t.Helper()
	now := time.Now()
	o := &orderdomain.Order{OrderNo: fmt.Sprintf("sms-test-%d", testOrderSequence.Add(1)), UserID: user, Status: "paid", Currency: "CNY", PaidAt: &now, TotalAmount: money.FromDecimal(decimal.NewFromInt(15))}
	item := orderdomain.OrderItem{ProductID: p.ID, SKUID: p.SKUID, Quantity: quantity, TitleJSON: p.Title, UnitPrice: money.FromDecimal(decimal.NewFromInt(15)), TotalPrice: money.FromDecimal(decimal.NewFromInt(15)), FulfillmentType: "manual", SKUSnapshotJSON: jsonmap.JSON{"spec_values": map[string]any{"sms_receive_uses": p.Uses, "sms_receive_mode": p.Mode}}}
	if err := c.OrderStore.Create(o, []orderdomain.OrderItem{item}); err != nil {
		t.Fatal(err)
	}
	return o
}

func TestPaidDirectDeliveryUsesImmutableSnapshotAndIsIdempotent(t *testing.T) {
	c, _ := fixture(t)
	p, err := writeProduct(c, 0, packageInput("direct"))
	if err != nil {
		t.Fatal(err)
	}
	o := paidOrder(t, c, p, 42, 2)
	edit := packageInput("direct")
	edit.Uses = 99
	edit.PriceAmount = "88.00"
	if _, err = writeProduct(c, p.ID, edit); err != nil {
		t.Fatal(err)
	}
	d := integration{c}
	for i := 0; i < 3; i++ {
		v, e := d.deliver(context.Background(), o.ID)
		if e != nil {
			t.Fatal(e)
		}
		if !v.Handled || v.Uses != 20 || len(v.Codes) != 0 {
			t.Fatalf("wrong delivery: %+v", v)
		}
	}
	account, err := c.SMSReceiveService.Me(42)
	if err != nil {
		t.Fatal(err)
	}
	if account.AvailableUses != 20 {
		t.Fatalf("duplicated/changed credits: %+v", account)
	}
	current, _ := c.OrderStore.GetByID(o.ID)
	if current.Status != "delivered" || current.Fulfillment == nil || current.Fulfillment.DeliveredBy != nil || current.Fulfillment.Type != "auto" {
		t.Fatalf("delivery not finalized: %+v", current)
	}
	if err = d.CheckRefundAllowed(o.ID); !errors.Is(err, smscontract.ErrRefundBlocked) {
		t.Fatalf("unrevoked credits allow refund: %v", err)
	}
	if err = c.SMSReceiveService.RevokeDeliveryForRefund(context.Background(), o.ID); err != nil {
		t.Fatal(err)
	}
	if err = d.CheckRefundAllowed(o.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = d.deliver(context.Background(), o.ID); !errors.Is(err, smscontract.ErrRefundBlocked) {
		t.Fatal("replay resurrected revoked credits")
	}
}

func TestPaidCardsStayInStoreAndClaimChecksOwner(t *testing.T) {
	c, _ := fixture(t)
	p, err := writeProduct(c, 0, packageInput("card"))
	if err != nil {
		t.Fatal(err)
	}
	o := paidOrder(t, c, p, 42, 2)
	r := gin.New()
	g := r.Group("/api/v1", func(ctx *gin.Context) { ctx.Set("user_id", uint(99)); ctx.Next() })
	RegisterUser(g, c)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", fmt.Sprintf("/api/v1/sms-receive/orders/%d/claim", o.ID), nil))
	var result struct {
		StatusCode int `json:"status_code"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &result)
	if result.StatusCode != 404 {
		t.Fatalf("foreign owner claim response: %d %s", w.Code, w.Body.String())
	}
	account, _ := c.SMSReceiveService.Me(42)
	if account.TotalUses != 0 {
		t.Fatal("unauthorized claim created credits")
	}
	v, err := (integration{c}).deliver(context.Background(), o.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Codes) != 2 || v.URL != "/sms" {
		t.Fatalf("bad local cards %+v", v)
	}
	for _, code := range v.Codes {
		if !strings.HasPrefix(code, "SMS-") {
			t.Fatal("not a store code")
		}
		if _, err = c.SMSReceiveService.Redeem(context.Background(), 99, code); err != nil {
			t.Fatal(err)
		}
	}
	account, _ = c.SMSReceiveService.Me(99)
	if account.AvailableUses != 20 {
		t.Fatal("card uses mismatch")
	}
	if _, err = c.SMSReceiveService.Redeem(context.Background(), 99, v.Codes[0]); !errors.Is(err, smscontract.ErrUsed) {
		t.Fatal("redeemed card reused")
	}
}

func TestRecoverySkipsRevokedAndContinuesAfterBrokenOrder(t *testing.T) {
	c, db := fixture(t)
	previous := gormdb.DB
	gormdb.DB = db
	t.Cleanup(func() { gormdb.DB = previous })
	p, err := writeProduct(c, 0, packageInput("direct"))
	if err != nil {
		t.Fatal(err)
	}
	revoked := paidOrder(t, c, p, 42, 1)
	if err = c.SMSReceiveService.RevokeDeliveryForRefund(context.Background(), revoked.ID); err != nil {
		t.Fatal(err)
	}
	broken := paidOrder(t, c, p, 42, 1)
	if err = db.Model(&orderdomain.OrderItem{}).Where("order_id = ?", broken.ID).Update("quantity", -1).Error; err != nil {
		t.Fatal(err)
	}
	good := paidOrder(t, c, p, 42, 1)
	w := NewWorker(c)
	if err = w.recoverDeliveries(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := c.OrderStore.GetByID(good.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "delivered" {
		t.Fatal("one invalid delivery blocked later paid orders")
	}
	account, _ := c.SMSReceiveService.Me(42)
	if account.AvailableUses != 10 {
		t.Fatalf("unexpected balance: %+v", account)
	}
}

func TestDisabledOrUnregisteredSMSVariantCannotBePurchased(t *testing.T) {
	c, db := fixture(t)
	p, err := writeProduct(c, 0, packageInput("direct"))
	if err != nil {
		t.Fatal(err)
	}
	d := integration{c}
	if err = d.CheckProduct(p.ID, p.SKUID); err != nil {
		t.Fatal(err)
	}
	if err = d.CheckProduct(p.ID, 99999); !errors.Is(err, smscontract.ErrDisabled) {
		t.Fatal("unregistered SMS variant passed checkout")
	}
	if err = d.CheckProduct(99999, 99999); err != nil {
		t.Fatal("ordinary catalog behavior changed")
	}
	if err = db.Model(&productdomain.ProductSKU{}).Where("id = ?", p.SKUID).Update("spec_values_json", jsonmap.JSON{}).Error; err != nil {
		t.Fatal(err)
	}
	if err = d.CheckProduct(p.ID, p.SKUID); !errors.Is(err, smscontract.ErrDisabled) {
		t.Fatal("missing immutable entitlement snapshot passed checkout")
	}
}

// The ordinary editor historically serialized every spec value as a string.
// Existing orders and catalog rows must remain usable without rewriting them.
func TestLegacyStringSMSMetadataSurvivesCheckoutAndPaidDelivery(t *testing.T) {
	for _, mode := range []string{"direct", "card"} {
		t.Run(mode, func(t *testing.T) {
			c, db := fixture(t)
			p, err := writeProduct(c, 0, packageInput(mode))
			if err != nil {
				t.Fatal(err)
			}
			spec := jsonmap.JSON{"sms_receive_uses": "10", "sms_receive_mode": mode}
			if err = db.Model(&productdomain.ProductSKU{}).Where("id = ?", p.SKUID).Update("spec_values_json", spec).Error; err != nil {
				t.Fatal(err)
			}
			if err = (integration{c}).CheckProduct(p.ID, p.SKUID); err != nil {
				t.Fatalf("legacy checkout: %v", err)
			}
			o := paidOrder(t, c, p, 42, 2)
			if err = db.Model(&orderdomain.OrderItem{}).Where("order_id = ?", o.ID).Update("sku_snapshot_json", jsonmap.JSON{"spec_values": spec}).Error; err != nil {
				t.Fatal(err)
			}
			v, err := (integration{c}).deliver(context.Background(), o.ID)
			if err != nil || !v.Handled || v.Uses != 20 || v.Mode != mode {
				t.Fatalf("legacy delivery: %+v %v", v, err)
			}
		})
	}
}

func ordinaryEdit(t *testing.T, c *container.Container, id uint) productwrite.CreateProductInput {
	t.Helper()
	p, err := c.ProductRepo.GetAdminByID(idString(id))
	if err != nil {
		t.Fatal(err)
	}
	in := productwrite.CreateProductInput{CategoryID: p.CategoryID, Slug: p.Slug, TitleJSON: map[string]interface{}{"zh-CN": "Edited title"}, PriceAmount: p.PriceAmount.Decimal, CostPriceAmount: p.CostPriceAmount.Decimal, PurchaseType: p.PurchaseType, FulfillmentType: p.FulfillmentType, StockDisplayMode: p.StockDisplayMode}
	for _, s := range p.SKUs {
		spec := make(map[string]interface{}, len(s.SpecValuesJSON))
		for key, value := range s.SpecValuesJSON {
			spec[key] = value
		}
		in.SKUs = append(in.SKUs, productwrite.ProductSKUInput{ID: s.ID, SKUCode: s.SKUCode, SpecValuesJSON: spec, PriceAmount: s.PriceAmount.Decimal, CostPriceAmount: s.CostPriceAmount.Decimal, IsActive: &s.IsActive, SortOrder: s.SortOrder})
	}
	return in
}

func TestOrdinaryProductEditPreservesSMSFieldsOmittedByEditor(t *testing.T) {
	c, db := fixture(t)
	p, err := writeProduct(c, 0, packageInput("direct"))
	if err != nil {
		t.Fatal(err)
	}
	wholesale := productdomain.WholesalePriceTiers{{SKUID: p.SKUID, SKUCode: "SMS", MinQuantity: 5, UnitPrice: money.FromDecimal(decimal.NewFromInt(12))}}
	if err = db.Model(&productdomain.Product{}).Where("id = ?", p.ID).Update("wholesale_prices", wholesale).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Model(&productdomain.ProductSKU{}).Where("id = ?", p.SKUID).Updates(map[string]any{"manual_stock_locked": 3, "manual_stock_sold": 7}).Error; err != nil {
		t.Fatal(err)
	}
	before, err := c.ProductRepo.GetAdminByID(idString(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	in := ordinaryEdit(t, c, p.ID)
	in.SKUs[0].SpecValuesJSON = map[string]interface{}{"region": "test"}
	if _, err = c.ProductWriteService.Update(idString(p.ID), in); err != nil {
		t.Fatal(err)
	}
	if err = (integration{c}).CheckProduct(p.ID, p.SKUID); err != nil {
		t.Fatalf("title edit removed SMS configuration: %v", err)
	}
	after, err := c.ProductRepo.GetAdminByID(idString(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(before.WholesalePrices)
	b, _ := json.Marshal(after.WholesalePrices)
	if string(a) != string(b) || after.PriceAmount.String() != before.PriceAmount.String() || len(after.SKUs) != 1 {
		t.Fatal("title edit changed catalog pricing")
	}
	old, current := before.SKUs[0], after.SKUs[0]
	if current.ManualStockTotal != old.ManualStockTotal || current.ManualStockLocked != old.ManualStockLocked || current.ManualStockSold != old.ManualStockSold || current.PriceAmount.String() != old.PriceAmount.String() {
		t.Fatal("title edit changed existing SKU inventory or price")
	}
}

func TestOrdinaryProductEditRejectsSMSBindingChangesAtomically(t *testing.T) {
	for _, change := range []string{"uses", "mode", "code", "delete", "replace", "fulfillment", "null"} {
		t.Run(change, func(t *testing.T) {
			c, _ := fixture(t)
			p, err := writeProduct(c, 0, packageInput("direct"))
			if err != nil {
				t.Fatal(err)
			}
			before, _ := c.ProductRepo.GetAdminByID(idString(p.ID))
			in := ordinaryEdit(t, c, p.ID)
			switch change {
			case "uses":
				in.SKUs[0].SpecValuesJSON["sms_receive_uses"] = "11"
			case "mode":
				in.SKUs[0].SpecValuesJSON["sms_receive_mode"] = "card"
			case "code":
				in.SKUs[0].SKUCode = "REPLACED"
			case "delete":
				in.SKUs = nil
			case "replace":
				in.SKUs[0].ID = 0
			case "fulfillment":
				in.FulfillmentType = "auto"
			case "null":
				in.SKUs[0].SpecValuesJSON["sms_receive_uses"] = nil
			}
			if _, err = c.ProductWriteService.Update(idString(p.ID), in); !errors.Is(err, productcontract.ErrProductSMSManaged) {
				t.Fatalf("unsafe generic edit %s: %v", change, err)
			}
			after, _ := c.ProductRepo.GetAdminByID(idString(p.ID))
			a, _ := json.Marshal(before)
			b, _ := json.Marshal(after)
			if string(a) != string(b) {
				t.Fatal("rejected edit changed product or SKU")
			}
		})
	}
}

type metadataOrderQueue struct{}

func (metadataOrderQueue) Enabled() bool                                  { return true }
func (metadataOrderQueue) EnqueueTimeoutCancel(uint, time.Duration) error { return nil }
func (metadataOrderQueue) EnqueueStatusEmail(uint, string) error          { return nil }

func TestOrdinaryEditorSMSMetadataCheckoutPaymentDelivery(t *testing.T) {
	for _, mode := range []string{"direct", "card"} {
		t.Run(mode, func(t *testing.T) {
			c, db := fixture(t)
			if err := db.AutoMigrate(&promotiondomain.Promotion{}, &paymentdomain.Payment{}, &walletdomain.Account{}, &walletdomain.Transaction{}, &userdomain.User{}); err != nil {
				t.Fatal(err)
			}
			input := packageInput(mode)
			input.Uses = 3
			p, err := writeProduct(c, 0, input)
			if err != nil {
				t.Fatal(err)
			}
			// Simulate the existing generic editor's numeric-string payload.
			in := ordinaryEdit(t, c, p.ID)
			in.SKUs[0].SpecValuesJSON["sms_receive_uses"] = "3"
			if _, err = c.ProductWriteService.Update(idString(p.ID), in); err != nil {
				t.Fatal(err)
			}
			if err = (integration{c}).CheckProduct(p.ID, p.SKUID); err != nil {
				t.Fatal(err)
			}
			orders := orderapp.NewOrderService(orderapp.OrderServiceOptions{OrderStore: c.OrderStore, ProductStore: c.ProductRepo, ProductSKUStore: c.ProductSKURepo, PromotionRepo: promotionstore.New(db), Queue: metadataOrderQueue{}, ExpireMinutes: 15})
			orders.SetLocalProductGuard((integration{c}).CheckProduct)
			o, err := orders.CreateOrder(orderapp.CreateOrderInput{UserID: 42, Items: []orderapp.CreateOrderItem{{ProductID: p.ID, SKUID: p.SKUID, Quantity: 2}}, SkipRiskControl: true})
			if err != nil {
				t.Fatal(err)
			}
			capacity, err := c.SMSReceiveService.Capacity()
			if err != nil || capacity.HeldUses != 6 || capacity.CommittedUses != 0 {
				t.Fatalf("reservation %+v %v", capacity, err)
			}
			// Genuine wallet payment transaction and production paid-entitlement hook.
			wallet := walletstore.New(db)
			walletSvc := walletapp.NewService(walletapp.Options{Repository: wallet, Transactions: wallet})
			if err = db.Create(&userdomain.User{ID: 42, Email: "buyer@example.invalid", PasswordHash: "fixture"}).Error; err != nil {
				t.Fatal(err)
			}
			if err = db.Create(&walletdomain.Account{UserID: 42, Balance: money.FromDecimal(decimal.NewFromInt(100))}).Error; err != nil {
				t.Fatal(err)
			}
			pay := paymentapp.NewPaymentService(paymentapp.PaymentServiceOptions{OrderStore: c.OrderStore, ProductRepo: c.ProductRepo, ProductSKURepo: c.ProductSKURepo, PaymentStore: paymentstore.New(db, "fixture-only-secret"), WalletRepo: wallet, WalletService: walletSvc})
			pay.PaidEntitlements = integration{c}
			result, err := pay.CreatePayment(paymentapp.CreatePaymentInput{OrderID: o.ID, UseBalance: true})
			if err != nil || !result.OrderPaid {
				t.Fatalf("payment %+v %v", result, err)
			}
			capacity, err = c.SMSReceiveService.Capacity()
			if err != nil || capacity.HeldUses != 0 || capacity.CommittedUses != 6 {
				t.Fatalf("paid capacity %+v %v", capacity, err)
			}
			children, err := c.OrderStore.ListChildren(o.ID)
			if err != nil || len(children) != 1 {
				t.Fatalf("children=%d %v", len(children), err)
			}
			leaf, err := c.OrderStore.GetByID(children[0].ID)
			if err != nil || leaf.Status != "delivered" || leaf.Fulfillment == nil {
				t.Fatalf("delivery %+v %v", leaf, err)
			}
			v, err := (integration{c}).deliver(context.Background(), leaf.ID)
			if err != nil || !v.Handled || v.Uses != 6 || v.Mode != mode {
				t.Fatalf("entitlement %+v %v", v, err)
			}
			if mode == "card" {
				if len(v.Codes) != 2 {
					t.Fatalf("cards count %d", len(v.Codes))
				}
				for _, code := range v.Codes {
					if _, err = c.SMSReceiveService.Redeem(context.Background(), 42, code); err != nil {
						t.Fatal(err)
					}
				}
			}
			account, err := c.SMSReceiveService.Me(42)
			if err != nil || account.AvailableUses != 6 {
				t.Fatalf("credits %+v %v", account, err)
			}
			var sku productdomain.ProductSKU
			if err = db.First(&sku, p.SKUID).Error; err != nil {
				t.Fatal(err)
			}
			if sku.PriceAmount.String() != "15.00" || sku.ManualStockTotal != -1 || sku.ManualStockLocked != 0 {
				t.Fatalf("catalog changed price=%s total=%d locked=%d", sku.PriceAmount.String(), sku.ManualStockTotal, sku.ManualStockLocked)
			}
		})
	}
}

func TestSMSMetadataWithoutRegisteredOfferCannotReserveOrder(t *testing.T) {
	c, db := fixture(t)
	if err := db.AutoMigrate(&promotiondomain.Promotion{}); err != nil {
		t.Fatal(err)
	}
	p, err := writeProduct(c, 0, packageInput("direct"))
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Where("product_id = ?", p.ID).Delete(&smsdomain.Offer{}).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Model(&productdomain.ProductSKU{}).Where("id = ?", p.SKUID).Update("spec_values_json", jsonmap.JSON{"sms_receive_uses": "10", "sms_receive_mode": "direct"}).Error; err != nil {
		t.Fatal(err)
	}
	orders := orderapp.NewOrderService(orderapp.OrderServiceOptions{OrderStore: c.OrderStore, ProductStore: c.ProductRepo, ProductSKUStore: c.ProductSKURepo, PromotionRepo: promotionstore.New(db), Queue: metadataOrderQueue{}, ExpireMinutes: 15})
	orders.SetLocalProductGuard((integration{c}).CheckProduct)
	if _, err = orders.CreateOrder(orderapp.CreateOrderInput{UserID: 42, Items: []orderapp.CreateOrderItem{{ProductID: p.ID, SKUID: p.SKUID, Quantity: 1}}, SkipRiskControl: true}); !errors.Is(err, smscontract.ErrDisabled) {
		t.Fatalf("unregistered SMS metadata bypassed checkout: %v", err)
	}
	var count int64
	if err = db.Model(&orderdomain.Order{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("failed checkout persisted orders %d %v", count, err)
	}
	v, err := c.SMSReceiveService.Capacity()
	if err != nil || v.HeldUses != 0 || v.CommittedUses != 0 {
		t.Fatalf("unregistered order reserved capacity %+v %v", v, err)
	}
}

// Everything below uses an in-process gateway and supplier; no network or paid
// allocation is performed. The real payment and refund ledgers are exercised.
type numberSupplier struct {
	calls  int
	reject bool
	state  string
}

func (*numberSupplier) Balance(context.Context) (string, error) { return "5.16", nil }
func (*numberSupplier) Countries(context.Context) ([]smscontract.NumberCountry, error) {
	return nil, nil
}
func (*numberSupplier) Prices(context.Context) ([]smscontract.NumberPrice, error) {
	return []smscontract.NumberPrice{{CountryID: 12, CountryName: "Philippines", CountryCode: "PH", PoolID: 7, CostUSD: "0.05"}}, nil
}
func (p *numberSupplier) Purchase(_ context.Context, in smscontract.NumberPurchase) (*smscontract.NumberResult, error) {
	p.calls++
	if in.MaxPriceUSD != "0.05" || in.PoolID != 7 || in.CountryID != 12 {
		return nil, fmt.Errorf("quote snapshot changed")
	}
	if p.reject {
		return nil, &smscontract.RejectedPurchase{}
	}
	return &smscontract.NumberResult{ID: "fixture-number", Phone: "+639000000000", ExpiresAt: time.Now().Add(20 * time.Minute)}, nil
}
func (p *numberSupplier) Check(context.Context, string) (*smscontract.NumberStatus, error) {
	return &smscontract.NumberStatus{Status: p.state, SMSCode: "123456", FullSMS: "Synthetic code"}, nil
}
func (*numberSupplier) Cancel(context.Context, string) (string, error) { return "refunded", nil }

type numberGateway struct{}

func (numberGateway) Type() string                              { return "epay" }
func (numberGateway) ValidateConfig(jsonmap.JSON, string) error { return nil }
func (numberGateway) CreatePayment(_ context.Context, _ jsonmap.JSON, in paymentcontract.GatewayCreateInput) (*paymentcontract.GatewayCreateResult, error) {
	return &paymentcontract.GatewayCreateResult{ProviderRef: fmt.Sprint(in.PaymentID), QRCodeURL: "https://example.invalid/fixture-only", AmountSent: in.Amount.String(), CurrencySent: "CNY"}, nil
}
func (numberGateway) Lookup(string, string) (paymentcontract.GatewayProvider, bool) {
	return numberGateway{}, true
}

type numberFixture struct {
	c   *container.Container
	db  *gorm.DB
	p   *numberSupplier
	now time.Time
}

func setupNumbers(t *testing.T) *numberFixture {
	t.Helper()
	c, db := fixture(t)
	if e := db.AutoMigrate(&paymentdomain.Payment{}, &paymentdomain.PaymentChannel{}, &walletdomain.Account{}, &walletdomain.Transaction{}, &userdomain.User{}, &orderdomain.OrderRefundRecord{}, &carddomain.Secret{}, &coupondomain.Coupon{}, &coupondomain.CouponUsage{}); e != nil {
		t.Fatal(e)
	}
	w := walletstore.New(db)
	c.WalletService = walletapp.NewService(walletapp.Options{Repository: w, Transactions: w})
	c.OrderService = orderapp.NewOrderService(orderapp.OrderServiceOptions{OrderStore: c.OrderStore, ProductStore: c.ProductRepo, ProductSKUStore: c.ProductSKURepo, WalletService: c.WalletService})
	c.OrderRefundService = orderrefund.New(c.OrderStore, nil, nil, nil, c.WalletService, nil)
	c.OrderRefundService.SetEntitlementRefundGuard(integration{c})
	f := &numberFixture{c: c, db: db, p: &numberSupplier{state: "waiting"}, now: time.Now()}
	c.SMSReceiveService = smsapp.NewService(smsapp.Options{Store: smsstore.NewWithWallet(db, func(tx *gorm.DB) walletcontract.Repository { return walletstore.New(tx) }), Wallet: c.WalletService, NumberPayments: numberPayments{integration{c}}, AppSecretKey: "fixture-only-secret", Now: func() time.Time { return f.now }, PricingProviderFactory: func(string) smscontract.PricingProvider { return f.p }, NumberProviderFactory: func(string) smscontract.NumberProvider { return f.p }})
	yes := true
	if _, e := c.SMSReceiveService.UpdatePricingSettings(smscontract.PricingSettingsInput{APIKey: "fixture-only-key", Enabled: &yes}); e != nil {
		t.Fatal(e)
	}
	if e := db.Create(&userdomain.User{ID: 42, Email: "number-" + uuid.NewString() + "@example.invalid", PasswordHash: "fixture"}).Error; e != nil {
		t.Fatal(e)
	}
	if e := db.Create(&walletdomain.Account{UserID: 42, Balance: money.FromDecimal(decimal.NewFromInt(10))}).Error; e != nil {
		t.Fatal(e)
	}
	for i, method := range []string{"alipay", "wechat", "qqpay"} {
		if e := db.Create(&paymentdomain.PaymentChannel{ID: uint(i + 1), Name: method, ProviderType: "epay", ChannelType: method, InteractionMode: "qr", IsActive: true, ConfigJSON: jsonmap.JSON{}}).Error; e != nil {
			t.Fatal(e)
		}
	}
	c.PaymentService = paymentapp.NewPaymentService(paymentapp.PaymentServiceOptions{OrderStore: c.OrderStore, ProductRepo: c.ProductRepo, ProductSKURepo: c.ProductSKURepo, PaymentStore: paymentstore.New(db, "fixture-only-secret"), ChannelStore: paymentstore.NewChannelStore(db), WalletRepo: w, WalletService: c.WalletService, PaymentProviderRegistry: numberGateway{}})
	c.PaymentService.PaidEntitlements = integration{c}
	return f
}
func (f *numberFixture) reserve(t *testing.T, method string) *smsdomain.NumberOrder {
	t.Helper()
	q, e := f.c.SMSReceiveService.QuoteNumber(context.Background(), 42, 12)
	if e != nil {
		t.Fatal(e)
	}
	n, e := f.c.SMSReceiveService.BuyNumberWithMethod(context.Background(), 42, q.ID, method)
	if e != nil || n.Status != "pending_payment" || n.CommerceOrderNo == "" || f.p.calls != 0 {
		t.Fatalf("reservation=%+v error=%v calls=%d", n, e, f.p.calls)
	}
	again, e := f.c.SMSReceiveService.BuyNumberWithMethod(context.Background(), 42, q.ID, method)
	if e != nil || again.ID != n.ID || again.CommerceOrderNo != n.CommerceOrderNo {
		t.Fatal("reservation retry was not idempotent", e)
	}
	return n
}
func (f *numberFixture) payment(t *testing.T, n *smsdomain.NumberOrder, channel uint, balance bool) *paymentapp.CreatePaymentResult {
	t.Helper()
	o, e := (numberPayments{integration{f.c}}).readOrder(n)
	if e != nil {
		t.Fatal(e)
	}
	r, e := f.c.PaymentService.CreatePayment(paymentapp.CreatePaymentInput{OrderID: o.ID, ChannelID: channel, UseBalance: balance, Context: context.Background()})
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func (f *numberFixture) callback(t *testing.T, r *paymentapp.CreatePaymentResult) {
	t.Helper()
	p := r.Payment
	in := paymentapp.PaymentCallbackInput{PaymentID: p.ID, ChannelID: p.ChannelID, OrderNo: p.GatewayOrderNo, Status: "success", ProviderRef: p.ProviderRef, Amount: p.Amount, Currency: "CNY"}
	bad := in
	bad.Amount = money.FromDecimal(decimal.NewFromInt(999))
	if _, e := f.c.PaymentService.HandleCallback(bad); e == nil {
		t.Fatal("wrong payment amount accepted")
	}
	for i := 0; i < 2; i++ {
		if _, e := f.c.PaymentService.HandleCallback(in); e != nil {
			t.Fatal(e)
		}
	}
	if f.p.calls != 0 {
		t.Fatal("callback allocated a number")
	}
}
func (f *numberFixture) refresh(t *testing.T, n *smsdomain.NumberOrder, cancel bool) *smsdomain.NumberOrder {
	t.Helper()
	v, e := f.c.SMSReceiveService.RefreshNumber(context.Background(), 42, n.ID, cancel)
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func (f *numberFixture) balance(t *testing.T, want string) {
	t.Helper()
	a, e := f.c.WalletService.GetAccount(42)
	if e != nil || a.Balance.String() != want {
		t.Fatalf("wallet=%+v want=%s err=%v", a, want, e)
	}
}

func TestNumberOnlinePaymentAndDelivery(t *testing.T) {
	for i, method := range []string{"alipay", "wechat"} {
		t.Run(method, func(t *testing.T) {
			f := setupNumbers(t)
			n := f.reserve(t, method)
			f.balance(t, "10.00")
			o, _ := (numberPayments{integration{f.c}}).readOrder(n)
			if _, e := f.c.PaymentService.CreatePayment(paymentapp.CreatePaymentInput{OrderID: o.ID, ChannelID: 3}); e == nil {
				t.Fatal("unrequested channel accepted")
			}
			if _, e := f.c.SMSReceiveService.RefreshNumber(context.Background(), 99, n.ID, false); e == nil {
				t.Fatal("other user accessed order")
			}
			r := f.payment(t, n, uint(i+1), false)
			f.callback(t, r)
			n = f.refresh(t, n, false)
			if n.Status != "waiting" || f.p.calls != 1 {
				t.Fatalf("allocation %+v calls=%d", n, f.p.calls)
			}
			f.refresh(t, n, false)
			if f.p.calls != 1 {
				t.Fatal("duplicate allocation")
			}
			f.balance(t, "10.00")
			f.now = f.now.Add(31 * time.Second)
			f.p.state = "received"
			n = f.refresh(t, n, false)
			if n.Status != "received" || n.SMSCode != "123456" || !n.PaymentSynced {
				t.Fatalf("delivery %+v", n)
			}
			o, _ = f.c.OrderStore.GetByID(o.ID)
			if o.Status != "delivered" || o.Fulfillment == nil {
				t.Fatal("commerce delivery missing")
			}
			f.refresh(t, n, true)
			f.balance(t, "10.00")
		})
	}
}
func TestNumberPaidFailureRefundAndRetry(t *testing.T) {
	for _, walletOnly := range []bool{false, true} {
		t.Run(fmt.Sprint(walletOnly), func(t *testing.T) {
			f := setupNumbers(t)
			n := f.reserve(t, "alipay")
			r := f.payment(t, n, 1, walletOnly)
			if !walletOnly {
				f.callback(t, r)
			} else if !r.OrderPaid {
				t.Fatal("wallet payment not paid")
			}
			f.p.reject = true
			n = f.refresh(t, n, false)
			if n.Status != "refunded" || f.p.calls != 1 {
				t.Fatalf("refund %+v", n)
			}
			want := "10.34"
			if walletOnly {
				want = "10.00"
			}
			f.balance(t, want)
			// Replay settlement after a crash between the credit and SMS state update.
			if e := f.db.Model(&smsdomain.NumberOrder{}).Where("id = ?", n.ID).Update("status", "refund_pending").Error; e != nil {
				t.Fatal(e)
			}
			f.refresh(t, n, false)
			f.balance(t, want)
			var count int64
			f.db.Model(&walletdomain.Transaction{}).Where("reference = ?", numberRefundKey(n)).Count(&count)
			if count != 1 {
				t.Fatal("refund duplicated", count)
			}
			o, _ := (numberPayments{integration{f.c}}).readOrder(n)
			if e := (integration{f.c}).CheckRefundAllowed(o.ID); !errors.Is(e, smscontract.ErrRefundBlocked) {
				t.Fatal("ordinary refund bypass", e)
			}
		})
	}
}
func TestNumberCancelLatePaymentRefundOnly(t *testing.T) {
	f := setupNumbers(t)
	n := f.reserve(t, "wechat")
	r := f.payment(t, n, 2, false)
	n = f.refresh(t, n, true)
	if n.Status != "cancelled" || f.p.calls != 0 {
		t.Fatalf("cancel %+v", n)
	}
	f.balance(t, "10.00")
	f.callback(t, r)
	n = f.refresh(t, n, false)
	if n.Status != "refunded" || f.p.calls != 0 {
		t.Fatalf("late payment allocated %+v calls=%d", n, f.p.calls)
	}
	f.balance(t, "10.34")
}
func TestNumberExpiredQuoteAndPaymentRecovery(t *testing.T) {
	f := setupNumbers(t)
	q, e := f.c.SMSReceiveService.QuoteNumber(context.Background(), 42, 12)
	if e != nil {
		t.Fatal(e)
	}
	f.now = f.now.Add(61 * time.Second)
	if _, e = f.c.SMSReceiveService.BuyNumberWithMethod(context.Background(), 42, q.ID, "alipay"); !errors.Is(e, smscontract.ErrQuoteExpired) {
		t.Fatal(e)
	}
	n := f.reserve(t, "alipay")
	r := f.payment(t, n, 1, false)
	// Lose the post-commit hook, then recover without allocating in the callback.
	f.c.PaymentService.PaidEntitlements = nil
	f.callback(t, r)
	previous := gormdb.DB
	gormdb.DB = f.db
	t.Cleanup(func() { gormdb.DB = previous })
	if e := NewWorker(f.c).recoverNumberPayments(context.Background()); e != nil {
		t.Fatal(e)
	}
	n = f.refresh(t, n, false)
	if n.Status != "waiting" || f.p.calls != 1 {
		t.Fatal("lost callback not recovered")
	}
}

func TestNumberUnpaidExpiryAndDelayedWorker(t *testing.T) {
	for _, paid := range []bool{false, true} {
		t.Run(fmt.Sprint(paid), func(t *testing.T) {
			f := setupNumbers(t)
			n := f.reserve(t, "alipay")
			if paid {
				r := f.payment(t, n, 1, false)
				f.callback(t, r)
			}
			// The worker may restart after the payment deadline. A timely payment must
			// remain deliverable, while an unpaid reservation expires without any spend.
			f.now = f.now.Add(16 * time.Minute)
			n = f.refresh(t, n, false)
			if paid {
				if n.Status != "waiting" || f.p.calls != 1 {
					t.Fatalf("timely payment lost %+v", n)
				}
			} else {
				if n.Status != "cancelled" || f.p.calls != 0 {
					t.Fatalf("unpaid expiration %+v", n)
				}
			}
			f.balance(t, "10.00")
		})
	}
}
func TestNumberPaidCancellationRefundsOnce(t *testing.T) {
	f := setupNumbers(t)
	n := f.reserve(t, "wechat")
	r := f.payment(t, n, 2, false)
	f.callback(t, r)
	n = f.refresh(t, n, false)
	if n.Status != "waiting" {
		t.Fatal(n.Status)
	}
	n = f.refresh(t, n, true)
	if n.Status != "refunded" {
		t.Fatal(n.Status)
	}
	f.refresh(t, n, true)
	f.balance(t, "10.34")
	if f.p.calls != 1 {
		t.Fatal("cancellation bought a replacement")
	}
}
func TestNumberCancelledMixedPaymentCreditsOnlyReceivedFunds(t *testing.T) {
	f := setupNumbers(t)
	if e := f.db.Model(&walletdomain.Account{}).Where("user_id = ?", 42).Update("balance", "0.10").Error; e != nil {
		t.Fatal(e)
	}
	n := f.reserve(t, "alipay")
	r := f.payment(t, n, 1, true)
	f.balance(t, "0.00")
	if r.Payment.Amount.String() != "0.24" {
		t.Fatal("mixed payment amount", r.Payment.Amount.String())
	}
	n = f.refresh(t, n, true)
	f.balance(t, "0.10")
	f.callback(t, r)
	n = f.refresh(t, n, false)
	f.balance(t, "0.34")
	if f.p.calls != 0 || n.Status != "cancelled" {
		t.Fatal("underpaid cancelled order allocated", n)
	}
}
