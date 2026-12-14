package gormstore

import (
	"errors"
	"time"

	orderdomain "github.com/dujiao-next/internal/modules/order/domain"

	procurementcontract "github.com/dujiao-next/internal/modules/procurement/contract"
	procurementdomain "github.com/dujiao-next/internal/modules/procurement/domain"
	"github.com/dujiao-next/internal/modules/procurement/infrastructure/orderreader"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Store struct {
	db *gorm.DB
}

var _ procurementcontract.Repository = (*Store)(nil)

func New(db *gorm.DB) *Store { return &Store{db: db} }

func (s *Store) GetByID(id uint) (*procurementdomain.Order, error) {
	var order procurementdomain.Order
	if err := preloadProcurement(s.active()).First(&order, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if err := s.attachLocalOrder(&order); err != nil {
		return nil, err
	}
	return &order, nil
}

func (s *Store) GetByLocalOrderID(localOrderID uint) (*procurementdomain.Order, error) {
	return s.first("local_order_id = ?", localOrderID)
}

func (s *Store) GetByLocalOrderNo(localOrderNo string) (*procurementdomain.Order, error) {
	return s.first("local_order_no = ?", localOrderNo)
}

func (s *Store) first(query string, argument any) (*procurementdomain.Order, error) {
	var order procurementdomain.Order
	if err := preloadProcurement(s.active().Where(query, argument)).First(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if err := s.attachLocalOrder(&order); err != nil {
		return nil, err
	}
	return &order, nil
}

func (s *Store) Create(order *procurementdomain.Order) error {
	return s.db.Omit(clause.Associations).Create(order).Error
}

func (s *Store) ClaimSupplierRefund(order *procurementdomain.Order, requestKey string, now time.Time) (bool, error) {
	result := s.db.Model(&procurementdomain.Order{}).
		Where("id = ? AND connection_id = ? AND upstream_order_id = ? AND upstream_order_no = ? AND local_order_id = ?", order.ID, order.ConnectionID, order.UpstreamOrderID, order.UpstreamOrderNo, order.LocalOrderID).
		Where("deleted_at IS NULL AND supplier_refund_attempted_at IS NULL AND supplier_refund_order_status = ? AND supplier_refund_state = ?", "DELIVERED", "NONE").
		Where("supplier_refund_closed_at IS NULL AND supplier_refund_until > ?", now).
		Updates(map[string]interface{}{"supplier_refund_request_key": requestKey, "supplier_refund_attempted_at": now})
	return result.RowsAffected == 1, result.Error
}

func (s *Store) SaveSupplierRefund(id uint, detail *procurementcontract.SupplierRefundOrder, now time.Time) error {
	// A slow earlier response must never downgrade a confirmed or rejected refund.
	query := s.db.Model(&procurementdomain.Order{}).Where("id = ? AND deleted_at IS NULL", id).
		Where("upstream_order_id = ? AND upstream_order_no = ?", detail.OrderID, detail.OrderNo).
		Where("supplier_refund_order_status <> ? OR ? = ?", "REFUNDED", detail.OrderStatus, "REFUNDED")
	if detail.State == "NONE" {
		query = query.Where("supplier_refund_state IN ?", []string{"", "NONE"})
	}
	if detail.State == "REQUESTED" {
		query = query.Where("supplier_refund_state NOT IN ?", []string{"APPROVED", "DECLINED"})
	}
	return query.Updates(map[string]interface{}{"supplier_refund_state": detail.State,
		"supplier_refund_order_status": detail.OrderStatus, "supplier_refund_until": detail.RefundUntil,
		"supplier_refund_closed_at": detail.RefundClosedAt, "supplier_refund_checked_at": now}).Error
}

func (s *Store) UpdateStatus(id uint, fromStatus, toStatus string, updates map[string]interface{}) (bool, error) {
	if updates == nil {
		updates = map[string]interface{}{}
	}
	updates["status"] = toStatus
	query := s.db.Model(&procurementdomain.Order{}).Where("id = ? AND deleted_at IS NULL AND status = ?", id, fromStatus)
	if fromStatus == "accepted" && fromStatus != toStatus {
		// EndDirectClosure owns this transition once a verified release is recorded.
		query = query.Where("NOT EXISTS (SELECT 1 FROM orders WHERE orders.id = procurement_orders.local_order_id AND orders.direct_closure_status <> '')")
	}
	result := query.Updates(updates)
	return result.RowsAffected == 1, result.Error
}

func (s *Store) List(filter procurementcontract.ListFilter) ([]procurementdomain.Order, int64, error) {
	query := applyFilter(s.active().Model(&procurementdomain.Order{}), filter)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	query = preloadProcurement(query.Order("created_at DESC, id DESC"))
	if filter.Page > 0 && filter.PageSize > 0 {
		query = query.Offset((filter.Page - 1) * filter.PageSize).Limit(filter.PageSize)
	}
	var orders []procurementdomain.Order
	if err := query.Find(&orders).Error; err != nil {
		return nil, 0, err
	}
	if err := s.attachLocalOrders(orders); err != nil {
		return nil, 0, err
	}
	return orders, total, nil
}

func (s *Store) StatsByStatus(filter procurementcontract.ListFilter) (map[string]int64, error) {
	filter.Status = ""
	type row struct {
		Status string
		Count  int64
	}
	var rows []row
	query := applyFilter(s.active().Model(&procurementdomain.Order{}), filter)
	if err := query.Select("status, COUNT(*) as count").Group("status").Scan(&rows).Error; err != nil {
		return nil, err
	}
	result := make(map[string]int64, len(rows))
	for _, item := range rows {
		result[item.Status] = item.Count
	}
	return result, nil
}

func (s *Store) ListByConnectionAndTimeRange(connectionID uint, start, end time.Time) ([]procurementdomain.Order, error) {
	var orders []procurementdomain.Order
	query := preloadProcurement(s.active().Where(
		"connection_id = ? AND created_at >= ? AND created_at <= ?",
		connectionID, start, end,
	))
	if err := query.Find(&orders).Error; err != nil {
		return nil, err
	}
	if err := s.attachLocalOrders(orders); err != nil {
		return nil, err
	}
	return orders, nil
}

func (s *Store) active() *gorm.DB {
	return s.db.Where("procurement_orders.deleted_at IS NULL")
}

func preloadProcurement(query *gorm.DB) *gorm.DB {
	return query.Preload("Connection", "deleted_at IS NULL")
}

func applyFilter(query *gorm.DB, filter procurementcontract.ListFilter) *gorm.DB {
	if filter.ConnectionID > 0 {
		query = query.Where("connection_id = ?", filter.ConnectionID)
	}
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.LocalOrderNo != "" {
		// 子单为采购绑定单位。按主单号查出所有子单，不用前缀推断归属。
		query = query.Where("(local_order_no = ? OR local_order_id IN ("+
			"SELECT child.id FROM orders child JOIN orders parent ON parent.id = child.parent_id "+
			"WHERE child.deleted_at IS NULL AND parent.deleted_at IS NULL AND parent.parent_id IS NULL AND parent.order_no = ?))",
			filter.LocalOrderNo, filter.LocalOrderNo)
	}
	if filter.UpstreamOrderNo != "" {
		query = query.Where("upstream_order_no = ?", filter.UpstreamOrderNo)
	}
	if filter.CreatedFrom != nil {
		query = query.Where("created_at >= ?", *filter.CreatedFrom)
	}
	if filter.CreatedTo != nil {
		query = query.Where("created_at <= ?", *filter.CreatedTo)
	}
	return query
}

func (s *Store) attachLocalOrder(order *procurementdomain.Order) error {
	if order == nil || order.LocalOrderID == 0 {
		return nil
	}
	var local orderdomain.Order
	if err := s.db.
		Where("orders.deleted_at IS NULL").
		Preload("Items", "deleted_at IS NULL").
		First(&local, order.LocalOrderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	snapshot := orderreader.MapOrder(local)
	order.LocalOrder = &snapshot
	return nil
}

func (s *Store) attachLocalOrders(orders []procurementdomain.Order) error {
	if len(orders) == 0 {
		return nil
	}
	ids := make([]uint, 0, len(orders))
	for i := range orders {
		if orders[i].LocalOrderID > 0 {
			ids = append(ids, orders[i].LocalOrderID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var locals []orderdomain.Order
	if err := s.db.
		Where("orders.deleted_at IS NULL AND id IN ?", ids).
		Preload("Items", "deleted_at IS NULL").
		Find(&locals).Error; err != nil {
		return err
	}
	byID := make(map[uint]procurementdomain.LocalOrder, len(locals))
	for i := range locals {
		byID[locals[i].ID] = orderreader.MapOrder(locals[i])
	}
	for i := range orders {
		if snapshot, ok := byID[orders[i].LocalOrderID]; ok {
			snapshot := snapshot
			orders[i].LocalOrder = &snapshot
		}
	}
	return nil
}
