package gormstore

import (
	"errors"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

var staleBinance = errors.New("bn_state")

func expireBinance(db *gorm.DB, conn uint) error {
	return db.Model(&d.BinanceOrder{}).Where("slot = ? AND state = ? AND expires <= ?", conn, "ready", time.Now().UTC()).Updates(map[string]any{"state": "expired", "slot": nil}).Error
}
func (r *Store) BinanceOrders(conn uint, account string) ([]d.BinanceOrder, error) {
	var rows []d.BinanceOrder
	if e := expireBinance(r.db, conn); e != nil {
		return nil, e
	}
	err := r.db.Where("connection_id = ? AND account = ?", conn, account).Order("created_at desc").Limit(30).Find(&rows).Error
	return rows, err
}

// Serialize against credential changes and re-check the immutable recipient before spending.
func (r *Store) LockBinance(p d.FundingPolicy, row d.BinanceOrder) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var policy d.FundingPolicy
		lock := clause.Locking{Strength: "UPDATE"}
		if tx.Clauses(lock).Where("connection_id = ? AND revision = ?", row.ConnectionID, p.Revision).Take(&policy).Error != nil || policy.BinanceSecrets != p.BinanceSecrets {
			return staleBinance
		}
		var dest d.EVMBinding
		if tx.Clauses(lock).Where("connection_id = ? AND account = ? AND id = ?", row.ConnectionID, row.Account, row.Binding).Take(&dest).Error != nil || !row.Matches(dest) {
			return staleBinance
		}
		if row.State == "ready" {
			if err := expireBinance(tx, row.ConnectionID); err != nil {
				return err
			}
			if tx.Create(&row).Error != nil {
				return staleBinance
			}
			return nil
		}
		if row.State != "submitting" {
			return staleBinance
		}
		result := tx.Model(&d.BinanceOrder{}).Where("id = ? AND slot = ? AND state = ? AND expires > ? AND admin_id = ?", row.ID, row.ConnectionID, "ready", time.Now().UTC(), row.AdminID).Updates(map[string]any{"state": "submitting", "next_check": time.Now().UTC().Add(30 * time.Second)})
		if result.Error != nil || result.RowsAffected != 1 {
			return staleBinance
		}
		return startDeposit(tx, row.Deposit)
	})
}
func (r *Store) MoveBinance(row d.BinanceOrder, from string) error {
	result := r.db.Model(&d.BinanceOrder{}).Where("id = ? AND slot = ? AND account = ? AND state = ?", row.ID, row.ConnectionID, row.Account, from).Updates(map[string]any{"state": row.State, "reject_code": row.RejectCode, "remote_id": row.RemoteID, "tx_id": row.TxID, "slot": row.Slot})
	if result.Error != nil || result.RowsAffected != 1 {
		return staleBinance
	}
	return nil
}

func (r *Store) BinanceByID(conn uint, account, id string) (d.BinanceOrder, error) {
	var row d.BinanceOrder
	err := r.db.Where("connection_id=? AND account=? AND id=?", conn, account, id).Take(&row).Error
	return row, err
}
func (r *Store) DueBinanceChecks(now time.Time) ([]d.BinanceOrder, error) {
	var rows []d.BinanceOrder
	err := r.db.Where("state IN ? OR (state='completed' AND COALESCE(receipt_state,'') NOT IN ?)", []string{"sent", "submitting"}, []string{"received", "failed", "exchange_only", "mismatch"}).
		Where("next_check IS NULL OR next_check <= ?", now).
		Order("updated_at, id").Limit(6).Find(&rows).Error
	return rows, err
}
func (r *Store) SaveBinanceCheck(row d.BinanceOrder, from string) error {
	result := r.db.Model(&d.BinanceOrder{}).Where("id=? AND connection_id=? AND account=? AND state=? AND COALESCE(check_attempt,0)=?", row.ID, row.ConnectionID, row.Account, from, row.CheckAttempt-1).
		Updates(map[string]any{"state": row.State, "slot": row.Slot, "tx_id": row.TxID, "remote_id": row.RemoteID, "net": row.Net, "actual_fee": row.ActualFee,
			"receipt_state": row.ReceiptState, "receipt_checked_at": row.ReceiptCheckedAt, "received_amount": row.ReceivedAmount, "received_at": row.ReceivedAt,
			"receipt_proof": row.ReceiptProof, "next_check": row.NextCheck, "check_attempt": row.CheckAttempt})
	if result.Error != nil && row.ReceiptProof != nil {
		var count int64
		if err := r.db.Model(&d.BinanceOrder{}).Where("receipt_proof=? AND id<>?", *row.ReceiptProof, row.ID).Count(&count).Error; err == nil && count > 0 {
			return d.ErrProofClaimed
		}
	}
	if result.Error != nil || result.RowsAffected != 1 {
		return staleBinance
	}
	return nil
}
