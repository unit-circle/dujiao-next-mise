package gormstore

import (
	"errors"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Store struct{ db *gorm.DB }

func New(db *gorm.DB) *Store { return &Store{db: db} }

var ErrFundingConflict = d.ErrFundingConflict
var ErrWithdrawalInFlight = errors.New("withdrawal in flight")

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
	return r.db.Transaction(func(tx *gorm.DB) error {
		var current d.FundingPolicy
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, "connection_id = ?", p.ConnectionID).Error; err != nil {
			return err
		}
		if current.Revision != prev {
			return ErrFundingConflict
		}
		if current.BinanceSecrets != p.BinanceSecrets || current.AnyshSecrets != p.AnyshSecrets {
			var count int64
			if err := tx.Model(&d.AnyshTopup{}).Where("slot = ?", p.ConnectionID).Count(&count).Error; err != nil {
				return err
			}
			if count != 0 {
				return ErrWithdrawalInFlight
			}
		}
		// A pending receipt must be looked up with the account that sent the request.
		if current.PayoutSecrets != p.PayoutSecrets {
			if err := expirePayouts(tx, p.ConnectionID); err != nil {
				return err
			}
			var count int64
			if err := tx.Model(&d.BitgetPayout{}).Where("slot = ?", p.ConnectionID).Count(&count).Error; err != nil {
				return err
			}
			if count != 0 {
				return ErrWithdrawalInFlight
			}
		}
		if current.BinanceSecrets != p.BinanceSecrets {
			var pending int64
			if err := tx.Model(&d.FundingOrder{}).Where("slot = ? AND source = ? AND state IN ?", p.ConnectionID, "binance", []string{"submitting", "sent"}).Count(&pending).Error; err != nil {
				return err
			}
			if pending > 0 {
				return ErrWithdrawalInFlight
			}
			if err := expireBinance(tx, p.ConnectionID); err != nil {
				return err
			}
			var count int64
			if err := tx.Model(&d.BinanceOrder{}).Where("slot = ?", p.ConnectionID).Count(&count).Error; err != nil {
				return err
			}
			if count != 0 {
				return ErrWithdrawalInFlight
			}
		}
		if current.Secrets != p.Secrets {
			for _, model := range []any{&d.FundingOrder{}, &d.BitgetWithdrawal{}} {
				var count int64
				if err := tx.Model(model).Where("connection_id = ? AND state IN ?", p.ConnectionID, []string{"submitting", "sent"}).Count(&count).Error; err != nil {
					return err
				}
				if count > 0 {
					return ErrWithdrawalInFlight
				}
			}
		}
		res := tx.Model(&p).Where("revision = ?", prev).Select("*").Omit("BitgetSecrets").Updates(&p)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrFundingConflict
		}
		return nil
	})
}

// Updating a read-only credential must not invalidate a pending withdrawal preview.
func (r *Store) SaveBitgetCredentials(p d.FundingPolicy, encrypted string) error {
	if p.Revision == 0 {
		p.BitgetSecrets = encrypted
		return r.SaveFundingPolicy(p)
	}
	result := r.db.Model(&d.FundingPolicy{}).
		Where("connection_id = ? AND revision = ? AND COALESCE(bitget_secrets, '') = ?", p.ConnectionID, p.Revision, p.BitgetSecrets).
		Update("bitget_secrets", encrypted)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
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
func (r *Store) OrderForConnection(conn uint, id string) (d.FundingOrder, error) {
	var o d.FundingOrder
	err := r.db.Where("connection_id = ? AND id = ?", conn, id).Take(&o).Error
	return o, err
}
func (r *Store) ReadyIssue(id, issue string) error {
	return r.db.Model(&d.FundingOrder{}).Where("id = ? AND state = ?", id, "ready").Update("issue", issue).Error
}
func (r *Store) PendingIssue(id, issue string) error {
	return r.db.Model(&d.FundingOrder{}).Where("id = ? AND state = ?", id, "submitting").Update("issue", issue).Error
}
func (r *Store) FirstLookupEmpty(id string) error {
	return r.db.Model(&d.FundingOrder{}).Where("id = ? AND state = ? AND COALESCE(issue,'') = ''", id, "submitting").Update("issue", "no_record").Error
}
func (r *Store) CompareReviewIssue(row d.FundingOrder, issue string) error {
	return r.db.Model(&d.FundingOrder{}).Where("id = ? AND state = ? AND COALESCE(issue,'') = ?", row.ID, "submitting", row.Issue).Update("issue", issue).Error
}
func (r *Store) ReleaseReviewed(row d.FundingOrder, revision uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var p d.FundingPolicy
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&p, "connection_id = ?", row.ConnectionID).Error; err != nil {
			return err
		}
		if p.Enabled || p.Revision != revision {
			return ErrFundingConflict
		}
		res := tx.Model(&d.FundingOrder{}).Where("id = ? AND slot = ? AND state = ? AND automatic = ? AND COALESCE(withdrawal_id,'') = ''", row.ID, row.ConnectionID, "submitting", false).Updates(map[string]any{"state": "review_closed", "slot": nil})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrFundingConflict
		}
		return nil
	})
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
