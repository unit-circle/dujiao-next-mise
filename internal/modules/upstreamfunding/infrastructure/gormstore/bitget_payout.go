package gormstore

import (
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"strings"
	"time"
)

func expirePayouts(tx *gorm.DB, conn uint) error {
	return tx.Model(&d.BitgetPayout{}).Where("slot=? AND state='ready' AND expires<=?", conn, time.Now().UTC()).Updates(map[string]any{"slot": nil, "state": "expired"}).Error
}
func (s *Store) Payouts(conn uint) ([]d.BitgetPayout, error) {
	if err := expirePayouts(s.db, conn); err != nil {
		return nil, err
	}
	var rows []d.BitgetPayout
	err := s.db.Where("connection_id=?", conn).Order("created_at DESC").Limit(30).Find(&rows).Error
	return rows, err
}
func (s *Store) Payout(conn uint, id string) (d.BitgetPayout, error) {
	var o d.BitgetPayout
	err := s.db.Where("connection_id=? AND id=?", conn, id).Take(&o).Error
	return o, err
}

// Serialize confirmation against credential replacement and destination changes.
// No HTTP requests are made under a database lock.
func (s *Store) ReservePayout(o d.BitgetPayout) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		lock := clause.Locking{Strength: "UPDATE"}
		var p d.FundingPolicy
		if err := tx.Clauses(lock).Where("connection_id=? AND revision=?", o.ConnectionID, o.Revision).Take(&p).Error; err != nil || p.PayoutSecrets == "" {
			return ErrFundingConflict
		}
		if o.Binding != "" {
			var b d.EVMBinding
			if err := tx.Clauses(lock).Where("connection_id=? AND account=? AND id=?", o.ConnectionID, d.BitgetBook, o.Binding).Take(&b).Error; err != nil || b.Address != o.Address || b.Label != o.Label || b.Chain != o.Chain || b.Asset != o.Asset || b.Contract != o.Contract {
				return ErrFundingConflict
			}
		} else if !strings.EqualFold(o.Address, p.BitgetAddress) || o.Chain != "Polygon" || o.Asset != "USDT" || !strings.EqualFold(o.Contract, d.PolygonUSDT) {
			return ErrFundingConflict
		}
		if o.State == "ready" {
			if err := expirePayouts(tx, o.ConnectionID); err != nil {
				return err
			}
			return tx.Create(&o).Error
		}
		if o.State != "submitting" {
			return ErrFundingConflict
		}
		now := time.Now().UTC()
		res := tx.Model(&d.BitgetPayout{}).Where("id=? AND admin_id=? AND slot=? AND revision=? AND state='ready' AND expires>?", o.ID, o.AdminID, o.ConnectionID, o.Revision, now).Updates(map[string]any{"state": "submitting", "next_check": now.Add(30 * time.Second)})
		if res.Error != nil || res.RowsAffected != 1 {
			return ErrFundingConflict
		}
		return startDeposit(tx, o.Deposit)
	})
}
func (s *Store) UpdatePayout(o d.BitgetPayout, from string) error {
	res := s.db.Model(&d.BitgetPayout{}).Where("id=? AND slot=? AND state=? AND attempt=?", o.ID, o.ConnectionID, from, o.Attempt).Updates(map[string]any{"slot": o.Slot, "state": o.State, "code": o.Code, "remote_id": o.RemoteID, "tx_id": o.TxID, "actual_fee": o.ActualFee, "checked_at": o.CheckedAt, "next_check": o.NextCheck, "attempt": o.Attempt + 1})
	if res.Error != nil || res.RowsAffected != 1 {
		return ErrFundingConflict
	}
	return nil
}
func (s *Store) DuePayouts() ([]d.BitgetPayout, error) {
	var rows []d.BitgetPayout
	err := s.db.Where("state IN ? AND next_check<=?", []string{"sent", "submitting"}, time.Now().UTC()).Order("next_check").Limit(6).Find(&rows).Error
	return rows, err
}
