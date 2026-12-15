package integrationtest

import (
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	app "github.com/dujiao-next/internal/modules/wallet/withdrawal/application"
	contract "github.com/dujiao-next/internal/modules/wallet/withdrawal/contract"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"testing"
	"time"
)

type ledger struct {
	rows    []walletdomain.Transaction
	balance decimal.Decimal
}

func (l *ledger) add(kind, direction, value string, order uint) {
	amount := decimal.RequireFromString(value)
	before := l.balance
	if direction == "in" {
		l.balance = l.balance.Add(amount)
	} else {
		l.balance = l.balance.Sub(amount)
	}
	var id *uint
	if order > 0 {
		id = &order
	}
	l.rows = append(l.rows, walletdomain.Transaction{UserID: 1, Type: kind, Direction: direction, Amount: money.FromDecimal(amount), BalanceBefore: money.FromDecimal(before), BalanceAfter: money.FromDecimal(l.balance), OrderID: id, Currency: "CNY"})
}
func (l *ledger) check(t *testing.T, want string, orders map[uint]contract.FundingOrder) {
	t.Helper()
	cash, err := app.ProvenCash(&walletdomain.Account{UserID: 1, Balance: money.FromDecimal(l.balance)}, l.rows, orders, "CNY")
	if err != nil || cash.StringFixed(2) != want {
		t.Fatalf("cash=%s want=%s err=%v", cash, want, err)
	}
}
func TestFundingGiftPurchaseRefundCannotBecomeCash(t *testing.T) {
	now := time.Now()
	l := &ledger{}
	l.add("gift_card_redeem", "in", "100", 0)
	l.add("order_pay", "out", "100", 10)
	l.add("admin_refund", "in", "100", 10)
	orders := map[uint]contract.FundingOrder{10: {ID: 10, TotalAmount: amt("100"), WalletPaidAmount: amt("100"), OnlinePaidAmount: amt("0"), PaidAt: &now}}
	l.check(t, "0.00", orders)
	l.add("order_pay", "out", "100", 11)
	l.add("order_refund", "in", "100", 11)
	l.check(t, "0.00", orders)
}
func TestFundingMixedPaymentPartialRefundConservativelyRestoresSources(t *testing.T) {
	now := time.Now()
	l := &ledger{}
	l.add("recharge", "in", "20", 0)
	l.add("gift_card_redeem", "in", "80", 0)
	l.add("order_pay", "out", "100", 10)
	orders := map[uint]contract.FundingOrder{10: {ID: 10, TotalAmount: amt("150"), WalletPaidAmount: amt("100"), OnlinePaidAmount: amt("50"), PaidAt: &now}}
	l.add("admin_refund", "in", "50", 10)
	l.check(t, "0.00", orders)
	l.add("admin_refund", "in", "50", 10)
	l.check(t, "20.00", orders)
	l.add("admin_refund", "in", "50", 10)
	l.check(t, "70.00", orders)
}
func TestFundingParentChildRefundSharesOriginalPaymentPool(t *testing.T) {
	now := time.Now()
	parent := uint(10)
	l := &ledger{}
	l.add("gift_card_redeem", "in", "100", 0)
	l.add("order_pay", "out", "100", 10)
	orders := map[uint]contract.FundingOrder{10: {ID: 10, TotalAmount: amt("150"), WalletPaidAmount: amt("100"), OnlinePaidAmount: amt("50"), PaidAt: &now}, 11: {ID: 11, ParentID: &parent, PaidAt: &now}, 12: {ID: 12, ParentID: &parent, PaidAt: &now}}
	l.add("admin_refund", "in", "75", 11)
	l.check(t, "0.00", orders)
	l.add("admin_refund", "in", "75", 12)
	l.check(t, "50.00", orders)
}
func TestFundingUnknownHistoryAndLedgerTamperingFailClosed(t *testing.T) {
	a := &walletdomain.Account{UserID: 1, Balance: amt("100")}
	cash, err := app.ProvenCash(a, nil, nil, "CNY")
	if err != nil || !cash.IsZero() {
		t.Fatal(cash, err)
	}
	l := &ledger{balance: decimal.NewFromInt(100)}
	l.add("recharge", "in", "40", 0)
	l.add("admin_adjust", "in", "20", 0)
	l.add("order_pay", "out", "10", 1)
	l.check(t, "30.00", nil)
	l.rows[1].BalanceBefore = amt("999")
	if _, err = app.ProvenCash(&walletdomain.Account{UserID: 1, Balance: money.FromDecimal(l.balance)}, l.rows, nil, "CNY"); err == nil {
		t.Fatal("broken history accepted")
	}
}
func TestFundingCashRefundRequiresOriginalPaymentEvidence(t *testing.T) {
	now := time.Now()
	l := &ledger{}
	l.add("admin_refund", "in", "50", 2)
	l.check(t, "0.00", nil)
	l.check(t, "50.00", map[uint]contract.FundingOrder{2: {ID: 2, TotalAmount: amt("50"), OnlinePaidAmount: amt("50"), PaidAt: &now}})
	l.rows[0].Currency = "USD"
	l.check(t, "0.00", map[uint]contract.FundingOrder{2: {ID: 2, TotalAmount: amt("50"), OnlinePaidAmount: amt("50"), PaidAt: &now}})
}

func TestSMSRefundRestoresOriginalCashWithoutConvertingGifts(t *testing.T) {
	l := &ledger{}
	l.add("recharge", "in", "20", 0)
	l.add("gift_card_redeem", "in", "80", 0)
	l.add("sms_pay", "out", "50", 0)
	l.rows[len(l.rows)-1].Reference = "sms:test:pay"
	l.check(t, "0.00", nil)
	l.add("sms_refund", "in", "50", 0)
	l.rows[len(l.rows)-1].Reference = "sms:test:refund"
	l.check(t, "20.00", nil)
	l.add("sms_refund", "in", "50", 0)
	l.rows[len(l.rows)-1].Reference = "sms:unrelated:refund"
	l.check(t, "20.00", nil)
}
