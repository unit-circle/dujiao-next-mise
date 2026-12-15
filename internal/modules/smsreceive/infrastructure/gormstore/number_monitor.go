package gormstore

import (
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	"gorm.io/gorm"
)

func (s *Store) AdminNumberOrders(f contract.NumberFilter) (rows []domain.NumberOrder, total int64, counts map[string]int64, err error) {
	rows = []domain.NumberOrder{}
	counts = map[string]int64{}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		q := tx.Model(&domain.NumberOrder{})
		if f.UserID != 0 {
			q = q.Where("user_id = ?", f.UserID)
		}
		if f.Search != "" {
			q = q.Where("id = ? OR provider_id = ? OR commerce_order_no = ? OR phone = ?", f.Search, f.Search, f.Search, f.Search)
		}
		if f.Status != "" {
			q = q.Where("status = ?", f.Status)
		}
		var grouped []struct {
			Status string
			Count  int64
		}
		if e := q.Session(&gorm.Session{}).Select("status, COUNT(*) AS count").Group("status").Scan(&grouped).Error; e != nil {
			return e
		}
		for _, g := range grouped {
			counts[g.Status] = g.Count
			total += g.Count
		}
		return q.Session(&gorm.Session{}).Order("created_at DESC, id DESC").Offset((f.Page - 1) * f.PageSize).Limit(f.PageSize).Find(&rows).Error
	})
	return
}
