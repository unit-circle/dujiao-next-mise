package gormstore

import (
	"errors"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	walletstore "github.com/dujiao-next/internal/modules/wallet/infrastructure/gormstore"
	contract "github.com/dujiao-next/internal/modules/wallet/withdrawal/contract"
	domain "github.com/dujiao-next/internal/modules/wallet/withdrawal/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

// FundingReader must use the supplied transaction. The bootstrap composes the
// order-owned read adapter; no application opens a second database connection.
type FundingReader func(*gorm.DB, uint) (map[uint]contract.FundingOrder, error)
type Store struct {
	db      *gorm.DB
	funding FundingReader
}

func New(db *gorm.DB, funding FundingReader) *Store { return &Store{db: db, funding: funding} }

type transaction struct{ store *Store }

func (t transaction) Wallets() walletcontract.Repository { return walletstore.New(t.store.db) }
func (t transaction) Withdrawals() contract.Repository   { return t.store }
func (s *Store) WithinWithdrawal(fn func(contract.Transaction) error) error {
	return s.db.Transaction(func(tx *gorm.DB) error { return fn(transaction{New(tx, s.funding)}) })
}
func (s *Store) find(db *gorm.DB, id uint) (*domain.Withdrawal, error) {
	var row domain.Withdrawal
	err := db.Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &row, err
}
func (s *Store) Find(id uint) (*domain.Withdrawal, error) { return s.find(s.db, id) }
func (s *Store) FindForUpdate(id uint) (*domain.Withdrawal, error) {
	return s.find(s.db.Clauses(clause.Locking{Strength: "UPDATE"}), id)
}
func (s *Store) FindRequest(uid uint, key string) (*domain.Withdrawal, error) {
	var row domain.Withdrawal
	err := s.db.Where("user_id = ? AND request_id = ?", uid, key).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &row, err
}
func (s *Store) List(uid uint, page, size int) ([]domain.Withdrawal, int64, error) {
	rows := []domain.Withdrawal{}
	var total int64
	q := s.db.Model(&domain.Withdrawal{})
	if uid > 0 {
		q = q.Where("user_id = ?", uid)
	}
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	err := q.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&rows).Error
	return rows, total, err
}
func (s *Store) Create(row *domain.Withdrawal) error { return s.db.Create(row).Error }
func (s *Store) Save(row *domain.Withdrawal) error   { return s.db.Save(row).Error }
func (s *Store) StateForUpdate(uid uint) (*domain.UserState, error) {
	row := domain.UserState{UserID: uid, AlertArmed: true, UpdatedAt: time.Now()}
	if err := s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return nil, err
	}
	err := s.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_id = ?", uid).First(&row).Error
	return &row, err
}
func (s *Store) State(uid uint) (*domain.UserState, error) {
	var row domain.UserState
	err := s.db.Where("user_id = ?", uid).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &domain.UserState{UserID: uid, AlertArmed: true}, nil
	}
	return &row, err
}
func (s *Store) SaveState(row *domain.UserState) error { return s.db.Save(row).Error }
func (s *Store) AlertUsers(after uint, limit int) ([]uint, error) {
	var ids []uint
	err := s.db.Model(&domain.UserState{}).Where("alert_enabled = ? AND user_id > ?", true, after).Order("user_id").Limit(limit).Pluck("user_id", &ids).Error
	return ids, err
}
func (s *Store) CreateReceipt(row *domain.Receipt) error { return s.db.Create(row).Error }
func (s *Store) Receipt(id uint) (*domain.Receipt, error) {
	var row domain.Receipt
	err := s.db.Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &row, err
}
func (s *Store) CountReceipts(uid uint, since time.Time) (int64, error) {
	var count int64
	err := s.db.Model(&domain.Receipt{}).Where("user_id = ? AND created_at >= ?", uid, since).Count(&count).Error
	return count, err
}
func (s *Store) CountOpen(uid uint) (int64, error) {
	var count int64
	err := s.db.Model(&domain.Withdrawal{}).Where("user_id = ? AND status IN ?", uid, []string{domain.AwaitingEmail, domain.Pending, domain.Reviewing}).Count(&count).Error
	return count, err
}
func (s *Store) FundingTransactions(uid uint) ([]walletdomain.Transaction, error) {
	var rows []walletdomain.Transaction
	err := s.db.Where("user_id = ? AND deleted_at IS NULL", uid).Order("id ASC").Limit(100001).Find(&rows).Error
	if len(rows) > 100000 {
		return nil, contract.ErrConflict
	}
	return rows, err
}
func (s *Store) FundingOrders(uid uint) (map[uint]contract.FundingOrder, error) {
	if s.funding == nil {
		return map[uint]contract.FundingOrder{}, nil
	}
	return s.funding(s.db, uid)
}

var _ contract.Store = (*Store)(nil)
