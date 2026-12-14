package directclosure

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	procurementcontract "github.com/dujiao-next/internal/modules/procurement/contract"
	procurementdomain "github.com/dujiao-next/internal/modules/procurement/domain"
	"github.com/shopspring/decimal"
)

type Service struct {
	DirectOrders       procurementcontract.DirectOrderReader
	Repository         procurementcontract.Repository
	Connections        procurementcontract.ConnectionProvider
	OrderLifecycle     procurementcontract.OrderLifecycle
	DownstreamCallback procurementcontract.DownstreamCallbackEnqueuer
	RefundDirect       func(uint, string) error
	NeedsReview        func(error) bool
	NotifyFailure      func(*procurementdomain.Order, string)
}

// A cancellation notification is only a hint. Do not refund on transport
// errors, rejected submissions, or an unverified order number.
func (s *Service) Reconcile(p *procurementdomain.Order) (bool, error) {
	if s.DirectOrders == nil {
		return false, nil
	}
	b, err := s.DirectOrders.ReadDirectOrder(p.LocalOrderNo)
	if err != nil {
		return true, err
	}
	if b == nil {
		if strings.HasPrefix(p.LocalOrderNo, "MQ") {
			return true, procurementcontract.ErrSupplierRefundBinding
		}
		return false, nil
	}
	store, ok := s.Repository.(procurementcontract.DirectClosureStore)
	if !ok || s.RefundDirect == nil || s.NeedsReview == nil {
		return true, procurementcontract.ErrSupplierRefundUnsupported
	}
	if err = s.verifyDirectRelease(p, b, store); err != nil {
		logger.Warnw("procurement_direct_release_retry", "procurement_order_id", p.ID, "error", err)
		if errors.Is(err, procurementcontract.ErrSupplierRefundBinding) || errors.Is(err, procurementcontract.ErrStatusInvalid) || errors.Is(err, procurementcontract.ErrSupplierRefundUncertain) {
			s.NotifyFailure(p, "direct release requires verification")
		}
	}
	return true, err
}

func (s *Service) verifyDirectRelease(p *procurementdomain.Order, b *procurementcontract.DirectOrderBinding, store procurementcontract.DirectClosureStore) error {
	local := p.LocalOrder
	if p.Status != constants.ProcurementStatusAccepted || p.UpstreamOrderID == 0 || p.UpstreamOrderNo == "" ||
		b.ConnectionID != p.ConnectionID || b.QuoteID == "" || b.SKU == "" || b.TotalMinor == "" || b.SKUID == 0 ||
		local == nil || local.ID != p.LocalOrderID || local.OrderNo != p.LocalOrderNo || local.ParentID == nil || local.UserID == 0 || b.UserID != local.UserID ||
		len(local.Items) != 1 || local.Items[0].ProductID != b.ProductID || local.Items[0].SKUID != b.LocalSKUID || local.Items[0].Quantity != 1 ||
		local.Currency != p.Currency || !local.TotalAmount.Decimal.Equal(p.LocalSellAmount.Decimal) {
		return procurementcontract.ErrSupplierRefundBinding
	}
	conn, err := s.Connections.Open(p.ConnectionID)
	if err != nil {
		return err
	}
	source, ok := conn.(procurementcontract.SupplierRefundConnection)
	if !ok {
		return procurementcontract.ErrSupplierRefundUnsupported
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	d, err := source.GetSupplierRefund(ctx, p.UpstreamOrderID)
	if err != nil {
		return err
	}
	cost, e := decimal.NewFromString(b.TotalMinor)
	if e != nil || !cost.IsPositive() || !cost.Shift(-2).Equal(p.UpstreamAmount.Decimal) ||
		d == nil || d.OrderID != p.UpstreamOrderID || d.OrderNo != p.UpstreamOrderNo || d.QuoteID != b.QuoteID || d.SKU != b.SKU ||
		d.TotalMinor != b.TotalMinor || d.Quantity != 1 || d.FulfillmentMode != "DIRECT" || d.Currency != b.Currency || d.Currency != p.UpstreamCurrency {
		return procurementcontract.ErrSupplierRefundBinding
	}
	if d.OrderStatus != "RELEASED" || d.State != "NONE" {
		return procurementcontract.ErrSupplierRefundUncertain
	}
	reason := "undelivered"
	if d.ClosureReason == "ineligible" {
		reason = d.ClosureReason
	}
	state, err := store.BeginDirectClosure(p, reason, time.Now())
	if err != nil || state == "" {
		return err
	}
	if state != "pending" && state != "credited" {
		return procurementcontract.ErrSupplierRefundUncertain
	}
	// Never backfill an order placed before automatic refunds were enabled.
	review := !b.AutoRefundOnRelease
	if !review {
		err = s.RefundDirect(p.LocalOrderID, p.LocalOrderNo)
		review = err != nil && s.NeedsReview(err)
	}
	if err != nil && !review {
		return err
	}
	won, err := store.EndDirectClosure(p, review, time.Now())
	if err != nil || !won {
		return err
	}
	if review {
		s.NotifyFailure(p, "direct order closed; wallet refund requires review")
		return nil
	}
	if s.OrderLifecycle != nil {
		if _, e := s.OrderLifecycle.EnqueueStatusEmail(local.ID, constants.OrderStatusRefunded); e != nil {
			logger.Warnw("procurement_direct_refund_email_failed", "procurement_order_id", p.ID, "error", e)
			s.NotifyFailure(p, "direct refund credited; email queue failed")
		}
	}
	if s.DownstreamCallback != nil {
		s.DownstreamCallback.EnqueueCallback(local.ID)
		s.DownstreamCallback.EnqueueCallback(*local.ParentID)
	}
	return nil
}
