package gormstore

import (
	"errors"
	contract "github.com/dujiao-next/internal/modules/wallet/guestcash/contract"
	domain "github.com/dujiao-next/internal/modules/wallet/guestcash/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

// New binds the caller's handle. Mutations require an already-open transaction;
// this store never starts a nested transaction or uses a global connection.
type Store struct{ db *gorm.DB }

func New(db *gorm.DB) *Store { return &Store{db: db} }
func (s *Store) Insert(row *domain.Credit) (bool, error) {
	r := s.db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "payment_id"}}, DoNothing: true}).Create(row)
	return r.RowsAffected == 1, r.Error
}
func (s *Store) ByPayment(id uint) (*domain.Credit, error) {
	var row domain.Credit
	err := s.db.Where("payment_id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &row, err
}
func (s *Store) Pending(scope contract.Scope, orderIDs []uint, lock bool) ([]domain.Credit, error) {
	rows := []domain.Credit{}
	q := s.db.Where("tenant_id = ? AND guest_email = ? AND status = ? AND currency = ?", scope.TenantID, scope.Email, domain.Pending, "CNY")
	if lock {
		if len(orderIDs) == 0 {
			return rows, nil
		}
		q = q.Where("order_id IN ?", orderIDs).Clauses(clause.Locking{Strength: "UPDATE"})
	}
	err := q.Order("payment_id ASC").Limit(10001).Find(&rows).Error
	if err == nil && len(rows) > 10000 {
		return nil, contract.ErrConflict
	}
	return rows, err
}
func (s *Store) MarkClaimed(id, userID, transactionID uint, now time.Time) error {
	r := s.db.Model(&domain.Credit{}).Where("id = ? AND status = ? AND claimed_user_id = 0 AND wallet_transaction_id = 0 AND claimed_at IS NULL", id, domain.Pending).Updates(map[string]any{"status": domain.Claimed, "claimed_user_id": userID, "wallet_transaction_id": transactionID, "claimed_at": now, "updated_at": now})
	if r.Error != nil {
		return r.Error
	}
	if r.RowsAffected != 1 {
		return contract.ErrConflict
	}
	return nil
}

var _ contract.Repository = (*Store)(nil)
