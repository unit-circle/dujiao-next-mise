package gormstore

import (
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
	"gorm.io/gorm"
	"time"
)

func NewWithWallet(db *gorm.DB, factory func(*gorm.DB) wallet.Repository) *Store {
	return &Store{db: db, walletFactory: factory}
}
func (s *Store) Wallets() wallet.Repository {
	if s.walletFactory == nil {
		return nil
	}
	return s.walletFactory(s.db)
}
func (s *Store) WithinNumberTransaction(fn func(contract.NumberStore) error) error {
	return s.db.Transaction(func(tx *gorm.DB) error { return fn(NewWithWallet(tx, s.walletFactory)) })
}
func (s *Store) CreateNumberQuote(v *domain.NumberQuote) error { return s.db.Create(v).Error }
func (s *Store) NumberQuote(id string, user uint) (*domain.NumberQuote, error) {
	return first[domain.NumberQuote](s.db.Where("id = ? AND user_id = ?", id, user))
}
func (s *Store) NumberOrder(id string, user uint, lock bool) (*domain.NumberOrder, error) {
	q := s.db.Where("id = ?", id)
	if user != 0 {
		q = q.Where("user_id = ?", user)
	}
	return first[domain.NumberOrder](locked(q, lock))
}
func (s *Store) NumberOrderByQuote(id string, user uint) (*domain.NumberOrder, error) {
	return first[domain.NumberOrder](s.db.Where("quote_id = ? AND user_id = ?", id, user))
}
func (s *Store) SaveNumberOrder(v *domain.NumberOrder) error { return s.db.Save(v).Error }
func (s *Store) NumberOrders(user uint, page, size int) ([]domain.NumberOrder, int64, error) {
	q := s.db.Model(&domain.NumberOrder{})
	if user != 0 {
		q = q.Where("user_id = ?", user)
	}
	var n int64
	if err := q.Count(&n).Error; err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	v := []domain.NumberOrder{}
	err := q.Order("created_at DESC, id DESC").Offset((page - 1) * size).Limit(size).Find(&v).Error
	return v, n, err
}
func (s *Store) DueNumberOrders(now time.Time, n int) ([]domain.NumberOrder, error) {
	v := []domain.NumberOrder{}
	err := s.db.Where("(status NOT IN ? OR (status = ? AND payment_method IN ? AND payment_synced = ?)) AND next_poll_at <= ? AND busy_until <= ?", []string{"received", "refunded", "manual_review", "cancelled"}, "received", []string{"alipay", "wechat"}, false, now, now).Order("next_poll_at ASC").Limit(n).Find(&v).Error
	return v, err
}
func (s *Store) HasUnsettledNumberOrders(user uint) (bool, error) {
	q := s.db.Model(&domain.NumberOrder{}).Where("status NOT IN ?", []string{"received", "refunded", "cancelled"})
	if user != 0 {
		q = q.Where("user_id = ?", user)
	}
	var n int64
	err := q.Count(&n).Error
	return n > 0, err
}
