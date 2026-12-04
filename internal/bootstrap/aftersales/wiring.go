package aftersalesbootstrap

import (
	"context"
	"github.com/dujiao-next/internal/app/container"
	afterapp "github.com/dujiao-next/internal/modules/aftersales/application"
	aftercontract "github.com/dujiao-next/internal/modules/aftersales/contract"
	afterstore "github.com/dujiao-next/internal/modules/aftersales/infrastructure/gormstore"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"gorm.io/gorm"
	"sync"
	"time"
)

func Install(c *container.Container) *afterapp.Service {
	if c.AfterSalesService != nil {
		return c.AfterSalesService
	}
	repo := afterstore.New(gormdb.DB, func(tx *gorm.DB) aftercontract.CashLedger { return cashAdapter{tx: tx} })
	d := dependencies{c: c, store: repo}
	c.AfterSalesService = afterapp.New(repo, d, c.SMSReceiveService)
	c.OrderRefundService.SetEntitlementRefundGuard(d)
	return c.AfterSalesService
}

type Worker struct {
	c      *container.Container
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

func NewWorker(c *container.Container) *Worker { return &Worker{c: c} }
func (w *Worker) Name() string                 { return "after-sales-reconciliation" }
func (w *Worker) Start(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	w.mu.Lock()
	w.cancel = cancel
	w.done = make(chan struct{})
	done := w.done
	w.mu.Unlock()
	defer cancel()
	defer close(done)
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	// Runner owns the goroutine and treats any Start return as service exit.
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			run, stop := context.WithTimeout(ctx, 60*time.Second)
			_ = Install(w.c).Reconcile(run)
			stop()
		}
	}
}
func (w *Worker) Stop(ctx context.Context) error {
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
