package application

import (
	"context"
	"errors"
	"github.com/dujiao-next/internal/logger"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"github.com/shopspring/decimal"
	"strings"
	"time"
)

type ReviewStore interface {
	ReleaseReviewed(d.FundingOrder, uint) error
	CompareReviewIssue(d.FundingOrder, string) error
}

type ReviewGateway interface {
	MatchesActiveSupplier(string) bool
	CashierClosed(context.Context, string) (bool, error)
	HasAmountSince(context.Context, time.Time, decimal.Decimal, decimal.Decimal) (bool, error)
	WithdrawalReceipt(context.Context, string) (*d.WithdrawalReceipt, error)
	TopupStatus(context.Context, string) (string, error)
	WithdrawalPermission(context.Context) string
}

type ManualReview struct {
	Store   ReviewStore
	Gateway ReviewGateway
}

func (s ManualReview) afterLookup(ctx context.Context, p d.FundingPolicy, row d.FundingOrder, topup string) (string, error) {
	if row.Automatic || row.State != "submitting" || row.WithdrawalID != "" || row.Slot == nil || row.Expires.IsZero() || time.Now().Before(row.Expires) || row.CreatedAt.IsZero() || row.SupplierID == "" || row.TradeID == "" || !s.Gateway.MatchesActiveSupplier(p.SupplierKeyHash) {
		return "review_pending", nil
	}
	if topup != "WINDOW_CLOSED" && topup != "PENDING" {
		return "review_pending", nil
	}
	closed, err := s.Gateway.CashierClosed(ctx, row.TradeID)
	if err != nil {
		return "", err
	}
	if !closed {
		return "review_pending", nil
	}
	net, e := d.ParseAmount(row.Net, 6)
	if e != nil {
		return "", e
	}
	fee, e := decimal.NewFromString(row.Fee)
	if e != nil || fee.IsNegative() {
		return "", errors.New("invalid withdrawal fee")
	}
	match, err := s.Gateway.HasAmountSince(ctx, row.CreatedAt, net, fee)
	if err != nil {
		return "", err
	}
	if match {
		return "review_match", nil
	}
	return "review_available", nil
}

func (s ManualReview) Finish(ctx context.Context, p d.FundingPolicy, row d.FundingOrder) (map[string]string, error) {
	// Do not enable a new automatic withdrawal as a side effect of releasing a manual order.
	if p.Enabled {
		return map[string]string{"review": "review_disable_auto"}, nil
	}
	receipt, err := s.Gateway.WithdrawalReceipt(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	if receipt != nil {
		return map[string]string{"review": "review_match"}, nil
	}
	status, err := s.Gateway.TopupStatus(ctx, row.SupplierID)
	if err != nil {
		return nil, err
	}
	decision, err := s.afterLookup(ctx, p, row, status)
	if err != nil {
		return nil, err
	}
	if decision != "review_available" {
		return map[string]string{"review": decision}, nil
	}
	if err := s.Store.ReleaseReviewed(row, p.Revision); err != nil {
		return nil, err
	}
	return map[string]string{"review": "review_closed"}, nil
}

func (s ManualReview) Record(ctx context.Context, p d.FundingPolicy, row d.FundingOrder, status string) error {
	decision, err := s.afterLookup(ctx, p, row, status)
	if err != nil {
		return err
	}
	if row.Issue == decision {
		return nil
	}
	if row.Issue != "" && row.Issue != "no_record" && !strings.HasPrefix(row.Issue, "review_") {
		return nil
	}
	if err = s.Store.CompareReviewIssue(row, decision); err != nil {
		return err
	}
	perm := s.Gateway.WithdrawalPermission(ctx)
	logger.Infow("upstream_funding_manual_review", "order_id", row.ID, "result", decision, "supplier_status", status, "withdraw_permission", perm)
	return nil
}
