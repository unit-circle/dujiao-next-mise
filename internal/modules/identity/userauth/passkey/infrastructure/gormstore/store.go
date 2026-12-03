package passkeystore

import (
	"context"
	"errors"
	"time"

	userstore "github.com/dujiao-next/internal/modules/identity/user/infrastructure/gormstore"
	passkeydomain "github.com/dujiao-next/internal/modules/identity/userauth/passkey/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type Store struct{ db *gorm.DB }

func New(db *gorm.DB) *Store {
	return &Store{db: db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})}
}

func (s *Store) List(ctx context.Context, userID uint) ([]passkeydomain.Credential, error) {
	var rows []passkeydomain.Credential
	err := s.db.WithContext(ctx).Where("user_id = ?", userID).Order("created_at, id").Find(&rows).Error
	return rows, err
}

func (s *Store) Find(ctx context.Context, credentialID string) (*passkeydomain.Credential, error) {
	var row passkeydomain.Credential
	err := s.db.WithContext(ctx).Where("credential_id = ?", credentialID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &row, err
}

func (s *Store) SaveCeremony(ctx context.Context, ceremony *passkeydomain.Ceremony, now time.Time) error {
	db := s.db.WithContext(ctx)
	if err := db.Where("expires_at <= ?", now).Delete(&passkeydomain.Ceremony{}).Error; err != nil {
		return err
	}
	return db.Create(ceremony).Error
}

func (s *Store) TakeCeremony(ctx context.Context, id, purpose, sessionKey string, now time.Time) (*passkeydomain.Ceremony, error) {
	var row passkeydomain.Ceremony
	result := s.db.WithContext(ctx).Clauses(clause.Returning{}).
		Where("id = ? AND purpose = ? AND session_key = ? AND expires_at > ?", id, purpose, sessionKey, now).Delete(&row)
	if result.Error != nil || result.RowsAffected == 0 {
		return nil, result.Error
	}
	return &row, nil
}

func (s *Store) Create(ctx context.Context, credential *passkeydomain.Credential, version uint64, now time.Time, limit int) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := userstore.New(tx).RotateSessionVersion(credential.UserID, version, now); err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&passkeydomain.Credential{}).Where("user_id = ?", credential.UserID).Count(&count).Error; err != nil {
			return err
		}
		if count >= int64(limit) {
			return passkeydomain.ErrCredentialChanged
		}
		return checkWrite(tx.Clauses(clause.OnConflict{DoNothing: true}).Create(credential))
	})
}

func (s *Store) Rename(ctx context.Context, userID uint, version uint64, id, name string) (*passkeydomain.Credential, error) {
	var row passkeydomain.Credential
	result := s.db.WithContext(ctx).Model(&row).Clauses(clause.Returning{}).
		Where("user_id = ? AND id = ? AND EXISTS (SELECT 1 FROM users WHERE id = ? AND token_version = ? AND deleted_at IS NULL AND LOWER(TRIM(status)) = ?)", userID, id, userID, version, "active").
		Update("name", name)
	return &row, checkWrite(result)
}

func (s *Store) Delete(ctx context.Context, userID uint, version uint64, id string, now time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := userstore.New(tx).RotateSessionVersion(userID, version, now); err != nil {
			return err
		}
		return checkWrite(tx.Where("user_id = ? AND id = ?", userID, id).Delete(&passkeydomain.Credential{}))
	})
}

func (s *Store) MarkUsed(ctx context.Context, row *passkeydomain.Credential, updatedRecord []byte, now time.Time) error {
	result := s.db.WithContext(ctx).Model(&passkeydomain.Credential{}).
		Where("id = ? AND user_id = ? AND revision = ?", row.ID, row.UserID, row.Revision).
		Updates(map[string]any{"record": updatedRecord, "last_used_at": now, "revision": gorm.Expr("revision + 1")})
	return checkWrite(result)
}

func checkWrite(result *gorm.DB) error {
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return passkeydomain.ErrCredentialChanged
	}
	return nil
}
