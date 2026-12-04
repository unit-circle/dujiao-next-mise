package gormuow_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/dujiao-next/internal/constants"
	affiliateapp "github.com/dujiao-next/internal/modules/affiliate/application"
	affiliatedomain "github.com/dujiao-next/internal/modules/affiliate/domain"
	affiliatestore "github.com/dujiao-next/internal/modules/affiliate/infrastructure/gormstore"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	sessioncontract "github.com/dujiao-next/internal/modules/identity/userauth/session/contract"
	settingsintegration "github.com/dujiao-next/internal/modules/settings/schema/integration"
	walletapp "github.com/dujiao-next/internal/modules/wallet/application"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	walletstore "github.com/dujiao-next/internal/modules/wallet/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/application"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/contract"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/domain"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/infrastructure/gormuow"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"sync"
	"testing"
	"time"
)

type evidenceOrder struct {
	ID        uint `gorm:"primaryKey"`
	OrderNo   string
	Currency  string
	Status    string
	PaidAt    *time.Time
	DeletedAt *time.Time
}

func (evidenceOrder) TableName() string { return "orders" }

type authStub struct{}

func (authStub) AuthorizeCommissionTransfer(_ context.Context, a contract.Actor, sensitive bool) error {
	if a.Token == "stale" && sensitive {
		return sessioncontract.ErrRecentAuthentication
	}
	if a.Token != "synthetic" && a.Token != "stale" {
		return contract.ErrForbidden
	}
	return nil
}

type fixture struct {
	db      *gorm.DB
	service *application.Service
	wallet  *walletapp.Service
	profile affiliatedomain.Profile
}

func fixtureNew(t *testing.T) *fixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:commission_transfer_%d?mode=memory&cache=shared", time.Now().UnixNano())), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&userdomain.User{}, &evidenceOrder{}, &affiliatedomain.Profile{}, &affiliatedomain.Commission{}, &affiliatedomain.WithdrawRequest{}, &walletdomain.Account{}, &walletdomain.Transaction{}, &domain.Receipt{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	user := userdomain.User{ID: 1, Email: "commission@example.test", Status: constants.UserStatusActive}
	require.NoError(t, db.Create(&user).Error)
	profile := affiliatedomain.Profile{UserID: 1, AffiliateCode: "TESTXFER", Status: constants.AffiliateProfileStatusActive}
	require.NoError(t, db.Create(&profile).Error)
	store := walletstore.New(db)
	wallet := walletapp.NewService(walletapp.Options{Repository: store, Transactions: store})
	return &fixture{db: db, service: application.New(gormuow.New(db, wallet), authStub{}), wallet: wallet, profile: profile}
}
func amt(s string) money.Amount { return money.FromDecimal(decimal.RequireFromString(s)) }
func (f *fixture) add(t *testing.T, amount, currency, status string, bound bool) *affiliatedomain.Commission {
	t.Helper()
	now := time.Now()
	order := evidenceOrder{OrderNo: fmt.Sprintf("fixture-%d", now.UnixNano()), Currency: currency, Status: constants.OrderStatusCompleted, PaidAt: &now}
	require.NoError(t, f.db.Create(&order).Error)
	row := &affiliatedomain.Commission{AffiliateProfileID: f.profile.ID, OrderID: order.ID, CommissionType: "order", CommissionAmount: amt(amount), Status: status, AvailableAt: &now, CreatedAt: now, UpdatedAt: now}
	if bound {
		request := affiliatedomain.WithdrawRequest{AffiliateProfileID: f.profile.ID, Amount: amt(amount), Channel: "alipay", Account: "synthetic", Status: constants.AffiliateWithdrawStatusPendingReview}
		require.NoError(t, f.db.Create(&request).Error)
		row.WithdrawRequestID = &request.ID
	}
	require.NoError(t, f.db.Create(row).Error)
	return row
}
func actor() contract.Actor { return contract.Actor{UserID: 1, Token: "synthetic"} }
func (f *fixture) transfer(key, amount string) (*domain.Receipt, error) {
	return f.service.Transfer(context.Background(), actor(), contract.Input{RequestID: key, Amount: amount})
}
func (f *fixture) balance(t *testing.T, want string) {
	t.Helper()
	account, err := walletstore.New(f.db).GetAccountByUserID(1)
	require.NoError(t, err)
	if account == nil {
		require.Equal(t, "0.00", want)
	} else {
		require.Equal(t, want, account.Balance.String())
	}
}
func (f *fixture) available(t *testing.T, want string) {
	t.Helper()
	summary, err := f.service.Summary(context.Background(), actor())
	require.NoError(t, err)
	require.Equal(t, "CNY", summary.Currency)
	require.Equal(t, want, summary.AvailableAmount.String())
}

func TestCommissionTransferPartialFIFOIdempotencyAndTotals(t *testing.T) {
	f := fixtureNew(t)
	first := f.add(t, "10", "CNY", constants.AffiliateCommissionStatusAvailable, false)
	second := f.add(t, "20", "CNY", constants.AffiliateCommissionStatusAvailable, false)
	f.add(t, "7", "CNY", constants.AffiliateCommissionStatusPendingConfirm, false)
	f.add(t, "8", "CNY", constants.AffiliateCommissionStatusAvailable, true)
	f.available(t, "30.00")
	result, err := f.transfer("transfer_partial_01", "15")
	require.NoError(t, err)
	require.Equal(t, "15.00", result.Amount.String())
	f.balance(t, "15.00")
	f.available(t, "15.00")
	for id, want := range map[uint]string{first.ID: "10.00", second.ID: "5.00"} {
		var row affiliatedomain.Commission
		require.NoError(t, f.db.First(&row, id).Error)
		require.Equal(t, constants.AffiliateCommissionStatusWithdrawn, row.Status)
		require.Equal(t, result.Reference, row.WalletTransferReference)
		require.Equal(t, want, row.CommissionAmount.String())
	}
	paid, err := affiliatestore.New(f.db).SumCommissionByProfile(f.profile.ID, []string{constants.AffiliateCommissionStatusWithdrawn}, false)
	require.NoError(t, err)
	require.True(t, paid.Equal(decimal.NewFromInt(15)))
	duplicate, err := f.transfer("transfer_partial_01", "15.00")
	require.NoError(t, err)
	require.Equal(t, result.ID, duplicate.ID)
	_, err = f.transfer("transfer_partial_01", "16")
	require.ErrorIs(t, err, contract.ErrConflict)
	_, err = f.transfer("transfer_partial_01", "")
	require.ErrorIs(t, err, contract.ErrConflict)
	f.balance(t, "15.00")
	f.available(t, "15.00")
	var count int64
	require.NoError(t, f.db.Model(&walletdomain.Transaction{}).Count(&count).Error)
	require.Equal(t, int64(1), count)
}

func TestCommissionTransferAllRetryDoesNotClaimNewEarnings(t *testing.T) {
	f := fixtureNew(t)
	f.add(t, "30", "CNY", constants.AffiliateCommissionStatusAvailable, false)
	first, err := f.transfer("transfer_all_0001", "")
	require.NoError(t, err)
	f.available(t, "0.00")
	f.add(t, "9", "CNY", constants.AffiliateCommissionStatusAvailable, false)
	again, err := f.transfer("transfer_all_0001", "")
	require.NoError(t, err)
	require.Equal(t, first.ID, again.ID)
	f.balance(t, "30.00")
	f.available(t, "9.00")
}

func TestCommissionTransferOnlySettledPaidCNYAndMainOwner(t *testing.T) {
	f := fixtureNew(t)
	f.add(t, "10", "CNY", constants.AffiliateCommissionStatusAvailable, false)
	f.add(t, "50", "USD", constants.AffiliateCommissionStatusAvailable, false)
	unpaid := f.add(t, "20", "CNY", constants.AffiliateCommissionStatusAvailable, false)
	require.NoError(t, f.db.Model(&evidenceOrder{}).Where("id = ?", unpaid.OrderID).Update("paid_at", nil).Error)
	refunded := f.add(t, "30", "CNY", constants.AffiliateCommissionStatusAvailable, false)
	require.NoError(t, f.db.Model(&evidenceOrder{}).Where("id = ?", refunded.OrderID).Update("status", constants.OrderStatusRefunded).Error)
	f.add(t, "5", "", constants.AffiliateCommissionStatusAvailable, false)
	f.available(t, "10.00")
	_, err := f.service.Transfer(context.Background(), contract.Actor{UserID: 1, ResellerID: 42, Token: "synthetic"}, contract.Input{RequestID: "transfer_scope_01"})
	require.ErrorIs(t, err, contract.ErrForbidden)
	_, err = f.service.Transfer(context.Background(), contract.Actor{UserID: 1, Token: "stale"}, contract.Input{RequestID: "transfer_scope_01"})
	require.ErrorIs(t, err, sessioncontract.ErrRecentAuthentication)
	_, err = f.service.Transfer(context.Background(), contract.Actor{UserID: 2, Token: "synthetic"}, contract.Input{RequestID: "transfer_scope_01"})
	require.ErrorIs(t, err, contract.ErrFunds)
	for _, amount := range []string{"0", "-1", "1.001", "1e2", "NaN", "9999999999999", " 1", "11"} {
		_, err = f.transfer("transfer_invalid_1", amount)
		require.Error(t, err)
	}
	f.balance(t, "0.00")
	f.available(t, "10.00")
}

func TestCommissionTransferConcurrentRequestsCannotDoubleCredit(t *testing.T) {
	f := fixtureNew(t)
	f.add(t, "20", "CNY", constants.AffiliateCommissionStatusAvailable, false)
	var wg sync.WaitGroup
	errorsCh := make(chan error, 12)
	for range 12 {
		wg.Go(func() { _, err := f.transfer("transfer_concurrent_01", "15"); errorsCh <- err })
	}
	wg.Wait()
	close(errorsCh)
	for err := range errorsCh {
		require.NoError(t, err)
	}
	f.balance(t, "15.00")
	f.available(t, "5.00")
	_, err := f.transfer("transfer_concurrent_02", "15")
	require.ErrorIs(t, err, contract.ErrFunds)
	var count int64
	require.NoError(t, f.db.Model(&domain.Receipt{}).Count(&count).Error)
	require.Equal(t, int64(1), count)
}

type failedCredit struct{}

func (failedCredit) CreditInTransaction(walletcontract.Transaction, walletcontract.CreditInput) (*walletdomain.Account, *walletdomain.Transaction, error) {
	return nil, nil, errors.New("synthetic wallet failure")
}
func TestCommissionTransferWalletFailureRollsBackSplitAndSource(t *testing.T) {
	f := fixtureNew(t)
	original := f.add(t, "20", "CNY", constants.AffiliateCommissionStatusAvailable, false)
	service := application.New(gormuow.New(f.db, failedCredit{}), authStub{})
	_, err := service.Transfer(context.Background(), actor(), contract.Input{RequestID: "transfer_rollback_1", Amount: "5"})
	require.Error(t, err)
	f.balance(t, "0.00")
	f.available(t, "20.00")
	var rows []affiliatedomain.Commission
	require.NoError(t, f.db.Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, original.ID, rows[0].ID)
	require.Empty(t, rows[0].WalletTransferReference)
	var count int64
	require.NoError(t, f.db.Model(&domain.Receipt{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestCommissionTransferRejectsMixedWalletAndOrphanLedgerReference(t *testing.T) {
	for _, kind := range []string{"mixed", "orphan"} {
		t.Run(kind, func(t *testing.T) {
			f := fixtureNew(t)
			f.add(t, "20", "CNY", constants.AffiliateCommissionStatusAvailable, false)
			currency, reference := "USD", "fixture-funding"
			if kind == "orphan" {
				currency = "CNY"
				reference = "affiliate-transfer:1:transfer_conflict_1"
			}
			require.NoError(t, walletstore.New(f.db).WithinTransaction(func(tx walletcontract.Transaction) error {
				_, _, err := f.wallet.CreditInTransaction(tx, walletcontract.CreditInput{UserID: 1, Amount: amt("3"), Currency: currency, Reference: reference, Type: "recharge"})
				return err
			}))
			_, err := f.transfer("transfer_conflict_1", "10")
			require.ErrorIs(t, err, contract.ErrConflict)
			f.balance(t, "3.00")
			f.available(t, "20.00")
		})
	}
}

type affiliateSettings struct{}

func (affiliateSettings) GetAffiliateSetting() (settingsintegration.AffiliateSetting, error) {
	return settingsintegration.AffiliateSetting{Enabled: true, MinWithdrawAmount: 1, WithdrawChannels: []string{"alipay"}}, nil
}
func TestCommissionTransferAndExistingAffiliateWithdrawalCannotPayTwice(t *testing.T) {
	f := fixtureNew(t)
	f.add(t, "40", "CNY", constants.AffiliateCommissionStatusAvailable, false)
	legacy := affiliateapp.NewService(affiliatestore.New(f.db), nil, nil, nil, nil, affiliateSettings{})
	request, err := legacy.ApplyWithdraw(1, affiliateapp.WithdrawApplyInput{Amount: decimal.NewFromInt(10), Channel: "alipay", Account: "synthetic"})
	require.NoError(t, err)
	require.NotNil(t, request)
	f.available(t, "30.00")
	transfer, err := f.transfer("transfer_existing_01", "")
	require.NoError(t, err)
	require.Equal(t, "30.00", transfer.Amount.String())
	_, err = legacy.ApplyWithdraw(1, affiliateapp.WithdrawApplyInput{Amount: decimal.NewFromInt(1), Channel: "alipay", Account: "synthetic"})
	require.ErrorIs(t, err, affiliateapp.ErrWithdrawInsufficient)
	f.balance(t, "30.00")
	f.available(t, "0.00")
	var reserved []affiliatedomain.Commission
	require.NoError(t, f.db.Where("withdraw_request_id = ?", request.ID).Find(&reserved).Error)
	require.Len(t, reserved, 1)
	require.Empty(t, reserved[0].WalletTransferReference)
	require.Equal(t, "10.00", reserved[0].CommissionAmount.String())
}
