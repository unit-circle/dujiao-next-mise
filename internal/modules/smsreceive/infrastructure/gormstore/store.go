package gormstore

import (
	"errors"
	"time"

	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Store struct {
	db            *gorm.DB
	walletFactory func(*gorm.DB) wallet.Repository
}

var _ contract.Store = (*Store)(nil)

func New(db *gorm.DB) *Store { return &Store{db: db} }
func (s *Store) WithinTransaction(fn func(contract.Store) error) error {
	return s.db.Transaction(func(tx *gorm.DB) error { return fn(NewWithWallet(tx, s.walletFactory)) })
}
func locked(q *gorm.DB, lock bool) *gorm.DB {
	if lock {
		return q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	return q
}
func first[T any](q *gorm.DB) (*T, error) {
	var v T
	err := q.First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &v, err
}
func (s *Store) Settings() (*domain.Settings, error) {
	return first[domain.Settings](s.db.Where("id = ?", 1))
}
func (s *Store) SaveSettings(v *domain.Settings) error { return s.db.Save(v).Error }
func (s *Store) Offer(productID, skuID uint) (*domain.Offer, error) {
	return first[domain.Offer](s.db.Where("product_id = ? AND sku_id = ?", productID, skuID))
}
func (s *Store) SaveOffer(v *domain.Offer) error { return s.db.Save(v).Error }
func (s *Store) Offers() ([]domain.Offer, error) {
	var v []domain.Offer
	err := s.db.Order("id DESC").Find(&v).Error
	return v, err
}
func (s *Store) LockUser(userID uint) error {
	if err := s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&domain.Account{UserID: userID, CreatedAt: time.Now()}).Error; err != nil {
		return err
	}
	_, err := first[domain.Account](locked(s.db.Where("user_id = ?", userID), true))
	return err
}
func (s *Store) Grants(userID uint, lock bool) ([]domain.Grant, error) {
	var v []domain.Grant
	err := locked(s.db.Where("user_id = ?", userID), lock).Order("id ASC").Find(&v).Error
	return v, err
}
func (s *Store) Grant(id uint, lock bool) (*domain.Grant, error) {
	return first[domain.Grant](locked(s.db.Where("id = ?", id), lock))
}
func (s *Store) GrantBySource(source string, lock bool) (*domain.Grant, error) {
	return first[domain.Grant](locked(s.db.Where("source = ?", source), lock))
}
func (s *Store) CreateGrant(v *domain.Grant) error { return s.db.Create(v).Error }
func (s *Store) SaveGrant(v *domain.Grant) error   { return s.db.Save(v).Error }
func (s *Store) Delivery(orderID uint, lock bool) (*domain.Delivery, error) {
	return first[domain.Delivery](locked(s.db.Where("order_id = ?", orderID), lock))
}
func (s *Store) CreateDelivery(v *domain.Delivery) error { return s.db.Create(v).Error }
func (s *Store) SaveDelivery(v *domain.Delivery) error   { return s.db.Save(v).Error }
func (s *Store) CardByHash(hash string, lock bool) (*domain.Card, error) {
	return first[domain.Card](locked(s.db.Where("code_hash = ?", hash), lock))
}
func (s *Store) CardsByOrder(orderID uint, lock bool) ([]domain.Card, error) {
	var v []domain.Card
	err := locked(s.db.Where("order_id = ?", orderID), lock).Order("id ASC").Find(&v).Error
	return v, err
}
func (s *Store) CreateCard(v *domain.Card) error { return s.db.Create(v).Error }
func (s *Store) SaveCard(v *domain.Card) error   { return s.db.Save(v).Error }
func page(f contract.ListFilter) (int, int) {
	p, n := f.Page, f.PageSize
	if p < 1 {
		p = 1
	}
	if n < 1 || n > 100 {
		n = 50
	}
	return (p - 1) * n, n
}
func (s *Store) ListCards(f contract.ListFilter) ([]domain.Card, int64, error) {
	q := s.db.Model(&domain.Card{})
	if f.Status != "" {
		q = q.Where("status = ?", f.Status)
	}
	if f.UserID != 0 {
		q = q.Where("redeemed_user_id = ?", f.UserID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	off, n := page(f)
	var v []domain.Card
	err := q.Order("id DESC").Offset(off).Limit(n).Find(&v).Error
	return v, total, err
}
func (s *Store) Lease(id string, userID uint, lock bool) (*domain.Lease, error) {
	q := s.db.Where("id = ?", id)
	if userID != 0 {
		q = q.Where("user_id = ?", userID)
	}
	return first[domain.Lease](locked(q, lock))
}
func (s *Store) LeaseByRequest(key string) (*domain.Lease, error) {
	return first[domain.Lease](s.db.Where("request_key = ?", key))
}
func (s *Store) CreateLease(v *domain.Lease) error { return s.db.Create(v).Error }
func (s *Store) SaveLease(v *domain.Lease) error   { return s.db.Save(v).Error }
func (s *Store) ListLeases(f contract.ListFilter) ([]domain.Lease, int64, error) {
	q := s.db.Model(&domain.Lease{})
	if f.UserID != 0 {
		q = q.Where("user_id = ?", f.UserID)
	}
	if f.Status != "" {
		q = q.Where("status = ?", f.Status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	off, n := page(f)
	var v []domain.Lease
	err := q.Order("created_at DESC").Offset(off).Limit(n).Find(&v).Error
	return v, total, err
}
func (s *Store) HasUnsettledLeases() (bool, error) {
	var n int64
	err := s.db.Model(&domain.Lease{}).Where("accounting_state = ? OR pending_action <> ? OR (accounting_state = ? AND sms_code = ?)", "reserved", "", "charged", "").Count(&n).Error
	return n > 0, err
}
func (s *Store) HasUnsettledGrant(id uint) (bool, error) {
	var n int64
	operations := s.db.Model(&domain.Operation{}).Select("lease_id").Where("state <> ?", "done")
	err := s.db.Model(&domain.Lease{}).Where("grant_id = ?", id).
		Where("accounting_state NOT IN ? OR pending_action <> ? OR (accounting_state = ? AND sms_code = ?) OR id IN (?)", []string{"charged", "released"}, "", "charged", "", operations).Count(&n).Error
	return n > 0, err
}
func (s *Store) DueLeases(now time.Time, limit int) ([]domain.Lease, error) {
	var rows []domain.Lease
	err := s.db.Where("accounting_state <> ? AND (accounting_state <> ? OR pending_action <> ? OR sms_code = ?) AND next_refresh_at <= ? AND (refresh_lock_until IS NULL OR refresh_lock_until <= ?)", "released", "charged", "", "", now, now).Order("next_refresh_at ASC, created_at ASC").Limit(limit).Find(&rows).Error
	return rows, err
}
func (s *Store) Operation(id string, lock bool) (*domain.Operation, error) {
	return first[domain.Operation](locked(s.db.Where("id = ?", id), lock))
}
func (s *Store) OperationByRequest(key string) (*domain.Operation, error) {
	return first[domain.Operation](s.db.Where("request_key = ?", key))
}
func (s *Store) CreateOperation(v *domain.Operation) error { return s.db.Create(v).Error }
func (s *Store) SaveOperation(v *domain.Operation) error   { return s.db.Save(v).Error }
func (s *Store) CreateLog(v *domain.Log) error             { return s.db.Create(v).Error }
func (s *Store) ListLogs(f contract.ListFilter) ([]domain.Log, int64, error) {
	q := s.db.Model(&domain.Log{})
	if f.UserID != 0 {
		q = q.Where("user_id = ?", f.UserID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	off, n := page(f)
	var v []domain.Log
	err := q.Order("id DESC").Offset(off).Limit(n).Find(&v).Error
	return v, total, err
}
