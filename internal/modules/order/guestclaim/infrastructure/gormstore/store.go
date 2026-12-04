package guestclaimstore

import (
	"context"
	"crypto/subtle"
	"time"

	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	guestclaimapp "github.com/dujiao-next/internal/modules/order/guestclaim/application"
	guestclaimdomain "github.com/dujiao-next/internal/modules/order/guestclaim/domain"
	"github.com/dujiao-next/internal/shared/money"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Funds struct {
	Pending func(context.Context, *gorm.DB, guestclaimapp.Scope, string) (money.Amount, error)
	Claim   func(context.Context, *gorm.DB, guestclaimapp.Scope, string, []uint, time.Time) (money.Amount, error)
}
type Store struct {
	db    *gorm.DB
	funds *Funds
}

func New(db *gorm.DB, funds ...Funds) *Store {
	s := &Store{db: db}
	if len(funds) > 0 {
		s.funds = &funds[0]
	}
	return s
}

func (s *Store) Balance(ctx context.Context, scope guestclaimapp.Scope, email string) (money.Amount, bool, error) {
	if s.funds == nil || s.funds.Pending == nil {
		return money.Amount{}, false, nil
	}
	amount, err := s.funds.Pending(ctx, s.db.WithContext(ctx), scope, email)
	return amount, true, err
}

func (s *Store) Reserve(ctx context.Context, entry *guestclaimdomain.Challenge) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The conflict insert obtains the write lock before reading. A permanent
		// row per mailbox also serializes concurrent PostgreSQL reservations.
		seed := guestclaimdomain.Challenge{Slot: entry.Slot}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&seed).Error; err != nil {
			return err
		}
		var current guestclaimdomain.Challenge
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("slot = ?", entry.Slot).First(&current).Error; err != nil {
			return err
		}
		if !current.SentAt.IsZero() && entry.SentAt.Sub(current.SentAt) < time.Minute {
			return guestclaimapp.ErrFrequent
		}
		return tx.Model(&current).Select("*").Updates(entry).Error
	})
}

func (s *Store) Discard(ctx context.Context, slot, nonce string) error {
	return s.db.WithContext(ctx).Model(&guestclaimdomain.Challenge{}).Where("slot = ? AND nonce = ?", slot, nonce).Updates(map[string]any{"digest": "", "sent_at": time.Time{}, "consumed_at": time.Now().UTC()}).Error
}

func scopeOrders(tx *gorm.DB, tenant uint) *gorm.DB {
	q := tx.Model(&orderdomain.Order{}).Where("deleted_at IS NULL AND user_id = 0")
	if tenant == 0 {
		return q.Where("reseller_id IS NULL")
	}
	return q.Where("reseller_id = ?", tenant)
}

func (s *Store) Count(ctx context.Context, scope guestclaimapp.Scope, email string) (int64, error) {
	var count int64
	err := scopeOrders(s.db.WithContext(ctx), scope.TenantID).Where("guest_email = ? AND parent_id IS NULL", email).Count(&count).Error
	return count, err
}

func (s *Store) Claim(ctx context.Context, scope guestclaimapp.Scope, email, code string, now time.Time) (guestclaimapp.Result, error) {
	var result guestclaimapp.Result
	result.Currency = "CNY"
	valid := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		slot := guestclaimapp.Slot(email, scope.TenantID)
		// Reserve an attempt atomically before reading the proof. Failed checks
		// commit their attempt and never roll the rate limit back.
		update := tx.Model(&guestclaimdomain.Challenge{}).Where("slot = ? AND user_id = ? AND tenant_id = ? AND consumed_at IS NULL AND attempts < 5 AND digest <> ''", slot, scope.UserID, scope.TenantID).UpdateColumn("attempts", gorm.Expr("attempts + 1"))
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected != 1 {
			return nil
		}
		var entry guestclaimdomain.Challenge
		if err := tx.Where("slot = ?", slot).First(&entry).Error; err != nil {
			return err
		}
		if !entry.ExpiresAt.After(now) {
			return nil
		}
		if subtle.ConstantTimeCompare([]byte(entry.Digest), []byte(guestclaimapp.Digest(entry.Nonce, code))) != 1 {
			return nil
		}
		var ids []uint
		if err := scopeOrders(tx, scope.TenantID).Clauses(clause.Locking{Strength: "UPDATE"}).Where("guest_email = ? AND parent_id IS NULL", email).Order("id ASC").Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) > 0 {
			// All root orders and their children are reassigned in one transaction.
			// Clearing the old secret prevents any guest-credential fallback.
			q := scopeOrders(tx, scope.TenantID).Where("(id IN ? OR parent_id IN ?)", ids, ids)
			if err := q.Updates(map[string]any{"user_id": scope.UserID, "guest_password": "", "updated_at": now}).Error; err != nil {
				return err
			}
			if s.funds != nil && s.funds.Claim != nil {
				amount, err := s.funds.Claim(ctx, tx, scope, email, ids, now)
				if err != nil {
					return err
				}
				result.TransferredAmount = amount
			}
			result.ClaimedOrders = int64(len(ids))
		}
		if err := tx.Model(&entry).Updates(map[string]any{"consumed_at": now, "digest": ""}).Error; err != nil {
			return err
		}
		valid = true
		return nil
	})
	if err != nil {
		return guestclaimapp.Result{}, err
	}
	if !valid {
		return guestclaimapp.Result{}, guestclaimapp.ErrInvalid
	}
	return result, nil
}

var _ guestclaimapp.Store = (*Store)(nil)
