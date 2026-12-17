package gormstore

import (
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"gorm.io/gorm"
)

// The caller holds the policy lock and has won the one-time submission claim.
// A second source can share the same wallet. Neither transfer then owns the delta.
func startDeposit(tx *gorm.DB, row *d.AnyshDeposit) error {
	if row == nil {
		return nil
	}
	conflict := tx.Model(&d.AnyshDeposit{}).Where("connection_id=? AND (closed_at IS NULL OR closed_at >= ?) AND outcome <> ?", row.ConnectionID, row.StartedAt, "failed").
		Updates(map[string]any{"overlap": true, "version": gorm.Expr("version+1"), "outcome": gorm.Expr("CASE WHEN outcome='likely' THEN 'ambiguous' ELSE outcome END")})
	if conflict.Error != nil {
		return conflict.Error
	}
	row.Overlap = conflict.RowsAffected > 0
	return tx.Create(row).Error
}

func (r *Store) AnyshHistory(conn uint) ([]d.AnyshDeposit, error) {
	var rows []d.AnyshDeposit
	err := r.db.Where("connection_id=?", conn).Order("started_at DESC").Limit(50).Find(&rows).Error
	return rows, err
}
func (r *Store) AnyshByID(conn uint, id string) (d.AnyshDeposit, error) {
	var v d.AnyshDeposit
	err := r.db.Where("connection_id=? AND id=?", conn, id).Take(&v).Error
	return v, err
}
func (r *Store) DueAnysh(now time.Time) ([]d.AnyshDeposit, error) {
	var rows []d.AnyshDeposit
	err := r.db.Where("next_check<=?", now).Order("next_check").Limit(8).Find(&rows).Error
	return rows, err
}
func (r *Store) AnyshTransfer(v d.AnyshDeposit) (state, hash, amount string, err error) {
	q := r.db.Where("connection_id=? AND id=? AND address=? AND asset=? AND chain=? AND contract=?", v.ConnectionID, v.ID, v.Address, v.Asset, v.Chain, v.Contract)
	switch v.Source {
	case "okx":
		var o d.BitgetWithdrawal
		err = q.Take(&o).Error
		return o.State, o.TxID, o.Net, err
	case "binance":
		var o d.BinanceOrder
		err = q.Take(&o).Error
		return o.State, o.TxID, o.Net, err
	case "bitget":
		var o d.BitgetPayout
		err = q.Take(&o).Error
		return o.State, o.TxID, o.Amount, err
	}
	return "", "", "", ErrFundingConflict
}
func (r *Store) SaveAnysh(v d.AnyshDeposit) error {
	prev := v.Version
	v.Version++
	res := r.db.Model(&d.AnyshDeposit{}).Where("id=? AND connection_id=? AND version=?", v.ID, v.ConnectionID, prev).Select("*").Updates(&v)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return ErrFundingConflict
	}
	return nil
}
