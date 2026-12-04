package application

import (
	"bytes"
	"context"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	contract "github.com/dujiao-next/internal/modules/wallet/withdrawal/contract"
	domain "github.com/dujiao-next/internal/modules/wallet/withdrawal/domain"
	"github.com/dujiao-next/internal/shared/money"
	"image"
	_ "image/jpeg"
	"image/png"
	"time"
)

func (s *Service) Summary(ctx context.Context, uid uint) (*contract.Summary, error) {
	if uid == 0 {
		return nil, contract.ErrNotFound
	}
	p := DefaultPolicy()
	if s.policies != nil {
		var err error
		p, err = s.policies.ReadWithdrawalPolicy(ctx)
		if err != nil {
			return nil, err
		}
	}
	// Invalid settings must never advertise an enabled feature.
	if ValidatePolicy(p) != nil {
		p.Enabled = false
	}
	result := &contract.Summary{Policy: p}
	err := s.store.WithinWithdrawal(func(tx contract.Transaction) error {
		a, err := tx.Wallets().GetAccountByUserIDForUpdate(uid)
		if err != nil {
			return err
		}
		if a == nil {
			a = &walletdomain.Account{UserID: uid}
		}
		result.Available = a.Balance
		result.Frozen = a.FrozenBalance
		result.Total = money.FromDecimal(a.Balance.Decimal.Add(a.FrozenBalance.Decimal))
		cash, err := eligible(tx.Withdrawals(), a, "CNY")
		if err == nil {
			result.SourcesVerified = true
			result.Withdrawable = money.FromDecimal(cash)
		} else if err != contract.ErrConflict {
			return err
		}
		return nil
	})
	return result, err
}
func (s *Service) UserList(ctx context.Context, uid uint, page, size int) (*contract.ListResult, error) {
	if uid == 0 {
		return nil, contract.ErrNotFound
	}
	rows, total, err := s.store.List(uid, page, size)
	if err != nil {
		return nil, err
	}
	summary, err := s.Summary(ctx, uid)
	return &contract.ListResult{Items: rows, Total: total, Summary: summary}, err
}
func (s *Service) AdminList(ctx context.Context, admin uint, page, size int) (*contract.ListResult, error) {
	if admin == 0 {
		return nil, contract.ErrNotFound
	}
	rows, total, err := s.store.List(0, page, size)
	return &contract.ListResult{Items: rows, Total: total}, err
}

const MaxReceiptBytes = 2 * 1024 * 1024

func (s *Service) UploadReceipt(ctx context.Context, uid uint, raw []byte) (*domain.Receipt, error) {
	if uid == 0 {
		return nil, contract.ErrNotFound
	}
	if _, err := s.policy(ctx); err != nil {
		return nil, err
	}
	if len(raw) == 0 || len(raw) > MaxReceiptBytes {
		return nil, contract.ErrInvalid
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 || int64(cfg.Width)*int64(cfg.Height) > 8388608 {
		return nil, contract.ErrInvalid
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, contract.ErrInvalid
	}
	var normalized bytes.Buffer
	if err = png.Encode(&normalized, decoded); err != nil {
		return nil, err
	}
	if normalized.Len() > MaxReceiptBytes {
		return nil, contract.ErrInvalid
	}
	now := s.now()
	row := &domain.Receipt{UserID: uid, Content: normalized.Bytes(), MIME: "image/png", CreatedAt: now}
	err = s.store.WithinWithdrawal(func(tx contract.Transaction) error {
		repo := tx.Withdrawals()
		if _, e := repo.StateForUpdate(uid); e != nil {
			return e
		}
		count, e := repo.CountReceipts(uid, now.Add(-24*time.Hour))
		if e != nil {
			return e
		}
		if count >= 10 {
			return contract.ErrRate
		}
		return repo.CreateReceipt(row)
	})
	return row, err
}
func (s *Service) UserReceipt(ctx context.Context, uid, id uint) (*domain.Receipt, error) {
	if uid == 0 {
		return nil, contract.ErrNotFound
	}
	r, err := s.store.Receipt(id)
	if err != nil {
		return nil, err
	}
	if r == nil || r.UserID != uid {
		return nil, contract.ErrNotFound
	}
	return r, nil
}
func (s *Service) AdminReceipt(ctx context.Context, admin, id uint) (*domain.Receipt, error) {
	if admin == 0 {
		return nil, contract.ErrNotFound
	}
	r, err := s.store.Receipt(id)
	if err == nil && r == nil {
		err = contract.ErrNotFound
	}
	return r, err
}
