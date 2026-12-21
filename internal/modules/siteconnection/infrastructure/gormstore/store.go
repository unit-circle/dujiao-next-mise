package gormstore

import (
	"encoding/json"
	"errors"
	procurement "github.com/dujiao-next/internal/modules/procurement/contract"
	"github.com/dujiao-next/internal/shared/misequote"
	"gorm.io/gorm/clause"
	"time"

	siteconnectioncontract "github.com/dujiao-next/internal/modules/siteconnection/contract"
	siteconnectiondomain "github.com/dujiao-next/internal/modules/siteconnection/domain"

	"gorm.io/gorm"
)

// CompareSupplierRef atomically advances one durable operation snapshot.
func (r *Store) CompareSupplierRef(connectionID uint, kind, key, old, next string) (bool, error) {
	q := r.db.Model(&siteconnectiondomain.ExternalRef{}).Where("connection_id = ? AND kind = ? AND lookup_key = ? AND value = ?", connectionID, kind, key, old).Update("value", next)
	return q.RowsAffected == 1, q.Error
}

func (r *Store) DeleteSupplierRef(connectionID uint, kind, key string) error {
	return r.db.Where("connection_id = ? AND kind = ? AND lookup_key = ?", connectionID, kind, key).Delete(&siteconnectiondomain.ExternalRef{}).Error
}

func (r *Store) CleanupRechargeCredentials(connectionID uint, now time.Time) error {
	var rows []siteconnectiondomain.ExternalRef
	if err := r.db.Where("connection_id = ? AND kind = ?", connectionID, "recharge_expiry").Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		expiry, err := time.Parse(time.RFC3339, row.Value)
		if err != nil || expiry.After(now) {
			continue
		}
		err = r.db.Transaction(func(tx *gorm.DB) error {
			var n int64
			if err := tx.Model(&siteconnectiondomain.ExternalRef{}).Where("connection_id = ? AND kind = ? AND lookup_key = ?", connectionID, "bound_quote", row.LookupKey).Count(&n).Error; err != nil {
				return err
			}
			if n > 0 {
				return nil
			}
			return tx.Where("connection_id = ? AND lookup_key = ? AND kind IN ?", connectionID, row.LookupKey, []string{"recharge_secret", "recharge_expiry", "recharge_preparation"}).Delete(&siteconnectiondomain.ExternalRef{}).Error
		})
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
	}
	return nil
}

// Store 是 SiteConnection 的 GORM 持久化实现。
type Store struct {
	db *gorm.DB
}

var _ siteconnectioncontract.Repository = (*Store)(nil)

// New 创建连接仓库。
func New(db *gorm.DB) *Store {
	return &Store{db: db}
}

// GetByID 根据 ID 获取
func (r *Store) GetByID(id uint) (*siteconnectiondomain.Connection, error) {
	var conn siteconnectiondomain.Connection
	if err := r.db.Where("deleted_at IS NULL").First(&conn, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &conn, nil
}

// GetByApiKey 根据 ApiKey 获取连接
func (r *Store) GetByApiKey(apiKey string) (*siteconnectiondomain.Connection, error) {
	var conn siteconnectiondomain.Connection
	if err := r.db.Where("deleted_at IS NULL AND api_key = ?", apiKey).First(&conn).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &conn, nil
}

// Create 创建连接
func (r *Store) Create(conn *siteconnectiondomain.Connection) error {
	return r.db.Create(conn).Error
}

// Update 更新连接
func (r *Store) Update(conn *siteconnectiondomain.Connection) error {
	return r.db.Save(conn).Error
}

// Delete 软删除连接
func (r *Store) Delete(id uint) error {
	return r.db.Model(&siteconnectiondomain.Connection{}).
		Where("id = ? AND deleted_at IS NULL", id).
		Update("deleted_at", time.Now()).Error
}

// List 列表查询
func (r *Store) List(filter siteconnectioncontract.ListFilter) ([]siteconnectiondomain.Connection, int64, error) {
	var conns []siteconnectiondomain.Connection
	var total int64

	q := r.db.Model(&siteconnectiondomain.Connection{}).Where("deleted_at IS NULL")
	if filter.Status != "" {
		q = q.Where("status = ?", filter.Status)
	}

	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	q = q.Order("created_at DESC")
	if filter.Page > 0 && filter.PageSize > 0 {
		q = q.Offset((filter.Page - 1) * filter.PageSize).Limit(filter.PageSize)
	}

	if err := q.Find(&conns).Error; err != nil {
		return nil, 0, err
	}

	return conns, total, nil
}

// ListActive 获取所有启用的连接
func (r *Store) ListActive() ([]siteconnectiondomain.Connection, error) {
	var conns []siteconnectiondomain.Connection
	if err := r.db.Where("deleted_at IS NULL AND status = ?", "active").Find(&conns).Error; err != nil {
		return nil, err
	}
	return conns, nil
}

func (r *Store) EnsureSupplierRef(connectionID uint, kind, key, value string) (uint, string, error) {
	if connectionID == 0 || kind == "" || key == "" {
		return 0, "", errors.New("invalid supplier reference")
	}
	row := siteconnectiondomain.ExternalRef{ConnectionID: connectionID, Kind: kind, LookupKey: key, Value: value}
	if err := r.db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "connection_id"}, {Name: "kind"}, {Name: "lookup_key"}}, DoNothing: true}).Create(&row).Error; err != nil {
		return 0, "", err
	}
	var existing siteconnectiondomain.ExternalRef
	if err := r.db.Where("connection_id = ? AND kind = ? AND lookup_key = ?", connectionID, kind, key).First(&existing).Error; err != nil {
		return 0, "", err
	}
	return existing.ID, existing.Value, nil
}

func (r *Store) SupplierRefByID(connectionID uint, kind string, id uint) (string, error) {
	var row siteconnectiondomain.ExternalRef
	err := r.db.Where("connection_id = ? AND kind = ? AND id = ?", connectionID, kind, id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return row.Value, err
}

func (r *Store) SupplierRefByKey(connectionID uint, kind, key string) (string, error) {
	var row siteconnectiondomain.ExternalRef
	err := r.db.Where("connection_id = ? AND kind = ? AND lookup_key = ?", connectionID, kind, key).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return row.Value, err
}

func (r *Store) ReadDirectOrder(orderNo string) (*procurement.DirectOrderBinding, error) {
	var row siteconnectiondomain.ExternalRef
	err := r.db.Where("kind = ? AND lookup_key = ?", "direct_order", orderNo).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var b misequote.Binding
	if json.Unmarshal([]byte(row.Value), &b) != nil || b.ChildOrderNo() != orderNo || b.Quote.ConnectionID != row.ConnectionID || b.UpstreamSKUID == 0 {
		return nil, errors.New("invalid direct order binding")
	}
	return &procurement.DirectOrderBinding{AutoRefundOnRelease: b.AutoRefundOnRelease, SKU: b.Quote.SKU, TotalMinor: b.Quote.Total, UserID: b.UserID, ProductID: b.ProductID, LocalSKUID: b.SKUID, ConnectionID: row.ConnectionID, SKUID: b.UpstreamSKUID, QuoteID: b.Quote.ID, Currency: b.Quote.Currency, CNYRate: b.Quote.CNYRate}, nil
}
