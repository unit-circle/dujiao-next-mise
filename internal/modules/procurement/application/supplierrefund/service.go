package supplierrefund

import (
	"context"
	"errors"
	"strings"
	"time"

	procurementcontract "github.com/dujiao-next/internal/modules/procurement/contract"
	procurementdomain "github.com/dujiao-next/internal/modules/procurement/domain"
)

// Service exposes internal after-sale operations only. Authorization and human
// approval belong to the caller; no HTTP route accepts a supplier UUID or key.
type SupplierRefundService struct {
	repo        procurementcontract.Repository
	orders      procurementcontract.OrderRepository
	connections procurementcontract.ConnectionProvider
}

var _ procurementcontract.SupplierRefundUseCase = (*SupplierRefundService)(nil)

func New(repo procurementcontract.Repository, orders procurementcontract.OrderRepository, connections procurementcontract.ConnectionProvider) *SupplierRefundService {
	return &SupplierRefundService{repo: repo, orders: orders, connections: connections}
}

func (s *SupplierRefundService) binding(localID uint) (*procurementdomain.Order, *procurementdomain.LocalOrder, procurementcontract.SupplierRefundConnection, error) {
	if localID == 0 || s == nil || s.repo == nil || s.orders == nil || s.connections == nil {
		return nil, nil, nil, procurementcontract.ErrSupplierRefundUnsupported
	}
	local, err := s.orders.GetByID(localID)
	if err != nil {
		return nil, nil, nil, err
	}
	if local == nil {
		return nil, nil, nil, procurementcontract.ErrOrderNotFound
	}
	if local.ID != localID || len(local.Children) != 0 || len(local.Items) != 1 {
		return nil, nil, nil, procurementcontract.ErrSupplierRefundBinding
	}
	order, err := s.repo.GetByLocalOrderID(localID)
	if err != nil {
		return nil, nil, nil, err
	}
	if order == nil {
		return nil, nil, nil, procurementcontract.ErrSupplierRefundUnsupported
	}
	if order.LocalOrderID != localID || order.LocalOrderNo != local.OrderNo || order.ConnectionID == 0 || order.UpstreamOrderID == 0 || strings.TrimSpace(order.UpstreamOrderNo) == "" {
		return nil, nil, nil, procurementcontract.ErrSupplierRefundBinding
	}
	connection, err := s.connections.Open(order.ConnectionID)
	if err != nil {
		return nil, nil, nil, err
	}
	refund, ok := connection.(procurementcontract.SupplierRefundConnection)
	if !ok || refund == nil {
		return nil, nil, nil, procurementcontract.ErrSupplierRefundUnsupported
	}
	return order, local, refund, nil
}

func (s *SupplierRefundService) GetSupplierRefund(ctx context.Context, localID uint) (*procurementcontract.SupplierRefundStatus, error) {
	order, _, connection, err := s.binding(localID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	detail, err := connection.GetSupplierRefund(ctx, order.UpstreamOrderID)
	if err != nil {
		return nil, err
	}
	return s.record(order, detail)
}

func (s *SupplierRefundService) RequestSupplierRefund(ctx context.Context, localID uint, requestKey string) (*procurementcontract.SupplierRefundStatus, error) {
	if strings.TrimSpace(requestKey) == "" || len(requestKey) > 200 {
		return nil, procurementcontract.ErrSupplierRefundBinding
	}
	// Query first on EVERY call, especially after a lost response or restart.
	status, err := s.GetSupplierRefund(ctx, localID)
	if err != nil {
		return nil, err
	}
	order, local, connection, err := s.binding(localID)
	if err != nil {
		return nil, err
	}
	if order.SupplierRefundAttemptedAt != nil {
		if order.SupplierRefundRequestKey != requestKey {
			return nil, procurementcontract.ErrSupplierRefundBinding
		}
		return status, nil
	}
	if status.Confirmed || status.State == "REQUESTED" || status.State == "APPROVED" {
		return status, nil
	}
	if !status.Eligible || local.Status != "delivered" || !local.RefundedAmount.Decimal.IsZero() {
		return status, procurementcontract.ErrSupplierRefundNotAllowed
	}
	repo, ok := s.repo.(procurementcontract.SupplierRefundRepository)
	if !ok {
		return nil, procurementcontract.ErrSupplierRefundUnsupported
	}
	claimed, err := repo.ClaimSupplierRefund(order, requestKey, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if !claimed {
		return s.GetSupplierRefund(ctx, localID)
	}
	// No retry is permitted after this durable point. Even a crash immediately
	// before POST must reconcile instead of creating another financial mutation.
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	detail, err := connection.RequestSupplierRefund(ctx, order.UpstreamOrderID, requestKey)
	if err != nil {
		status.Attempted, status.Uncertain, status.Eligible = true, true, false
		return status, procurementcontract.ErrSupplierRefundUncertain
	}
	result, err := s.record(order, detail)
	if err != nil {
		return nil, procurementcontract.ErrSupplierRefundUncertain
	}
	return result, nil
}

func (s *SupplierRefundService) record(order *procurementdomain.Order, detail *procurementcontract.SupplierRefundOrder) (*procurementcontract.SupplierRefundStatus, error) {
	if detail == nil || detail.OrderID != order.UpstreamOrderID || detail.OrderNo != order.UpstreamOrderNo {
		return nil, procurementcontract.ErrSupplierRefundBinding
	}
	switch detail.State {
	case "NONE", "REQUESTED", "APPROVED", "DECLINED":
	default:
		return nil, errors.New("invalid supplier refund state")
	}
	switch detail.OrderStatus {
	case "PENDING", "WAITING", "DELIVERED", "RELEASED", "REFUNDED":
	default:
		return nil, errors.New("invalid supplier order status")
	}
	repo, ok := s.repo.(procurementcontract.SupplierRefundRepository)
	if !ok {
		return nil, procurementcontract.ErrSupplierRefundUnsupported
	}
	now := time.Now().UTC()
	if err := repo.SaveSupplierRefund(order.ID, detail, now); err != nil {
		return nil, err
	}
	// Re-read after the monotonic write: late GETs cannot erase a settled result.
	saved, err := s.repo.GetByID(order.ID)
	if err != nil {
		return nil, err
	}
	if saved == nil || saved.ConnectionID != order.ConnectionID || saved.LocalOrderID != order.LocalOrderID || saved.UpstreamOrderID != detail.OrderID || saved.UpstreamOrderNo != detail.OrderNo {
		return nil, procurementcontract.ErrSupplierRefundBinding
	}
	r := &procurementcontract.SupplierRefundStatus{Supported: true, State: saved.SupplierRefundState,
		OrderStatus: saved.SupplierRefundOrderStatus, RefundUntil: saved.SupplierRefundUntil, RefundClosedAt: saved.SupplierRefundClosedAt,
		Confirmed: saved.SupplierRefundOrderStatus == "REFUNDED", Attempted: saved.SupplierRefundAttemptedAt != nil,
		AdminReferences: &procurementcontract.SupplierRefundReferences{ProcurementOrderID: order.ID, ConnectionID: order.ConnectionID, UpstreamOrderNo: order.UpstreamOrderNo}}
	r.Uncertain = r.Attempted && r.State == "NONE" && !r.Confirmed
	r.Eligible = !r.Attempted && detail.External && detail.FulfillmentMode == "REDEEM_CODE" && r.OrderStatus == "DELIVERED" && r.State == "NONE" && r.RefundClosedAt == nil && r.RefundUntil != nil && now.Before(*r.RefundUntil)
	return r, nil
}
