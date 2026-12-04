package application

import (
	"context"
	"fmt"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/contract"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/domain"
	"github.com/shopspring/decimal"
	"regexp"
	"time"
)

type Service struct {
	runner contract.Runner
	auth   contract.Authorizer
}

func New(runner contract.Runner, auth contract.Authorizer) *Service {
	return &Service{runner: runner, auth: auth}
}

var requestID = regexp.MustCompile(`^[a-zA-Z0-9_-]{16,64}$`)
var amountPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,11})(\.[0-9]{1,2})?$`)

func (s *Service) authorize(ctx context.Context, actor contract.Actor, sensitive bool) error {
	if actor.UserID == 0 || actor.ResellerID != 0 || s.auth == nil || s.runner == nil {
		return contract.ErrForbidden
	}
	return s.auth.AuthorizeCommissionTransfer(ctx, actor, sensitive)
}
func (s *Service) Summary(ctx context.Context, actor contract.Actor) (*contract.Summary, error) {
	if err := s.authorize(ctx, actor, false); err != nil {
		return nil, err
	}
	amount, err := s.runner.AvailableAmount(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	return &contract.Summary{AvailableAmount: amount, Currency: "CNY"}, nil
}
func (s *Service) Transfer(ctx context.Context, actor contract.Actor, input contract.Input) (*domain.Receipt, error) {
	if err := s.authorize(ctx, actor, true); err != nil {
		return nil, err
	}
	if !requestID.MatchString(input.RequestID) {
		return nil, contract.ErrInvalid
	}
	requested := decimal.Zero
	canonical := ""
	if input.Amount != "" {
		if !amountPattern.MatchString(input.Amount) {
			return nil, contract.ErrInvalid
		}
		var err error
		requested, err = decimal.NewFromString(input.Amount)
		if err != nil || !requested.IsPositive() {
			return nil, contract.ErrInvalid
		}
		canonical = requested.StringFixed(2)
	}
	var result *domain.Receipt
	err := s.runner.WithinTransfer(ctx, actor.UserID, func(tx contract.Transaction) error {
		previous, err := tx.FindRequest(actor.UserID, input.RequestID)
		if err != nil {
			return err
		}
		if previous != nil {
			if previous.RequestAmount != canonical || previous.Currency != "CNY" {
				return contract.ErrConflict
			}
			result = previous
			return nil
		}
		rows, err := tx.Available(actor.UserID)
		if err != nil {
			return err
		}
		available := decimal.Zero
		for _, row := range rows {
			available = available.Add(row.Amount.Decimal)
		}
		amount := requested
		if canonical == "" {
			amount = available
		}
		if !amount.IsPositive() || amount.GreaterThan(available) {
			return contract.ErrFunds
		}
		reference := fmt.Sprintf("affiliate-transfer:%d:%s", actor.UserID, input.RequestID)
		now := time.Now()
		remaining := amount
		for _, row := range rows {
			if !remaining.IsPositive() {
				break
			}
			take := decimal.Min(remaining, row.Amount.Decimal)
			if !take.IsPositive() {
				continue
			}
			if err = tx.Consume(row, money.FromDecimal(take), reference, now); err != nil {
				return err
			}
			remaining = remaining.Sub(take)
		}
		if !remaining.IsZero() {
			return contract.ErrFunds
		}
		credit, err := tx.Credit(actor.UserID, money.FromDecimal(amount), reference)
		if err != nil {
			return err
		}
		result = &domain.Receipt{UserID: actor.UserID, RequestID: input.RequestID, RequestAmount: canonical, Amount: money.FromDecimal(amount), Currency: "CNY", Balance: credit.Balance, Reference: reference, WalletTransactionID: credit.ID, CreatedAt: now}
		return tx.SaveReceipt(result)
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
