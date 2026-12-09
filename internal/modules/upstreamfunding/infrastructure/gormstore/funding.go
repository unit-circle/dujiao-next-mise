package gormstore

import (
	"errors"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Store struct{ db *gorm.DB }

func New(db *gorm.DB) *Store { return &Store{db: db} }

var ErrFundingConflict = errors.New("funding state changed")

func (r *Store) FundingPolicy(id uint) (d.FundingPolicy, error) {
	p := d.FundingPolicy{ConnectionID: id}
	err := r.db.First(&p, "connection_id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return p, err
}
func (r *Store) SaveFundingPolicy(p d.FundingPolicy) error {
	prev := p.Revision
	p.Revision++
	if prev == 0 {
		return r.db.Create(&p).Error
	}
	res := r.db.Model(&p).Where("revision = ?", prev).Select("*").Updates(&p)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return ErrFundingConflict
	}
	return nil
}
func (r *Store) FundingPolicies() ([]d.FundingPolicy, error) {
	var rows []d.FundingPolicy
	err := r.db.Find(&rows).Error
	return rows, err
}
func (r *Store) FundingHistory(id uint) ([]d.FundingOrder, error) {
	var rows []d.FundingOrder
	err := r.db.Where("connection_id = ?", id).Order("created_at desc").Limit(50).Find(&rows).Error
	return rows, err
}
func (r *Store) ActiveFunding(id uint) (d.FundingOrder, error) {
	var row d.FundingOrder
	err := r.db.Where("slot = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return row, err
}
func (r *Store) ReserveFunding(row *d.FundingOrder) error { return r.db.Create(row).Error }
func (r *Store) MoveFunding(row d.FundingOrder, from string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if row.State == "submitting" {
			var policy d.FundingPolicy
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&policy, "connection_id = ?", row.ConnectionID).Error; err != nil {
				return err
			}
			if policy.Revision != row.Revision || (row.Automatic && !policy.Enabled) {
				return ErrFundingConflict
			}
		}
		res := tx.Model(&row).Where("state = ?", from).Select("*").Updates(&row)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrFundingConflict
		}
		return nil
	})
}
