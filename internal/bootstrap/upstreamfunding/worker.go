package upstreamfunding

import (
	"context"
	"github.com/dujiao-next/internal/logger"
	fundingapp "github.com/dujiao-next/internal/modules/upstreamfunding/application"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	"time"
)

type Worker struct {
	Service *Service
	done    chan struct{}
}

func NewWorker(s *Service) *Worker { return &Worker{Service: s, done: make(chan struct{})} }
func (*Worker) Name() string       { return "upstream-funding" }
func (w *Worker) Start(ctx context.Context) error {
	defer close(w.done)
	walletCtx, stopWallet := context.WithCancel(ctx)
	walletDone := make(chan struct{})
	go func() {
		defer close(walletDone)
		w.runWalletReceipts(walletCtx)
	}()
	defer func() { stopWallet(); <-walletDone }()
	timer := time.NewTicker(30 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
			policies, e := w.Service.db.FundingPolicies()
			if e != nil {
				logger.Warnw("upstream_funding_policy_read_failed")
				continue
			}
			for _, p := range policies {
				if ctx.Err() != nil {
					return nil
				}
				if err := w.Service.tick(ctx, p); err != nil {
					logger.Warnw("upstream_funding_check_failed", "connection_id", p.ConnectionID)
				}
			}
		}
	}
}

func (w *Worker) runWalletReceipts(ctx context.Context) {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			w.checkWalletBatch(ctx)
			timer.Reset(30 * time.Second)
		}
	}
}

func (w *Worker) checkWalletBatch(ctx context.Context) {
	rows, err := w.Service.db.DueBitgetChecks(time.Now().UTC(), 6)
	if err != nil {
		logger.Warnw("bitget_wallet_receipt_queue_failed")
		return
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		checkCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
		err := w.Service.checkWalletTransfer(checkCtx, row)
		cancel()
		if err != nil && ctx.Err() == nil {
			if err := w.Service.db.DeferBitgetCheck(row, time.Now().UTC()); err != nil {
				logger.Warnw("bitget_wallet_receipt_schedule_failed", "connection_id", row.ConnectionID)
			}
			logger.Warnw("bitget_wallet_receipt_check_failed", "connection_id", row.ConnectionID)
		}
	}
}

func (s *Service) checkWalletTransfer(ctx context.Context, row d.BitgetWithdrawal) error {
	p, err := s.db.FundingPolicy(row.ConnectionID)
	if err != nil {
		return err
	}
	g, err := s.gateway(row.ConnectionID, p)
	if err != nil {
		return err
	}
	reader, err := s.bitgetReader(p)
	if err != nil {
		return err
	}
	_, err = fundingapp.NewBitgetService(s.db).CheckReceipt(ctx, row.ConnectionID, g, reader, row.ID)
	return err
}
func (w *Worker) Stop(ctx context.Context) error {
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
