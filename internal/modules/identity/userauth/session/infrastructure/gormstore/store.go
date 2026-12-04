package sessionstore

import (
	"context"
	"time"

	"github.com/dujiao-next/internal/constants"
	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
	sessiondomain "github.com/dujiao-next/internal/modules/identity/userauth/session/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Store struct{ db *gorm.DB }

func New(db *gorm.DB) *Store { return &Store{db: db} }

func accountCurrent(tx *gorm.DB, row *sessiondomain.Session) error {
	var count int64
	err := tx.Table("users").Where("id = ? AND deleted_at IS NULL AND status = ? AND token_version = ?", row.UserID, constants.UserStatusActive, row.TokenVersion).
		Where("token_invalid_before IS NULL OR token_invalid_before <= ?", row.CreatedAt.Add(time.Second-time.Nanosecond)).Count(&count).Error
	if err != nil {
		return err
	}
	if count != 1 {
		return usercontract.ErrAuthStateChanged
	}
	return nil
}

func active(tx *gorm.DB, row *sessiondomain.Session, now time.Time) *gorm.DB {
	return tx.Model(&sessiondomain.Session{}).Where("id = ? AND user_id = ? AND reseller_id = ? AND token_hash = ? AND token_version = ? AND revoked_at IS NULL AND expires_at > ?", row.ID, row.UserID, row.ResellerID, row.TokenHash, row.TokenVersion, now)
}

func requireActive(tx *gorm.DB, row *sessiondomain.Session, now time.Time) error {
	var count int64
	if err := active(tx, row, now).Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return usercontract.ErrAuthStateChanged
	}
	return nil
}

// A write to the gate obtains the write lock before any transactional read.
// This works with SQLite's one-writer pool as well as PostgreSQL row locks.
func lockGate(tx *gorm.DB, row *sessiondomain.Session, now time.Time) (*sessiondomain.LegacyGate, error) {
	gate := sessiondomain.LegacyGate{UserID: row.UserID, ResellerID: row.ResellerID, UpdatedAt: now}
	if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}, {Name: "reseller_id"}}, DoUpdates: clause.Assignments(map[string]any{"updated_at": now})}).Create(&gate).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("user_id = ? AND reseller_id = ?", row.UserID, row.ResellerID).First(&gate).Error; err != nil {
		return nil, err
	}
	return &gate, nil
}

func (s *Store) Create(ctx context.Context, row *sessiondomain.Session) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockGate(tx, row, time.Now()); err != nil {
			return err
		}
		if err := accountCurrent(tx, row); err != nil {
			return err
		}
		return tx.Create(row).Error
	})
}

func (s *Store) Authorize(ctx context.Context, row *sessiondomain.Session, now time.Time) error {
	db := s.db.WithContext(ctx)
	if row.Legacy {
		if err := db.Transaction(func(tx *gorm.DB) error {
			gate, err := lockGate(tx, row, now)
			if err != nil {
				return err
			}
			if err = accountCurrent(tx, row); err != nil {
				return err
			}
			var existing sessiondomain.Session
			result := tx.Where("id = ?", row.ID).Limit(1).Find(&existing)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				if gate.Blocked {
					return usercontract.ErrAuthStateChanged
				}
				return tx.Create(row).Error
			}
			return requireActive(tx, row, now)
		}); err != nil {
			return err
		}
	} else {
		if err := accountCurrent(db, row); err != nil {
			return err
		}
		if err := requireActive(db, row, now); err != nil {
			return err
		}
	}
	// Touch at most once per minute; never overwrite a revocation or token rotation.
	updates := map[string]any{"last_seen_at": now}
	if row.UserAgent != "" {
		updates["user_agent"] = row.UserAgent
		updates["device_label"] = row.DeviceLabel
	}
	if row.IPAddress != "" {
		updates["ip_address"] = row.IPAddress
	}
	return active(db, row, now).Where("last_seen_at < ? OR user_agent = ''", now.Add(-time.Minute)).Updates(updates).Error
}

func (s *Store) BindTenant(ctx context.Context, old, next *sessiondomain.Session) error {
	if old.ResellerID != 0 || old.ID != next.ID {
		return usercontract.ErrAuthStateChanged
	}
	result := active(s.db.WithContext(ctx), old, time.Now()).Updates(map[string]any{"reseller_id": next.ResellerID, "token_hash": next.TokenHash})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return usercontract.ErrAuthStateChanged
	}
	return nil
}

func (s *Store) List(ctx context.Context, current *sessiondomain.Session, now time.Time) ([]sessiondomain.Session, error) {
	items := []sessiondomain.Session{}
	err := s.db.WithContext(ctx).Where("user_id = ? AND reseller_id = ? AND token_version = ? AND revoked_at IS NULL AND expires_at > ?", current.UserID, current.ResellerID, current.TokenVersion, now).Order("last_seen_at DESC, id ASC").Find(&items).Error
	return items, err
}

func (s *Store) Revoke(ctx context.Context, current *sessiondomain.Session, target string, all bool, now time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockGate(tx, current, now); err != nil {
			return err
		}
		if err := accountCurrent(tx, current); err != nil {
			return err
		}
		if err := requireActive(tx, current, now); err != nil {
			return err
		}
		query := tx.Model(&sessiondomain.Session{}).Where("user_id = ? AND reseller_id = ? AND revoked_at IS NULL", current.UserID, current.ResellerID)
		if all {
			if err := tx.Model(&sessiondomain.LegacyGate{}).Where("user_id = ? AND reseller_id = ?", current.UserID, current.ResellerID).Update("blocked", true).Error; err != nil {
				return err
			}
		} else {
			query = query.Where("id = ?", target)
		}
		result := query.Update("revoked_at", now)
		if result.Error != nil {
			return result.Error
		}
		if !all && result.RowsAffected != 1 {
			return usercontract.ErrAuthStateChanged
		}
		return nil
	})
}

// Rotate preserves the device and original authentication age. On credential
// mutations the caller already atomically advanced the account version; this
// compare-and-swap fails closed if the device was revoked meanwhile.
func (s *Store) Rotate(ctx context.Context, old, next *sessiondomain.Session, revokeOthers bool, now time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if old.ID != next.ID || old.UserID != next.UserID || old.ResellerID != next.ResellerID {
			return usercontract.ErrAuthStateChanged
		}
		if _, err := lockGate(tx, old, now); err != nil {
			return err
		}
		if err := accountCurrent(tx, next); err != nil {
			return err
		}
		if err := requireActive(tx, old, now); err != nil {
			return err
		}
		if revokeOthers {
			if err := tx.Model(&sessiondomain.LegacyGate{}).Where("user_id = ? AND reseller_id = ?", old.UserID, old.ResellerID).Update("blocked", true).Error; err != nil {
				return err
			}
			if err := tx.Model(&sessiondomain.Session{}).Where("user_id = ? AND reseller_id = ? AND id <> ? AND revoked_at IS NULL", old.UserID, old.ResellerID, old.ID).Update("revoked_at", now).Error; err != nil {
				return err
			}
		}
		result := active(tx, old, now).Updates(map[string]any{"token_hash": next.TokenHash, "token_version": next.TokenVersion, "last_seen_at": now})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return usercontract.ErrAuthStateChanged
		}
		return nil
	})
}
