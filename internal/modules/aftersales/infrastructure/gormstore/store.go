package gormstore

import (
	"errors"
	"github.com/dujiao-next/internal/modules/aftersales/contract"
	"github.com/dujiao-next/internal/modules/aftersales/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

type CashFactory func(*gorm.DB) contract.CashLedger
type Store struct {
	db   *gorm.DB
	cash CashFactory
}

func New(db *gorm.DB, cash CashFactory) *Store { return &Store{db: db, cash: cash} }
func (s *Store) WithinTransaction(fn func(contract.Store) error) error {
	return s.db.Transaction(func(tx *gorm.DB) error { return fn(New(tx, s.cash)) })
}
func one(q *gorm.DB) (*domain.Request, error) {
	var r domain.Request
	e := q.First(&r).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &r, e
}
func (s *Store) Get(id uint, lock bool) (*domain.Request, error) {
	q := s.db.Where("id = ?", id)
	if lock {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	return one(q)
}
func (s *Store) ByKey(key string) (*domain.Request, error) {
	return one(s.db.Where("request_key = ?", key))
}
func (s *Store) Latest(id uint) (*domain.Request, error) {
	return one(s.db.Where("order_id = ?", id).Order("id DESC"))
}
func (s *Store) Create(r *domain.Request) error   { return s.db.Create(r).Error }
func (s *Store) SaveCase(r *domain.Request) error { return s.db.Save(r).Error }
func (s *Store) Audit(r *domain.Audit) error      { return s.db.Create(r).Error }
func (s *Store) List(f contract.Filter) ([]domain.Request, int64, error) {
	q := s.db.Model(&domain.Request{})
	if f.OrderNo != "" {
		term := "%" + f.OrderNo + "%"
		q = q.Where("(order_no LIKE ? OR parent_order_no LIKE ? OR provider_order_id LIKE ?)", term, term, term)
	}
	if f.Status != "" {
		q = q.Where("status = ?", f.Status)
	}
	if f.UserID > 0 {
		q = q.Where("user_id = ?", f.UserID)
	}
	var n int64
	if e := q.Count(&n).Error; e != nil {
		return nil, 0, e
	}
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 || f.PageSize > 100 {
		f.PageSize = 20
	}
	var rows []domain.Request
	e := q.Order("id DESC").Offset((f.Page - 1) * f.PageSize).Limit(f.PageSize).Find(&rows).Error
	return rows, n, e
}
func (s *Store) Pending(now time.Time, n int) ([]domain.Request, error) {
	var rows []domain.Request
	e := s.db.Where("status IN ? AND next_attempt_at <= ? AND (locked_until IS NULL OR locked_until < ?)", []string{"preparing", "releasing", "approved", "upstream_pending", "settling"}, now, now).Order("next_attempt_at ASC,id ASC").Limit(n).Find(&rows).Error
	return rows, e
}
func (s *Store) Claim(id uint, token string, now, until time.Time) (bool, error) {
	r := s.db.Model(&domain.Request{}).Where("id = ? AND (locked_until IS NULL OR locked_until < ?)", id, now).Updates(map[string]any{"lock_token": token, "locked_until": until})
	return r.RowsAffected == 1, r.Error
}
func (s *Store) Release(id uint, token string, next time.Time) error {
	return s.db.Model(&domain.Request{}).Where("id = ? AND lock_token = ?", id, token).Updates(map[string]any{"lock_token": "", "locked_until": nil, "next_attempt_at": next}).Error
}
func (s *Store) Cash() contract.CashLedger {
	if s.cash == nil {
		return nil
	}
	return s.cash(s.db)
}
