package gormstore

import (
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

func (r *Store) EVMHistory(conn uint) ([]d.BitgetWithdrawal, error) {
	var rows []d.BitgetWithdrawal
	err := r.db.Where("connection_id = ? AND binding_id <> ''", conn).Order("created_at DESC").Limit(50).Find(&rows).Error
	return rows, err
}
func (r *Store) EVMBindings(conn uint, account string) ([]d.EVMBinding, error) {
	var rows []d.EVMBinding
	err := r.db.Where("connection_id = ? AND account = ?", conn, account).Order("created_at DESC").Find(&rows).Error
	return rows, err
}
func (r *Store) EVMBinding(conn uint, account, id string) (d.EVMBinding, error) {
	var row d.EVMBinding
	err := r.db.Where("id = ? AND connection_id = ? AND account = ?", id, conn, account).Take(&row).Error
	return row, err
}

// Bindings are immutable. Deleting and recreating one never reactivates a preview.
func (r *Store) SaveEVMBindings(rows []d.EVMBinding) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != int64(len(rows)) {
			return ErrFundingConflict
		}
		return nil
	})
}
func (r *Store) RemoveEVMBinding(conn uint, account, id string) error {
	res := r.db.Where("id = ? AND connection_id = ? AND account = ?", id, conn, account).Delete(&d.EVMBinding{})
	if res.Error == nil && res.RowsAffected != 1 {
		return ErrFundingConflict
	}
	return res.Error
}
func (r *Store) ClaimEVM(row d.BitgetWithdrawal, account string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var policy d.FundingPolicy
		lock := clause.Locking{Strength: "UPDATE"}
		if err := tx.Clauses(lock).Where("connection_id = ?", row.ConnectionID).Take(&policy).Error; err != nil {
			return err
		}
		if policy.Revision != row.Revision || policy.Secrets == "" {
			return ErrFundingConflict
		}
		var dest d.EVMBinding
		if err := tx.Clauses(lock).Where("connection_id = ? AND account = ? AND id = ?", row.ConnectionID, account, row.BindingID).Take(&dest).Error; err != nil {
			return err
		}
		if dest.Address != row.Address || dest.Asset != row.Asset || dest.Chain != row.Chain || dest.Contract != row.Contract {
			return ErrFundingConflict
		}
		res := tx.Model(&d.BitgetWithdrawal{}).Where("id = ? AND slot = ? AND binding_id = ? AND state = ? AND expires > ?", row.ID, row.ConnectionID, row.BindingID, "ready", time.Now().UTC()).Update("state", "submitting")
		if res.Error == nil && res.RowsAffected != 1 {
			return ErrFundingConflict
		}
		if res.Error != nil {
			return res.Error
		}
		return startDeposit(tx, row.Deposit)
	})
}
