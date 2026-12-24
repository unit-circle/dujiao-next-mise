package upstreamfunding

import (
	"context"
	"github.com/dujiao-next/internal/logger"
	fundingapp "github.com/dujiao-next/internal/modules/upstreamfunding/application"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	gw "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gateway"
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
		w.runWalletReceipts(walletCtx, w.checkWalletBatch)
	}()
	binanceDone := make(chan struct{})
	go func() { defer close(binanceDone); w.runWalletReceipts(walletCtx, w.checkBinanceBatch) }()
	payoutDone := make(chan struct{})
	go func() { defer close(payoutDone); w.runWalletReceipts(walletCtx, w.checkPayoutBatch) }()
	depositsDone := make(chan struct{})
	go func() { defer close(depositsDone); w.runWalletReceipts(walletCtx, w.checkDepositBatch) }()
	topupsDone := make(chan struct{})
	go func() { defer close(topupsDone); w.runWalletReceipts(walletCtx, w.checkAnyshTopupBatch) }()
	defer func() {
		stopWallet()
		<-walletDone
		<-binanceDone
		<-payoutDone
		<-depositsDone
		<-topupsDone
	}()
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

func (w *Worker) runWalletReceipts(ctx context.Context, check func(context.Context)) {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			check(ctx)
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
	if row.ToExchange || !row.CanCheckPolygon() {
		wallet := fundingapp.NewBitgetService(s.db)
		if row.ToExchange {
			reader, e := s.exchangeReader(p)
			if e == nil {
				wallet.Deposits = reader
			}
		}
		_, err = wallet.CheckReceipt(ctx, row.ConnectionID, g, nil, row.ID)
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

func (w *Worker) checkBinanceBatch(ctx context.Context) {
	rows, err := w.Service.db.DueBinanceChecks(time.Now().UTC())
	if err != nil {
		logger.Warnw("binance_receipt_queue_failed")
		return
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		p, e := w.Service.db.FundingPolicy(row.ConnectionID)
		if e == nil {
			service, err := w.Service.binanceService(p, true)
			if err == nil && service.API.Account() == row.Account {
				checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
				_, err = service.Check(checkCtx, row.ID)
				cancel()
				if err == nil {
					continue
				}
			} else {
				next := time.Now().UTC().Add(time.Hour)
				row.NextCheck = &next
				row.CheckAttempt++
				row.ReceiptState = "check_failed"
				_ = w.Service.db.SaveBinanceCheck(row, row.State)
			}
		}
		logger.Warnw("binance_receipt_check_failed", "connection_id", row.ConnectionID)
	}
}

func (w *Worker) checkPayoutBatch(ctx context.Context) {
	rows, err := w.Service.db.DuePayouts()
	if err != nil {
		logger.Warnw("bitget_payout_queue_failed")
		return
	}
	for _, o := range rows {
		if ctx.Err() != nil {
			return
		}
		p, e := w.Service.db.FundingPolicy(o.ConnectionID)
		if e == nil {
			read, cancel := context.WithTimeout(ctx, 15*time.Second)
			api, err := w.Service.payoutClient(p)
			e = err
			if err == nil {
				svc := fundingapp.PayoutService{DB: w.Service.db, API: api}
				_, e = svc.Check(read, o)
			}
			cancel()
		}
		if e != nil {
			logger.Warnw("bitget_payout_lookup_failed", "connection_id", o.ConnectionID)
		}
	}
}

func (s *Service) checkDeposit(ctx context.Context, p d.FundingPolicy, v d.AnyshDeposit) error {
	read, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	reader := gw.NewBitgetReader(s.client, gw.BitgetCredentials{})
	monitor := fundingapp.DepositMonitor{DB: s.db, Balance: s.sampler(p), Evidence: reader.DepositEvidence}
	return monitor.Check(read, v)
}

func (w *Worker) checkDepositBatch(ctx context.Context) {
	rows, err := w.Service.db.DueAnysh(time.Now().UTC())
	if err != nil {
		logger.Warnw("anysh_queue_failed")
		return
	}
	for _, v := range rows {
		if ctx.Err() != nil {
			return
		}
		p, e := w.Service.db.FundingPolicy(v.ConnectionID)
		if e == nil {
			e = w.Service.checkDeposit(ctx, p, v)
		}
		if e != nil {
			logger.Warnw("anysh_check_failed", "connection_id", v.ConnectionID)
		}
	}
}

func (w *Worker) checkAnyshTopupBatch(ctx context.Context) {
	rows, e := w.Service.db.DueAnyshTopups(time.Now().UTC())
	if e != nil {
		return
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		p, e := w.Service.db.FundingPolicy(row.ConnectionID)
		if e != nil {
			continue
		}
		svc, e := w.Service.anyshTopupService(p)
		if e != nil {
			continue
		}
		read, cancel := context.WithTimeout(ctx, 30*time.Second)
		_, _ = svc.Check(read, row)
		cancel()
	}
}
