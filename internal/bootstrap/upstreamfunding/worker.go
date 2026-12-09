package upstreamfunding

import (
	"context"
	"github.com/dujiao-next/internal/logger"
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
func (w *Worker) Stop(ctx context.Context) error {
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
