package gormstore

import (
	"time"

	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"gorm.io/gorm"
)

var trackable = []string{"submitting", "sent", "completed"}

// DueBitgetChecks selects work irrespective of the 50-row admin history limit.
// Completed rows wait for wallet credentials. New and never-checked rows are
// interleaved with retries by their creation time or next scheduled check.
func (r *Store) DueBitgetChecks(now time.Time, limit int) ([]d.BitgetWithdrawal, error) {
	var rows []d.BitgetWithdrawal
	policies := r.db.Model(&d.FundingPolicy{}).Select("connection_id").Where("COALESCE(secrets,'') <> ''")
	configured := r.db.Model(&d.FundingPolicy{}).Select("connection_id").Where("COALESCE(bitget_secrets,'') <> ''")
	exchange := r.db.Model(&d.FundingPolicy{}).Select("connection_id").Where("COALESCE(exchange_secrets,'') <> ''")
	err := r.db.Where("connection_id IN (?) AND state IN ?", policies, trackable).
		Where("(state <> 'completed' OR (COALESCE(to_exchange,false)=false AND connection_id IN (?)) OR (to_exchange=true AND connection_id IN (?)))", configured, exchange).
		Where("(COALESCE(receipt_state,'') NOT IN ? OR (receipt_state='exchange_only' AND asset='USDT' AND chain IN ? AND LOWER(contract)=LOWER(?) AND connection_id IN (?)))", []string{"received", "mismatch", "failed", "exchange_only"}, []string{"USDT-Polygon", "USDT-Polygon (USDT0)"}, d.PolygonUSDT, configured).
		Where("(next_receipt_check IS NULL OR next_receipt_check <= ? OR (receipt_state = 'unconfigured' AND (connection_id IN (?) OR connection_id IN (?))))", now, configured, exchange).
		Where("(receipt_lease_until IS NULL OR receipt_lease_until <= ?)", now).
		Order("COALESCE(next_receipt_check, created_at), created_at, id").Limit(limit).Find(&rows).Error
	return rows, err
}

func (r *Store) ClaimBitgetCheck(row d.BitgetWithdrawal, now time.Time) (bool, error) {
	res := r.db.Model(&d.BitgetWithdrawal{}).Where("id = ? AND connection_id = ? AND state = ? AND COALESCE(receipt_attempt,0) = ?", row.ID, row.ConnectionID, row.State, row.ReceiptAttempt).
		Where("COALESCE(receipt_state,'') <> 'received' AND (receipt_lease_until IS NULL OR receipt_lease_until <= ?)", now).
		Updates(map[string]any{"receipt_attempt": gorm.Expr("COALESCE(receipt_attempt,0) + 1"), "receipt_lease_until": now.Add(2 * time.Minute)})
	return res.RowsAffected == 1, res.Error
}

// A broken connection/configuration should not keep the oldest batch ahead of
// other wallets. A concurrent lookup owns its own retry schedule.
func (r *Store) DeferBitgetCheck(row d.BitgetWithdrawal, now time.Time) error {
	return r.db.Model(&d.BitgetWithdrawal{}).Where("id = ? AND connection_id = ? AND state = ? AND COALESCE(receipt_attempt,0) = ?", row.ID, row.ConnectionID, row.State, row.ReceiptAttempt).
		Where("(receipt_lease_until IS NULL OR receipt_lease_until <= ?)", now).
		Updates(map[string]any{"receipt_state": "check_failed", "receipt_checked_at": now, "next_receipt_check": now.Add(15 * time.Minute)}).Error
}

func (r *Store) FinishBitgetCheck(row d.BitgetWithdrawal, from string) error {
	updates := map[string]any{"state": row.State, "slot": row.Slot, "issue": row.Issue, "withdrawal_id": row.WithdrawalID,
		"okx_state": row.OKXState, "tx_id": row.TxID, "receipt_state": row.ReceiptState, "received_amount": row.ReceivedAmount,
		"received_at": row.ReceivedAt, "receipt_checked_at": row.ReceiptCheckedAt, "next_receipt_check": row.NextReceiptCheck,
		"receipt_lease_until": nil, "receipt_proof": row.ReceiptProof}
	q := r.db.Model(&d.BitgetWithdrawal{}).Where("id = ? AND connection_id = ? AND receipt_attempt = ?", row.ID, row.ConnectionID, row.ReceiptAttempt)
	res := q.Session(&gorm.Session{}).Where("state = ?", from).Updates(updates)
	if res.Error != nil {
		if row.ReceiptProof != nil {
			var count int64
			err := r.db.Model(&d.BitgetWithdrawal{}).Where("receipt_proof = ? AND id <> ?", *row.ReceiptProof, row.ID).Count(&count).Error
			if err == nil && count > 0 {
				return d.ErrProofClaimed
			}
		}
		return res.Error
	}
	if res.RowsAffected != 1 {
		// The withdrawal was submitted or cancelled while we were reading OKX.
		// Release only our own lease; a later check uses the newer state.
		if err := q.Update("receipt_lease_until", nil).Error; err != nil {
			return err
		}
		return d.ErrFundingConflict
	}
	return nil
}
