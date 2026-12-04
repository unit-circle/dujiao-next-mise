package aftersalesbootstrap

import (
	"context"
	"errors"
	"fmt"
	"github.com/dujiao-next/internal/app/container"
	aftercontract "github.com/dujiao-next/internal/modules/aftersales/contract"
	afterdomain "github.com/dujiao-next/internal/modules/aftersales/domain"
	orderrefund "github.com/dujiao-next/internal/modules/order/application/refund"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	procurement "github.com/dujiao-next/internal/modules/procurement/contract"
	sms "github.com/dujiao-next/internal/modules/smsreceive/contract"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	walletstore "github.com/dujiao-next/internal/modules/wallet/infrastructure/gormstore"
	withdrawapp "github.com/dujiao-next/internal/modules/wallet/withdrawal/application"
	withdrawcontract "github.com/dujiao-next/internal/modules/wallet/withdrawal/contract"
	withdrawstore "github.com/dujiao-next/internal/modules/wallet/withdrawal/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"time"
)

type dependencies struct {
	c     *container.Container
	store aftercontract.Store
}

func (d dependencies) Read(ctx context.Context, no string, uid uint) (*aftercontract.Order, error) {
	o, e := d.c.OrderStore.GetAnyByOrderNoAndUser(no, uid)
	if e != nil || o == nil {
		return nil, e
	}
	return d.describe(o)
}
func (d dependencies) ReadID(ctx context.Context, id uint) (*aftercontract.Order, error) {
	o, e := d.c.OrderStore.GetByID(id)
	if e != nil || o == nil {
		return nil, e
	}
	return d.describe(o)
}
func (d dependencies) describe(o *orderdomain.Order) (*aftercontract.Order, error) {
	v := &aftercontract.Order{ID: o.ID, UserID: o.UserID, OrderNo: o.OrderNo, Currency: o.Currency, Total: o.TotalAmount.Decimal.StringFixed(2), Refunded: o.RefundedAmount.Decimal.StringFixed(2), Paid: o.PaidAt != nil, Leaf: len(o.Children) == 0, Kind: "unsupported"}
	if o.ParentID != nil {
		parent, err := d.c.OrderStore.GetByID(*o.ParentID)
		if err != nil {
			return nil, err
		}
		if parent != nil {
			v.ParentOrderNo = parent.OrderNo
		}
	}
	cfg, e := d.c.SettingService.GetOrderRefundConfig()
	if e != nil {
		return nil, e
	}
	if cfg.MaxRefundDays > 0 {
		at := o.CreatedAt
		if o.PaidAt != nil {
			at = *o.PaidAt
		}
		until := at.AddDate(0, 0, cfg.MaxRefundDays)
		v.Deadline = &until
	}
	smsCount := 0
	for _, item := range o.Items {
		_, _, present, err := sms.ParseEntitlementSpec(item.SKUSnapshotJSON["spec_values"])
		if err != nil {
			return nil, err
		}
		if present {
			smsCount++
		}
	}
	if len(o.Items) > 0 && smsCount == len(o.Items) {
		v.Kind = "sms"
	} else if smsCount == 0 {
		p, err := d.c.ProcurementOrderRepo.GetByLocalOrderID(o.ID)
		if err != nil {
			return nil, err
		}
		if p != nil {
			v.Kind = "supplier"
		}
	}
	return v, nil
}
func supplierView(v *procurement.SupplierRefundStatus) *aftercontract.Supplier {
	if v == nil {
		return nil
	}
	o := &aftercontract.Supplier{Supported: v.Supported, Eligible: v.Eligible, Confirmed: v.Confirmed, Declined: v.State == "DECLINED", State: v.State, Deadline: v.RefundUntil}
	if v.AdminReferences != nil {
		o.ProcurementID = v.AdminReferences.ProcurementOrderID
		o.ProviderOrderID = v.AdminReferences.UpstreamOrderNo
	}
	return o
}
func (d dependencies) Supplier(ctx context.Context, id uint) (*aftercontract.Supplier, error) {
	v, e := d.c.ProcurementOrderService.GetSupplierRefund(ctx, id)
	if errors.Is(e, procurement.ErrSupplierRefundUnsupported) {
		return &aftercontract.Supplier{}, nil
	}
	return supplierView(v), e
}
func (d dependencies) RequestSupplier(ctx context.Context, id uint, key string) (*aftercontract.Supplier, error) {
	v, e := d.c.ProcurementOrderService.RequestSupplierRefund(ctx, id, key)
	if errors.Is(e, procurement.ErrSupplierRefundUncertain) && v != nil {
		return supplierView(v), nil
	}
	if errors.Is(e, procurement.ErrSupplierRefundNotAllowed) || errors.Is(e, procurement.ErrSupplierRefundUnsupported) {
		return supplierView(v), aftercontract.ErrIneligible
	}
	return supplierView(v), e
}
func (d dependencies) Credit(ctx context.Context, r *afterdomain.Request) (uint, error) {
	v, e := decimal.NewFromString(r.ApprovedAmount)
	if e != nil {
		return 0, aftercontract.ErrInvalid
	}
	_, txn, _, e := d.c.OrderRefundService.AdminRefundToWallet(orderrefund.AdminRefundToWalletInput{OrderID: r.OrderID, Amount: money.FromDecimal(v), Remark: fmt.Sprintf("aftersales #%d", r.ID), IdempotencyKey: r.RequestKey})
	if e != nil {
		return 0, e
	}
	if txn == nil {
		return 0, aftercontract.ErrConflict
	}
	return txn.UserID, nil
}
func (d dependencies) CheckRefundAllowed(id uint) error {
	r, e := d.store.Latest(id)
	if e != nil {
		return e
	}
	if r != nil && r.ActiveOrderID != nil {
		return aftercontract.ErrConflict
	}
	o, e := d.ReadID(context.Background(), id)
	if e != nil {
		return e
	}
	if o != nil && o.Kind == "sms" {
		return d.c.SMSReceiveService.CheckRefundAllowed(id)
	}
	return nil
}
func (d dependencies) CheckApprovedRefund(id uint, key string, value money.Amount) error {
	r, e := d.store.ByKey(key)
	if e != nil {
		return e
	}
	if r == nil || r.OrderID != id || r.ApprovedBy == 0 || (r.Status != "settling" && r.Status != "refunded") {
		return aftercontract.ErrConflict
	}
	expected, e := decimal.NewFromString(r.ApprovedAmount)
	if e != nil || !expected.Equal(value.Decimal) {
		return aftercontract.ErrConflict
	}
	if r.Kind == "sms" {
		h, e := d.c.SMSReceiveService.ApproveRefund(context.Background(), key)
		if e != nil {
			return e
		}
		if h == nil || h.State != "approved" || h.OrderID != id || h.Uses != r.Uses || h.TotalUses != r.TotalUses {
			return sms.ErrRefundBlocked
		}
	}
	if r.Kind == "supplier" && r.UpstreamStatus != "REFUNDED" { // State can remain APPROVED; inspect definitive order receipt.
		v, e := d.Supplier(context.Background(), id)
		if e != nil {
			return e
		}
		if v == nil || !v.Confirmed {
			return aftercontract.ErrConflict
		}
	}
	return nil
}

type cashAdapter struct{ tx *gorm.DB }

func (c cashAdapter) Lock(uid uint, currency string) (*aftercontract.CashBalance, error) {
	repo := walletstore.New(c.tx)
	a, e := repo.GetAccountByUserIDForUpdate(uid)
	if e != nil || a == nil {
		return nil, e
	}
	funding := withdrawstore.New(c.tx, fundingOrders)
	rows, e := funding.FundingTransactions(uid)
	if e != nil {
		return nil, e
	}
	orders, e := funding.FundingOrders(uid)
	if e != nil {
		return nil, e
	}
	cash, e := withdrawapp.ProvenCash(a, rows, orders, currency)
	if e != nil {
		return nil, e
	}
	return &aftercontract.CashBalance{UserID: uid, Balance: a.Balance.Decimal.StringFixed(2), Frozen: a.FrozenBalance.Decimal.StringFixed(2), Currency: currency, Withdrawable: cash.StringFixed(2)}, nil
}
func (c cashAdapter) Save(b *aftercontract.CashBalance, at time.Time) error {
	repo := walletstore.New(c.tx)
	a, e := repo.GetAccountByUserIDForUpdate(b.UserID)
	if e != nil {
		return e
	}
	if a == nil {
		return aftercontract.ErrFunds
	}
	balance, e := decimal.NewFromString(b.Balance)
	if e != nil {
		return e
	}
	frozen, e := decimal.NewFromString(b.Frozen)
	if e != nil {
		return e
	}
	a.Balance = money.FromDecimal(balance)
	a.FrozenBalance = money.FromDecimal(frozen)
	a.UpdatedAt = at
	return repo.UpdateAccount(a)
}
func (c cashAdapter) Record(m aftercontract.Movement) error {
	value, e := decimal.NewFromString(m.Amount)
	if e != nil {
		return e
	}
	before, e := decimal.NewFromString(m.Before)
	if e != nil {
		return e
	}
	after, e := decimal.NewFromString(m.After)
	if e != nil {
		return e
	}
	return walletstore.New(c.tx).CreateTransaction(&walletdomain.Transaction{UserID: m.UserID, OrderID: &m.OrderID, OperatorAdminID: &m.AdminID, Type: m.Kind, Direction: m.Direction, Amount: money.FromDecimal(value), BalanceBefore: money.FromDecimal(before), BalanceAfter: money.FromDecimal(after), Currency: m.Currency, Reference: m.Reference, Remark: "after-sales cash refund", CreatedAt: m.At, UpdatedAt: m.At})
}
func fundingOrders(tx *gorm.DB, uid uint) (map[uint]withdrawcontract.FundingOrder, error) {
	var rows []orderdomain.Order
	e := tx.Where("user_id = ? OR id IN (SELECT order_id FROM wallet_transactions WHERE user_id = ? AND order_id IS NOT NULL)", uid, uid).Find(&rows).Error
	if e != nil {
		return nil, e
	}
	parents := []uint{}
	for _, r := range rows {
		if r.ParentID != nil {
			parents = append(parents, *r.ParentID)
		}
	}
	if len(parents) > 0 {
		var p []orderdomain.Order
		if e = tx.Where("id IN ?", parents).Find(&p).Error; e != nil {
			return nil, e
		}
		rows = append(rows, p...)
	}
	out := map[uint]withdrawcontract.FundingOrder{}
	for _, r := range rows {
		out[r.ID] = withdrawcontract.FundingOrder{ID: r.ID, ParentID: r.ParentID, TotalAmount: r.TotalAmount, WalletPaidAmount: r.WalletPaidAmount, OnlinePaidAmount: r.OnlinePaidAmount, PaidAt: r.PaidAt}
	}
	return out, nil
}
