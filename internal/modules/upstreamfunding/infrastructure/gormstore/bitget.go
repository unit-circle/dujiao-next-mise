package gormstore

import (
	"errors"
	"strings"
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *Store) ActiveBitget(conn uint) (d.BitgetWithdrawal, error) {
	var row d.BitgetWithdrawal
	err := r.db.Where("slot = ?", conn).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return d.BitgetWithdrawal{}, nil
	}
	return row, err
}

func (r *Store) BitgetByID(conn uint, id string) (d.BitgetWithdrawal, error) {
	var row d.BitgetWithdrawal
	err := r.db.Where("connection_id = ? AND id = ?", conn, id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return d.BitgetWithdrawal{}, nil
	}
	return row, err
}

func (r *Store) BitgetHistory(conn uint) ([]d.BitgetWithdrawal, error) {
	var rows []d.BitgetWithdrawal
	err := r.db.Where("connection_id = ? AND COALESCE(binding_id, '') = ''", conn).Order("created_at DESC").Limit(50).Find(&rows).Error
	return rows, err
}

func (r *Store) ReserveBitget(row *d.BitgetWithdrawal) error {
	res := r.db.Clauses(clause.OnConflict{DoNothing: true}).Create(row)
	if res.Error == nil && res.RowsAffected != 1 {
		return ErrFundingConflict
	}
	return res.Error
}

// Lock the same policy row as credential rotation before claiming permission
// to submit this exact preview. External requests only run after commit.
func (r *Store) ClaimBitget(row d.BitgetWithdrawal) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var p d.FundingPolicy
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&p, "connection_id = ?", row.ConnectionID).Error
		if err != nil {
			return err
		}
		if p.Revision != row.Revision || !strings.EqualFold(p.BitgetAddress, row.Address) {
			return ErrFundingConflict
		}
		res := tx.Model(&d.BitgetWithdrawal{}).Where("id = ? AND slot = ? AND state = ? AND expires > ?", row.ID, row.ConnectionID, "ready", time.Now().UTC()).Update("state", "submitting")
		if res.Error == nil && res.RowsAffected != 1 {
			return ErrFundingConflict
		}
		return res.Error
	})
}

func (r *Store) MoveBitget(row d.BitgetWithdrawal, from string) error {
	updates := map[string]any{"state": row.State, "issue": row.Issue, "slot": row.Slot, "withdrawal_id": row.WithdrawalID}
	res := r.db.Model(&d.BitgetWithdrawal{}).Where("id = ? AND connection_id = ? AND state = ?", row.ID, row.ConnectionID, from).Updates(updates)
	if res.Error == nil && res.RowsAffected != 1 {
		return ErrFundingConflict
	}
	return res.Error
}
