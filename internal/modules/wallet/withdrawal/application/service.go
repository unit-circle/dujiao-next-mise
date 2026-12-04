package application

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	contract "github.com/dujiao-next/internal/modules/wallet/withdrawal/contract"
	domain "github.com/dujiao-next/internal/modules/wallet/withdrawal/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Options struct {
	Store     contract.Store
	Policies  contract.PolicyReader
	Contacts  contract.Contacts
	Messenger contract.Messenger
	Secret    []byte
	Now       func() time.Time
}
type Service struct {
	store     contract.Store
	policies  contract.PolicyReader
	contacts  contract.Contacts
	messenger contract.Messenger
	secret    []byte
	now       func() time.Time
}

func New(o Options) *Service {
	if o.Store == nil {
		panic("wallet withdrawal store is nil")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	clock := o.Now
	return &Service{store: o.Store, policies: o.Policies, contacts: o.Contacts, messenger: o.Messenger, secret: append([]byte(nil), o.Secret...), now: func() time.Time { return clock().UTC() }}
}
func (s *Service) policy(ctx context.Context) (contract.Policy, error) {
	if s.policies == nil {
		return DefaultPolicy(), contract.ErrDisabled
	}
	p, err := s.policies.ReadWithdrawalPolicy(ctx)
	if err != nil {
		return p, err
	}
	if !p.Enabled {
		return p, contract.ErrDisabled
	}
	if err = ValidatePolicy(p); err != nil {
		return p, err
	}
	return p, nil
}
func (s *Service) contact(ctx context.Context, uid uint) (contract.Contact, error) {
	if uid == 0 || s.contacts == nil {
		return contract.Contact{}, contract.ErrEmail
	}
	c, err := s.contacts.WalletContact(ctx, uid)
	if err != nil {
		return c, err
	}
	if !c.Active || !c.Verified || strings.TrimSpace(c.Email) == "" {
		return c, contract.ErrEmail
	}
	return c, nil
}
func lockAccount(tx contract.Transaction, uid uint, now time.Time) (*walletdomain.Account, error) {
	account, err := tx.Wallets().GetAccountByUserIDForUpdate(uid)
	if err != nil {
		return nil, err
	}
	if account == nil {
		account = &walletdomain.Account{UserID: uid, CreatedAt: now, UpdatedAt: now}
		err = tx.Wallets().CreateAccount(account)
	}
	return account, err
}
func eligible(repo contract.Repository, a *walletdomain.Account, currency string) (decimal.Decimal, error) {
	rows, err := repo.FundingTransactions(a.UserID)
	if err != nil {
		return decimal.Zero, err
	}
	orders, err := repo.FundingOrders(a.UserID)
	if err != nil {
		return decimal.Zero, err
	}
	return ProvenCash(a, rows, orders, currency)
}

var requestKey = regexp.MustCompile(`^[a-zA-Z0-9_-]{16,64}$`)

func (s *Service) Apply(ctx context.Context, uid uint, input contract.ApplyInput) (*domain.Withdrawal, error) {
	p, err := s.policy(ctx)
	if err != nil {
		return nil, err
	}
	contact, err := s.contact(ctx, uid)
	if err != nil {
		return nil, err
	}
	amount, err := parseMoney(input.Amount)
	if err != nil || !amount.IsPositive() || !requestKey.MatchString(input.RequestID) || !slices.Contains(p.Channels, input.Channel) {
		return nil, contract.ErrInvalid
	}
	minimum, _ := parseMoney(p.MinimumAmount)
	if amount.LessThan(minimum) {
		return nil, contract.ErrInvalid
	}
	input.Recipient = strings.TrimSpace(input.Recipient)
	if len([]rune(input.Recipient)) > 200 || strings.ContainsAny(input.Recipient, "\r\n\x00") {
		return nil, contract.ErrInvalid
	}
	qr := input.Channel == "alipay_qr" || input.Channel == "wechat_qr"
	if qr && input.ReceiptID == 0 || !qr && (input.Recipient == "" || input.ReceiptID != 0) {
		return nil, contract.ErrInvalid
	}
	fixed, _ := parseMoney(p.FeeFixed)
	rate, _ := decimal.NewFromString(p.FeePercent)
	fee := fixed.Add(amount.Mul(rate).Div(decimal.NewFromInt(100))).Round(2)
	if !amount.Sub(fee).IsPositive() {
		return nil, contract.ErrInvalid
	}
	snapshot, hash := policySnapshot(p)
	now := s.now()
	var result *domain.Withdrawal
	err = s.store.WithinWithdrawal(func(tx contract.Transaction) error {
		repo := tx.Withdrawals()
		if _, e := repo.StateForUpdate(uid); e != nil {
			return e
		}
		old, e := repo.FindRequest(uid, input.RequestID)
		if e != nil {
			return e
		}
		if old != nil {
			if !old.Amount.Decimal.Equal(amount) || old.Channel != input.Channel || old.Recipient != input.Recipient || old.ReceiptID != input.ReceiptID {
				return contract.ErrConflict
			}
			result = old
			return nil
		}
		count, e := repo.CountOpen(uid)
		if e != nil {
			return e
		}
		if count >= 20 {
			return contract.ErrRate
		}
		if qr {
			receipt, e := repo.Receipt(input.ReceiptID)
			if e != nil {
				return e
			}
			if receipt == nil || receipt.UserID != uid {
				return contract.ErrNotFound
			}
		}
		a, e := lockAccount(tx, uid, now)
		if e != nil {
			return e
		}
		cash, e := eligible(repo, a, p.Currency)
		if e != nil {
			return e
		}
		if cash.LessThan(amount) {
			return contract.ErrFunds
		}
		row := &domain.Withdrawal{UserID: uid, RequestID: input.RequestID, Status: domain.AwaitingEmail, Amount: money.FromDecimal(amount), Fee: money.FromDecimal(fee), Debit: money.FromDecimal(amount), Payout: money.FromDecimal(amount.Sub(fee)), Currency: p.Currency, Channel: input.Channel, Recipient: input.Recipient, ReceiptID: input.ReceiptID, PolicyHash: hash, PolicyJSON: snapshot, Email: contact.Email, CreatedAt: now, UpdatedAt: now}
		if e = repo.Create(row); e != nil {
			return e
		}
		result = row
		return nil
	})
	return result, err
}
func (s *Service) codeHash(uid, id uint, code string) string {
	h := hmac.New(sha256.New, s.secret)
	fmt.Fprintf(h, "wallet-withdrawal:%d:%d:%s", uid, id, code)
	return hex.EncodeToString(h.Sum(nil))
}
func (s *Service) SendCode(ctx context.Context, uid, id uint) error {
	if _, err := s.policy(ctx); err != nil {
		return err
	}
	c, err := s.contact(ctx, uid)
	if err != nil {
		return err
	}
	if s.messenger == nil || len(s.secret) < 32 {
		return contract.ErrMail
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	now := s.now()
	err = s.store.WithinWithdrawal(func(tx contract.Transaction) error {
		repo := tx.Withdrawals()
		state, e := repo.StateForUpdate(uid)
		if e != nil {
			return e
		}
		row, e := repo.FindForUpdate(id)
		if e != nil {
			return e
		}
		if row == nil || row.UserID != uid {
			return contract.ErrNotFound
		}
		if row.Status != domain.AwaitingEmail {
			return contract.ErrConflict
		}
		if row.Email != c.Email {
			return contract.ErrEmail
		}
		if state.LastCodeSentAt != nil && now.Sub(*state.LastCodeSentAt) < time.Minute {
			return contract.ErrRate
		}
		expires := now.Add(10 * time.Minute)
		row.CodeHash = s.codeHash(uid, id, code)
		row.CodeExpiresAt = &expires
		row.CodeAttempts = 0
		row.EmailSentAt = &now
		row.UpdatedAt = now
		state.LastCodeSentAt = &now
		state.UpdatedAt = now
		if e = repo.Save(row); e != nil {
			return e
		}
		return repo.SaveState(state)
	})
	if err != nil {
		return err
	}
	// SMTP is deliberately outside the transaction; delivery failure never freezes funds.
	if err = s.messenger.SendWalletWithdrawalCode(ctx, uid, c.Email, code, c.Locale); err != nil {
		return contract.ErrMail
	}
	return nil
}
func (s *Service) Confirm(ctx context.Context, uid, id uint, code string) (*domain.Withdrawal, error) {
	p, err := s.policy(ctx)
	if err != nil {
		return nil, err
	}
	c, err := s.contact(ctx, uid)
	if err != nil {
		return nil, err
	}
	if len(s.secret) < 32 {
		return nil, contract.ErrMail
	}
	_, hash := policySnapshot(p)
	now := s.now()
	var result *domain.Withdrawal
	var outcome error
	err = s.store.WithinWithdrawal(func(tx contract.Transaction) error {
		repo := tx.Withdrawals()
		if _, e := repo.StateForUpdate(uid); e != nil {
			return e
		}
		a, e := lockAccount(tx, uid, now)
		if e != nil {
			return e
		}
		row, e := repo.FindForUpdate(id)
		if e != nil {
			return e
		}
		if row == nil || row.UserID != uid {
			return contract.ErrNotFound
		}
		if row.Status == domain.Pending || row.Status == domain.Reviewing || row.Status == domain.Paid {
			result = row
			return nil
		}
		if row.Status != domain.AwaitingEmail {
			return contract.ErrConflict
		}
		if row.Email != c.Email {
			return contract.ErrEmail
		}
		if row.PolicyHash != hash {
			return contract.ErrConflict
		}
		if row.CodeExpiresAt == nil || !row.CodeExpiresAt.After(now) || row.CodeHash == "" || row.CodeAttempts >= 5 {
			return contract.ErrCode
		}
		row.CodeAttempts++
		row.UpdatedAt = now
		if len(code) != 6 || !hmac.Equal([]byte(row.CodeHash), []byte(s.codeHash(uid, id, code))) {
			outcome = contract.ErrCode
			return repo.Save(row)
		}
		cash, e := eligible(repo, a, p.Currency)
		if e != nil {
			return e
		}
		if cash.LessThan(row.Debit.Decimal) {
			return contract.ErrFunds
		}
		before := a.Balance
		a.Balance = money.FromDecimal(a.Balance.Decimal.Sub(row.Debit.Decimal))
		a.FrozenBalance = money.FromDecimal(a.FrozenBalance.Decimal.Add(row.Debit.Decimal))
		a.UpdatedAt = now
		if e = tx.Wallets().UpdateAccount(a); e != nil {
			return e
		}
		if e = tx.Wallets().CreateTransaction(movement(row, a, before, "withdraw_freeze", "out", "freeze", nil, now)); e != nil {
			return e
		}
		row.Status = domain.Pending
		row.ConfirmedAt = &now
		row.CodeHash = ""
		row.CodeExpiresAt = nil
		if e = repo.Save(row); e != nil {
			return e
		}
		result = row
		return nil
	})
	if err == nil {
		err = outcome
	}
	return result, err
}
func movement(r *domain.Withdrawal, a *walletdomain.Account, before money.Amount, kind, direction, suffix string, admin *uint, now time.Time) *walletdomain.Transaction {
	return &walletdomain.Transaction{UserID: r.UserID, OperatorAdminID: admin, Type: kind, Direction: direction, Amount: r.Debit, BalanceBefore: before, BalanceAfter: a.Balance, Currency: r.Currency, Reference: fmt.Sprintf("withdraw:%d:%s", r.ID, suffix), Remark: fmt.Sprintf("withdrawal #%d", r.ID), CreatedAt: now, UpdatedAt: now}
}

func (s *Service) Cancel(ctx context.Context, uid, id uint) (*domain.Withdrawal, error) {
	return s.changeState(ctx, uid, 0, id, contract.ReviewInput{Action: "cancel"})
}
func (s *Service) Review(ctx context.Context, admin, id uint, input contract.ReviewInput) (*domain.Withdrawal, error) {
	if admin == 0 {
		return nil, contract.ErrNotFound
	}
	return s.changeState(ctx, 0, admin, id, input)
}
func (s *Service) changeState(ctx context.Context, uid, admin, id uint, input contract.ReviewInput) (*domain.Withdrawal, error) {
	input.Note = strings.TrimSpace(input.Note)
	input.PayoutReference = strings.TrimSpace(input.PayoutReference)
	if len([]rune(input.Note)) > 500 || len([]rune(input.PayoutReference)) > 200 || strings.ContainsAny(input.PayoutReference, "\r\n\x00") {
		return nil, contract.ErrInvalid
	}
	initial, err := s.store.Find(id)
	if err != nil {
		return nil, err
	}
	if initial == nil || uid > 0 && initial.UserID != uid {
		return nil, contract.ErrNotFound
	}
	owner := initial.UserID
	now := s.now()
	var result *domain.Withdrawal
	err = s.store.WithinWithdrawal(func(tx contract.Transaction) error {
		repo := tx.Withdrawals()
		if _, e := repo.StateForUpdate(owner); e != nil {
			return e
		}
		a, e := lockAccount(tx, owner, now)
		if e != nil {
			return e
		}
		row, e := repo.FindForUpdate(id)
		if e != nil {
			return e
		}
		if row == nil || row.UserID != owner {
			return contract.ErrNotFound
		}
		result = row
		switch input.Action {
		case "cancel":
			if uid == 0 {
				return contract.ErrNotFound
			}
			if row.Status == domain.Canceled {
				return nil
			}
			if row.Status != domain.AwaitingEmail && row.Status != domain.Pending {
				return contract.ErrConflict
			}
			if row.Status == domain.Pending {
				if e = release(tx, row, a, nil, now); e != nil {
					return e
				}
			}
			row.Status = domain.Canceled
		case "lock":
			if row.Status == domain.Reviewing && row.LockedBy == admin {
				return nil
			}
			if row.Status != domain.Pending {
				return contract.ErrConflict
			}
			row.Status = domain.Reviewing
			row.LockedBy = admin
			row.LockedAt = &now
		case "reject":
			if row.Status == domain.Rejected && row.AdminNote == input.Note {
				return nil
			}
			if input.Note == "" || row.Status != domain.Pending && row.Status != domain.Reviewing {
				return contract.ErrConflict
			}
			if row.Status == domain.Reviewing && row.LockedBy != admin {
				return contract.ErrConflict
			}
			if e = release(tx, row, a, &admin, now); e != nil {
				return e
			}
			row.Status = domain.Rejected
			row.SettledBy = admin
			row.SettledAt = &now
			row.AdminNote = input.Note
		case "paid":
			if row.Status == domain.Paid {
				if row.PayoutReference == input.PayoutReference && row.SettledBy == admin {
					return nil
				}
				return contract.ErrConflict
			}
			if row.Status != domain.Reviewing || row.LockedBy != admin || !input.SourceReviewed || input.PayoutReference == "" {
				return contract.ErrConflict
			}
			if a.FrozenBalance.Decimal.LessThan(row.Debit.Decimal) {
				return contract.ErrFunds
			}
			a.FrozenBalance = money.FromDecimal(a.FrozenBalance.Decimal.Sub(row.Debit.Decimal))
			a.UpdatedAt = now
			if e = tx.Wallets().UpdateAccount(a); e != nil {
				return e
			}
			if e = tx.Wallets().CreateTransaction(movement(row, a, a.Balance, "withdraw_paid", "settlement", "paid", &admin, now)); e != nil {
				return e
			}
			row.Status = domain.Paid
			row.PayoutReference = input.PayoutReference
			row.ReviewedSources = true
			row.AdminNote = input.Note
			row.SettledBy = admin
			row.SettledAt = &now
		default:
			return contract.ErrInvalid
		}
		row.CodeHash = ""
		row.CodeExpiresAt = nil
		row.UpdatedAt = now
		return repo.Save(row)
	})
	return result, err
}
func release(tx contract.Transaction, r *domain.Withdrawal, a *walletdomain.Account, admin *uint, now time.Time) error {
	if a.FrozenBalance.Decimal.LessThan(r.Debit.Decimal) {
		return contract.ErrFunds
	}
	before := a.Balance
	a.FrozenBalance = money.FromDecimal(a.FrozenBalance.Decimal.Sub(r.Debit.Decimal))
	a.Balance = money.FromDecimal(a.Balance.Decimal.Add(r.Debit.Decimal))
	a.UpdatedAt = now
	if err := tx.Wallets().UpdateAccount(a); err != nil {
		return err
	}
	return tx.Wallets().CreateTransaction(movement(r, a, before, "withdraw_release", "in", "release", admin, now))
}
