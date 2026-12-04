package walletwithdrawbootstrap

import (
	"context"
	"github.com/dujiao-next/internal/logger"
	withdrawapp "github.com/dujiao-next/internal/modules/wallet/withdrawal/application"
	"sync"
	"time"
)

type AlertWorker struct {
	service *withdrawapp.Service
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
}

func NewAlertWorker(s *withdrawapp.Service) *AlertWorker { return &AlertWorker{service: s} }
func (*AlertWorker) Name() string                        { return "wallet-balance-alerts" }
func (w *AlertWorker) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	w.mu.Lock()
	w.cancel = cancel
	w.done = make(chan struct{})
	done := w.done
	w.mu.Unlock()
	defer cancel()
	defer close(done)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			checkCtx, stop := context.WithTimeout(ctx, 50*time.Second)
			err := w.service.CheckLowBalances(checkCtx)
			stop()
			if err != nil && ctx.Err() == nil {
				logger.Warnw("wallet_balance_alert_check_failed")
			}
		}
	}
}
func (w *AlertWorker) Stop(ctx context.Context) error {
	w.mu.Lock()
	cancel, done := w.cancel, w.done
	w.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
