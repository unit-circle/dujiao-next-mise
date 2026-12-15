package application

import (
	"github.com/dujiao-next/internal/constants"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	contract "github.com/dujiao-next/internal/modules/wallet/withdrawal/contract"
	"github.com/shopspring/decimal"
	"strings"
)

type fundingPool struct{ total, cash decimal.Decimal }

func takeRestrictedFirst(p *fundingPool, amount decimal.Decimal) decimal.Decimal {
	restricted := p.total.Sub(p.cash)
	cash := decimal.Max(decimal.Zero, amount.Sub(restricted))
	p.total = p.total.Sub(amount)
	p.cash = p.cash.Sub(cash)
	return cash
}

// ProvenCash replays the ledger without rewriting historical balances. Ordinary
// spending consumes cash first (the conservative choice); a returned allocation
// restores its provenance. A gift purchase/refund therefore cannot create cash.
// Missing opening funds remain restricted. A broken ledger fails closed.
func ProvenCash(account *walletdomain.Account, rows []walletdomain.Transaction, orders map[uint]contract.FundingOrder, currency string) (decimal.Decimal, error) {
	balance, cash := decimal.Zero, decimal.Zero
	if len(rows) > 0 {
		balance = rows[0].BalanceBefore.Decimal
	} else {
		balance = account.Balance.Decimal
	}
	reserved := map[uint]*fundingPool{}
	refunds := map[uint]*fundingPool{}
	servicePayments := map[string]*fundingPool{}
	holds := map[string]decimal.Decimal{}
	for _, r := range rows {
		amount := r.Amount.Decimal
		if r.UserID != account.UserID || amount.IsNegative() || !amount.Equal(amount.Round(2)) || !r.BalanceBefore.Decimal.Equal(balance) {
			return decimal.Zero, contract.ErrConflict
		}
		before := balance
		id := uint(0)
		if r.OrderID != nil {
			id = *r.OrderID
		}
		if r.Type == "withdraw_paid" && r.Direction == "settlement" {
			key := strings.TrimSuffix(r.Reference, ":paid")
			if !holds[key].Equal(amount) {
				return decimal.Zero, contract.ErrConflict
			}
			delete(holds, key)
		} else if r.Direction == constants.WalletTxnDirectionOut {
			if amount.GreaterThan(balance) {
				return decimal.Zero, contract.ErrConflict
			}
			spentCash := decimal.Min(cash, amount)
			if r.Type == "withdraw_freeze" {
				key := strings.TrimSuffix(r.Reference, ":freeze")
				if !strings.HasSuffix(r.Reference, ":freeze") || amount.GreaterThan(cash) || holds[key].IsPositive() {
					return decimal.Zero, contract.ErrConflict
				}
				holds[key] = amount
				spentCash = amount
			}
			cash = cash.Sub(spentCash)
			balance = balance.Sub(amount)
			if r.Type == "sms_pay" && strings.HasPrefix(r.Reference, "sms:") && strings.HasSuffix(r.Reference, ":pay") {
				key := strings.TrimSuffix(r.Reference, ":pay")
				if servicePayments[key] != nil {
					return decimal.Zero, contract.ErrConflict
				}
				servicePayments[key] = &fundingPool{total: amount, cash: spentCash}
			}
			if r.Type == constants.WalletTxnTypeOrderPay && id > 0 {
				p := reserved[id]
				if p == nil {
					p = &fundingPool{}
					reserved[id] = p
				}
				p.total = p.total.Add(amount)
				p.cash = p.cash.Add(spentCash)
			}
		} else if r.Direction == constants.WalletTxnDirectionIn {
			creditedCash := decimal.Zero
			// A different currency never becomes withdrawable by silently treating its
			// face value as the wallet's currency.
			sameCurrency := strings.EqualFold(strings.TrimSpace(r.Currency), currency)
			switch r.Type {
			case "sms_refund":
				key := strings.TrimSuffix(r.Reference, ":refund")
				if p := servicePayments[key]; p != nil && amount.Equal(p.total) {
					creditedCash = takeRestrictedFirst(p, amount)
					delete(servicePayments, key)
				}
			case constants.WalletTxnTypeRecharge, constants.WalletTxnTypeOrderUnderpaidCredit, "affiliate_transfer":
				if sameCurrency {
					creditedCash = amount
				}
			case constants.WalletTxnTypeOrderRefund:
				if p := reserved[id]; p != nil && amount.LessThanOrEqual(p.total) {
					creditedCash = takeRestrictedFirst(p, amount)
				}
			case constants.WalletTxnTypeAdminRefund:
				order, ok := orders[id]
				if ok && order.PaidAt != nil {
					rootID := id
					if order.ParentID != nil {
						rootID = *order.ParentID
					}
					root, found := orders[rootID]
					if found && root.PaidAt != nil {
						p, initialized := refunds[rootID]
						if !initialized {
							walletPool := reserved[rootID]
							walletTotal, walletCash := decimal.Zero, decimal.Zero
							if walletPool != nil {
								walletTotal, walletCash = walletPool.total, walletPool.cash
							}
							// The wallet allocation and recorded online payment must fully prove
							// the original paid total, including parent/child split orders.
							if walletTotal.Equal(root.WalletPaidAmount.Decimal) && !root.OnlinePaidAmount.Decimal.IsNegative() {
								total := walletTotal.Add(root.OnlinePaidAmount.Decimal)
								if total.Equal(root.TotalAmount.Decimal) {
									p = &fundingPool{total: total, cash: walletCash.Add(root.OnlinePaidAmount.Decimal)}
								}
							}
							refunds[rootID] = p
						}
						if p != nil && amount.LessThanOrEqual(p.total) {
							creditedCash = takeRestrictedFirst(p, amount)
						}
					}
				}
			case "withdraw_release":
				key := strings.TrimSuffix(r.Reference, ":release")
				if !holds[key].Equal(amount) {
					return decimal.Zero, contract.ErrConflict
				}
				delete(holds, key)
				creditedCash = amount
			}
			if !sameCurrency {
				creditedCash = decimal.Zero
			}
			cash = cash.Add(creditedCash)
			balance = balance.Add(amount)
		} else {
			return decimal.Zero, contract.ErrConflict
		}
		if balance.IsNegative() || cash.IsNegative() || cash.GreaterThan(balance) || !r.BalanceAfter.Decimal.Equal(balance) {
			return decimal.Zero, contract.ErrConflict
		}
		if r.Type == "withdraw_paid" && !before.Equal(balance) {
			return decimal.Zero, contract.ErrConflict
		}
	}
	held := decimal.Zero
	for _, amount := range holds {
		held = held.Add(amount)
	}
	if !balance.Equal(account.Balance.Decimal) || !held.Equal(account.FrozenBalance.Decimal) {
		return decimal.Zero, contract.ErrConflict
	}
	return cash.Round(2), nil
}
