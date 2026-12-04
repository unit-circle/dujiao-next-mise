package gormstore

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	"time"
)

func (s *Store) Capacity(lock bool) (*domain.Capacity, error) {
	return first[domain.Capacity](locked(s.db.Where("id = ?", 1), lock))
}
func (s *Store) SaveCapacity(v *domain.Capacity) error { return s.db.Save(v).Error }
func (s *Store) Allocation(ref string, lock bool) (*domain.Allocation, error) {
	return first[domain.Allocation](locked(s.db.Where("reference = ?", ref), lock))
}
func (s *Store) SaveAllocation(v *domain.Allocation) error { return s.db.Save(v).Error }
func (s *Store) AllocationTotals() (held, committed int, err error) {
	var rows []struct {
		State string
		Uses  int
	}
	err = s.db.Model(&domain.Allocation{}).Select("state, SUM(uses - returned_uses) AS uses").Where("state IN ?", []string{"held", "committed"}).Group("state").Scan(&rows).Error
	for _, row := range rows {
		if row.State == "held" {
			held = row.Uses
		} else {
			committed = row.Uses
		}
	}
	return
}
func (s *Store) AllGrants() ([]domain.Grant, error) {
	var rows []domain.Grant
	err := s.db.Find(&rows).Error
	return rows, err
}
func (s *Store) AllCards() ([]domain.Card, error) {
	var rows []domain.Card
	err := s.db.Find(&rows).Error
	return rows, err
}
func (s *Store) AllDeliveries() ([]domain.Delivery, error) {
	var rows []domain.Delivery
	err := s.db.Find(&rows).Error
	return rows, err
}
func (s *Store) GrantsByOrder(id uint, lock bool) ([]domain.Grant, error) {
	var rows []domain.Grant
	err := locked(s.db.Where("order_id = ?", id), lock).Order("id ASC").Find(&rows).Error
	return rows, err
}
func (s *Store) Card(id uint, lock bool) (*domain.Card, error) {
	return first[domain.Card](locked(s.db.Where("id = ?", id), lock))
}
func (s *Store) RefundReservation(key string, lock bool) (*domain.RefundReservation, error) {
	return first[domain.RefundReservation](locked(s.db.Where("request_key = ?", key), lock))
}
func (s *Store) RefundReservations(orderID uint) ([]domain.RefundReservation, error) {
	var rows []domain.RefundReservation
	err := s.db.Where("order_id = ?", orderID).Order("id ASC").Find(&rows).Error
	return rows, err
}
func (s *Store) SaveRefundReservation(v *domain.RefundReservation) error { return s.db.Save(v).Error }
func (s *Store) RefundParts(id uint) ([]domain.RefundPart, error) {
	var rows []domain.RefundPart
	err := s.db.Where("reservation_id = ?", id).Order("id ASC").Find(&rows).Error
	return rows, err
}
func (s *Store) CreateRefundPart(v *domain.RefundPart) error { return s.db.Create(v).Error }

func (s *Store) HasUnsettledOrder(id uint) (bool, error) {
	var n int64
	err := s.db.Model(&domain.Lease{}).Where("grant_id IN (?)", s.db.Model(&domain.Grant{}).Select("id").Where("order_id = ?", id)).Where("accounting_state = ? OR pending_action <> ? OR (accounting_state = ? AND sms_code = ?)", "reserved", "", "charged", "").Count(&n).Error
	return n > 0, err
}

var _ contract.Store = (*Store)(nil)

// HoldAllocation operates on an already-open transaction. The shared lock covers
// all products and admin-issued codes; no network access is performed here.
func (s *Store) HoldAllocation(v *domain.Allocation, now time.Time) error {
	if err := s.LockUser(0); err != nil {
		return err
	}
	p, err := s.Capacity(true)
	if err != nil {
		return err
	}
	if p == nil || !p.Initialized || p.Error != "" || p.SyncedAt == nil || now.Sub(*p.SyncedAt) > 45*time.Second || p.SyncedAt.After(now.Add(time.Second)) {
		return contract.ErrCapacityUnavailable
	}
	cfg, err := s.Settings()
	if err != nil {
		return err
	}
	if cfg == nil || !cfg.Enabled || cfg.APIKeyEncrypted == "" {
		return contract.ErrDisabled
	}
	digest := sha256.Sum256([]byte(cfg.APIKeyEncrypted))
	if hex.EncodeToString(digest[:]) != p.KeyFingerprint {
		return contract.ErrCapacityUnavailable
	}
	h, c, err := s.AllocationTotals()
	if err != nil {
		return err
	}
	if v.Uses < 1 || v.Uses > p.LimitUses-h-c {
		return contract.ErrCapacity
	}
	return s.SaveAllocation(v)
}

func (s *Store) ReserveOrder(in contract.CapacityOrder) error {
	if in.OrderID == 0 || in.UserID == 0 {
		return contract.ErrInvalid
	}
	if err := s.LockUser(0); err != nil {
		return err
	}
	ref := fmt.Sprintf("order:%d", in.OrderID)
	v, err := s.Allocation(ref, true)
	if err != nil {
		return err
	}
	uses := 0
	for _, item := range in.Items {
		if item.Uses == 0 && item.Mode == "" {
			continue
		}
		if item.Quantity < 1 || item.Quantity > 1000 || item.Uses < 1 || item.Uses > 1000000 || (item.Mode != "direct" && item.Mode != "card") {
			return contract.ErrInvalid
		}
		if v == nil {
			offer, err := s.Offer(item.ProductID, item.SKUID)
			if err != nil {
				return err
			}
			if offer == nil || !offer.Enabled || offer.Uses != item.Uses || offer.Mode != item.Mode {
				return contract.ErrDisabled
			}
		}
		uses += item.Quantity * item.Uses
		if uses > 100000000 {
			return contract.ErrInvalid
		}
	}
	if uses == 0 {
		return nil
	}
	if v != nil && v.Uses > 0 && (v.Uses != uses || v.UserID != in.UserID) {
		return contract.ErrConflict
	}
	if v != nil && v.ReturnedUses != 0 {
		return contract.ErrRefundBlocked
	}
	if v != nil && v.State != "released" {
		if v.Uses != uses || v.UserID != in.UserID {
			return contract.ErrConflict
		}
		return nil
	}
	now := time.Now()
	if v == nil {
		v = &domain.Allocation{Reference: ref, OrderID: in.OrderID, UserID: in.UserID, Uses: uses, CreatedAt: now}
	}
	if v.ReturnedUses != 0 {
		return contract.ErrRefundBlocked
	}
	v.Uses, v.UserID, v.State, v.ExpiresAt, v.UpdatedAt = uses, in.UserID, "held", in.ExpiresAt, now
	return s.HoldAllocation(v, now)
}

func (s *Store) ReleaseOrder(id uint) error {
	if err := s.LockUser(0); err != nil {
		return err
	}
	v, err := s.Allocation(fmt.Sprintf("order:%d", id), true)
	if err != nil {
		return err
	}
	if v == nil {
		return s.SaveAllocation(&domain.Allocation{Reference: fmt.Sprintf("order:%d", id), OrderID: id, State: "released", CreatedAt: time.Now(), UpdatedAt: time.Now()})
	}
	if v.State == "held" {
		v.State, v.UpdatedAt = "released", time.Now()
		return s.SaveAllocation(v)
	}
	return nil
}

func (s *Store) CommitOrder(id uint) error {
	if err := s.LockUser(0); err != nil {
		return err
	}
	v, err := s.Allocation(fmt.Sprintf("order:%d", id), true)
	if err != nil {
		return err
	}
	if v == nil || v.State == "released" {
		return contract.ErrCapacityUnavailable
	}
	if v.ReturnedUses != 0 {
		return contract.ErrRefundBlocked
	}
	if v.State == "committed" {
		return nil
	}
	v.State, v.UpdatedAt = "committed", time.Now()
	return s.SaveAllocation(v)
}
