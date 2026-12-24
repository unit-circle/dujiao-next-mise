package gormstore

import (
	"errors"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

func (r *Store) AnyshTopups(conn uint) ([]d.AnyshTopup, error) {
	var rows []d.AnyshTopup
	err := r.db.Where("connection_id = ?", conn).Order("created_at desc").Limit(100).Find(&rows).Error
	return rows, err
}
func (r *Store) AnyshTopup(conn uint, id string) (d.AnyshTopup, error) {
	var row d.AnyshTopup
	err := r.db.Where("connection_id = ? AND id = ?", conn, id).Take(&row).Error
	return row, err
}
func (r *Store) ActiveAnyshTopup(conn uint) (d.AnyshTopup, error) {
	var row d.AnyshTopup
	err := r.db.Where("slot = ?", conn).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return row, err
}
func (r *Store) SaveAnyshTopup(p d.FundingPolicy, row *d.AnyshTopup, previous uint, guard bool) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if guard {
			var current d.FundingPolicy
			if tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("connection_id = ?", p.ConnectionID).Take(&current).Error != nil || current.Revision != p.Revision || current.BinanceSecrets != p.BinanceSecrets || current.AnyshSecrets != p.AnyshSecrets {
				return ErrFundingConflict
			}
		}
		row.Version = previous + 1
		if previous == 0 {
			return tx.Create(row).Error
		}
		r := tx.Model(&d.AnyshTopup{}).Where("id = ? AND connection_id = ? AND version = ?", row.ID, row.ConnectionID, previous).Select("*").Omit("id", "connection_id", "created_at").Updates(row)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return ErrFundingConflict
		}
		return nil
	})
}
func (r *Store) DueAnyshTopups(now time.Time) ([]d.AnyshTopup, error) {
	var rows []d.AnyshTopup
	err := r.db.Where("slot IS NOT NULL AND invoice_json <> '' AND next_check <= ?", now).Order("next_check").Limit(6).Find(&rows).Error
	return rows, err
}
