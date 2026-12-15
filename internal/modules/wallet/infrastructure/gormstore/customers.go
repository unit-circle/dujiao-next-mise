package gormstore

import (
	"github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// Stream decimal balances rather than SUM into float64 (SQLite NUMERIC).
// The count, total and paginated rows use one consistent read snapshot.
func (s *Store) PositiveBalanceCustomers(page, size int) (*contract.BalanceCustomers, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	result := &contract.BalanceCustomers{Items: []contract.BalanceCustomer{}, Balance: money.FromDecimal(decimal.Zero)}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		rows, err := tx.Model(&domain.Account{}).Select("user_id, balance, frozen_balance").Where("balance > 0 AND deleted_at IS NULL").Order("balance DESC, user_id ASC").Rows()
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var row contract.BalanceCustomer
			if err = rows.Scan(&row.UserID, &row.Balance, &row.FrozenBalance); err != nil {
				return err
			}
			result.Balance = money.FromDecimal(result.Balance.Decimal.Add(row.Balance.Decimal))
			if result.Count >= int64((page-1)*size) && len(result.Items) < size {
				result.Items = append(result.Items, row)
			}
			result.Count++
		}
		return rows.Err()
	})
	return result, err
}
