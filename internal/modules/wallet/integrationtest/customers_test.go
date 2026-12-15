package integrationtest

import (
	"github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/modules/wallet/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"path/filepath"
	"testing"
	"time"
)

func TestPositiveWalletCustomersExcludesZeroNegativeDeletedAndFrozenOnly(t *testing.T) {
	db, e := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "customers.db")), &gorm.Config{})
	if e != nil {
		t.Fatal(e)
	}
	sql, _ := db.DB()
	defer sql.Close()
	if e = db.AutoMigrate(&domain.Account{}); e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	for i, v := range []string{"0.10", "0.20", "0", "-1", "99", "0"} {
		a := domain.Account{UserID: uint(i + 1), Balance: money.FromDecimal(decimal.RequireFromString(v))}
		if i == 4 {
			a.DeletedAt = &now
		}
		if i == 5 {
			a.FrozenBalance = money.FromDecimal(decimal.NewFromInt(50))
		}
		if e = db.Create(&a).Error; e != nil {
			t.Fatal(e)
		}
	}
	s := gormstore.New(db)
	v, e := s.PositiveBalanceCustomers(1, 1)
	if e != nil || v.Count != 2 || v.Balance.Decimal.StringFixed(2) != "0.30" || len(v.Items) != 1 || v.Items[0].UserID != 2 {
		t.Fatal(v, e)
	}
	v, e = s.PositiveBalanceCustomers(2, 1)
	if e != nil || v.Count != 2 || v.Balance.Decimal.StringFixed(2) != "0.30" || len(v.Items) != 1 || v.Items[0].UserID != 1 {
		t.Fatal(v, e)
	}
}
