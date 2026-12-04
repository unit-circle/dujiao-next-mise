package gormuow

import (
	"context"
	"github.com/dujiao-next/internal/constants"
	affiliatedomain "github.com/dujiao-next/internal/modules/affiliate/domain"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	walletstore "github.com/dujiao-next/internal/modules/wallet/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/contract"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/domain"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"strconv"
	"time"
)

type WalletCreditor interface {
	CreditInTransaction(walletcontract.Transaction, walletcontract.CreditInput) (*walletdomain.Account, *walletdomain.Transaction, error)
}
type Runner struct {
	db     *gorm.DB
	wallet WalletCreditor
}

func New(db *gorm.DB, wallet WalletCreditor) *Runner { return &Runner{db: db, wallet: wallet} }

func availableQuery(db *gorm.DB, uid uint) *gorm.DB {
	return db.Model(&affiliatedomain.Commission{}).
		Joins("JOIN affiliate_profiles ap ON ap.id = affiliate_commissions.affiliate_profile_id AND ap.deleted_at IS NULL").
		Joins("JOIN orders o ON o.id = affiliate_commissions.order_id AND o.deleted_at IS NULL").
		Where("ap.user_id = ? AND ap.status = ? AND affiliate_commissions.status = ? AND affiliate_commissions.withdraw_request_id IS NULL AND affiliate_commissions.deleted_at IS NULL", uid, constants.AffiliateProfileStatusActive, constants.AffiliateCommissionStatusAvailable).
		Where("UPPER(TRIM(o.currency)) = 'CNY' AND o.paid_at IS NOT NULL AND o.status NOT IN ?", []string{constants.OrderStatusCanceled, constants.OrderStatusRefunded}).
		Where("affiliate_commissions.commission_amount > 0 AND COALESCE(affiliate_commissions.wallet_transfer_reference, '') = ''")
}
func (r *Runner) AvailableAmount(ctx context.Context, uid uint) (money.Amount, error) {
	var row struct{ Total decimal.Decimal }
	err := availableQuery(r.db.WithContext(ctx), uid).Select("COALESCE(SUM(affiliate_commissions.commission_amount),0) AS total").Scan(&row).Error
	return money.FromDecimal(row.Total), err
}
func (r *Runner) WithinTransfer(ctx context.Context, uid uint, fn func(contract.Transaction) error) error {
	if r.wallet == nil {
		return contract.ErrConflict
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize retries before any read, including on SQLite. Existing
		// commission withdrawal/refund writers share the subsequent row locks.
		locked := tx.Model(&affiliatedomain.Profile{}).Where("user_id = ? AND status = ? AND deleted_at IS NULL", uid, constants.AffiliateProfileStatusActive).UpdateColumn("updated_at", gorm.Expr("updated_at"))
		if locked.Error != nil {
			return locked.Error
		}
		if locked.RowsAffected != 1 {
			return contract.ErrFunds
		}
		return fn(&transaction{db: tx, wallet: r.wallet, uid: uid})
	})
}

type transaction struct {
	db     *gorm.DB
	wallet WalletCreditor
	uid    uint
}

func (t *transaction) FindRequest(uid uint, key string) (*domain.Receipt, error) {
	if uid != t.uid {
		return nil, contract.ErrForbidden
	}
	var row domain.Receipt
	result := t.db.Where("user_id = ? AND request_id = ?", uid, key).Limit(1).Find(&row)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, nil
	}
	return &row, nil
}
func (t *transaction) Available(uid uint) ([]contract.Candidate, error) {
	if uid != t.uid {
		return nil, contract.ErrForbidden
	}
	var rows []affiliatedomain.Commission
	err := availableQuery(t.db, uid).Select("affiliate_commissions.*").Clauses(clause.Locking{Strength: "UPDATE", Table: clause.Table{Name: "affiliate_commissions"}}).Order("affiliate_commissions.created_at ASC, affiliate_commissions.id ASC").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	result := make([]contract.Candidate, 0, len(rows))
	for _, row := range rows {
		result = append(result, contract.Candidate{ID: row.ID, Amount: row.CommissionAmount})
	}
	return result, nil
}
func (t *transaction) Consume(candidate contract.Candidate, amount money.Amount, reference string, now time.Time) error {
	var row affiliatedomain.Commission
	result := availableQuery(t.db, t.uid).Where("affiliate_commissions.id = ? AND affiliate_commissions.commission_amount = ?", candidate.ID, candidate.Amount).Select("affiliate_commissions.*").Limit(1).Find(&row)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 || !amount.IsPositive() || amount.GreaterThan(row.CommissionAmount.Decimal) {
		return contract.ErrConflict
	}
	remainder := row.CommissionAmount.Sub(amount.Decimal)
	// The source becomes withdrawn with an explicit wallet-transfer reference,
	// preserving existing affiliate totals and preventing a second cashout.
	updated := t.db.Model(&affiliatedomain.Commission{}).Where("id = ? AND status = ? AND withdraw_request_id IS NULL AND commission_amount = ? AND deleted_at IS NULL", row.ID, constants.AffiliateCommissionStatusAvailable, candidate.Amount).
		Updates(map[string]any{"commission_amount": amount, "status": constants.AffiliateCommissionStatusWithdrawn, "wallet_transfer_reference": reference, "updated_at": now})
	if updated.Error != nil {
		return updated.Error
	}
	if updated.RowsAffected != 1 {
		return contract.ErrConflict
	}
	if remainder.IsPositive() {
		remaining := row
		remaining.ID = 0
		remaining.CommissionType = "wtr_" + strconv.FormatUint(uint64(row.ID), 36)
		remaining.CommissionAmount = money.FromDecimal(remainder)
		remaining.UpdatedAt = now
		remaining.AffiliateProfile = affiliatedomain.Profile{}
		remaining.Order = affiliatedomain.OrderReference{}
		remaining.WithdrawRequest = nil
		if err := t.db.Omit(clause.Associations).Create(&remaining).Error; err != nil {
			return err
		}
	}
	return nil
}
func (t *transaction) Credit(uid uint, amount money.Amount, reference string) (*contract.CreditResult, error) {
	if uid != t.uid {
		return nil, contract.ErrForbidden
	}
	var mixed int64
	if err := t.db.Model(&walletdomain.Transaction{}).Where("user_id = ? AND deleted_at IS NULL AND (currency IS NULL OR UPPER(TRIM(currency)) <> 'CNY')", uid).Count(&mixed).Error; err != nil {
		return nil, err
	}
	if mixed != 0 {
		return nil, contract.ErrConflict
	}
	existing, err := walletstore.New(t.db).GetTransactionByReference(reference)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, contract.ErrConflict
	}
	account, txn, err := t.wallet.CreditInTransaction(walletstore.UseTransaction(t.db), walletcontract.CreditInput{UserID: uid, Amount: amount, Currency: "CNY", Type: "affiliate_transfer", Reference: reference, Remark: "佣金转入余额"})
	if err != nil {
		return nil, err
	}
	return &contract.CreditResult{ID: txn.ID, Balance: account.Balance}, nil
}
func (t *transaction) SaveReceipt(row *domain.Receipt) error {
	if row.UserID != t.uid {
		return contract.ErrForbidden
	}
	return t.db.Create(row).Error
}
