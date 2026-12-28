package github

import (
	"context"
	"time"
)

const (
	workerTick       = 3 * time.Second
	workerBatch      = 32
	deliveryLifetime = 7 * 24 * time.Hour
)

// Run drains due connection refreshes and repository syncs every few seconds.
// Multiple replicas can run together because every claim is a row lock.
func (s *Service) Run(ctx context.Context) {
	if s == nil || s.Pool == nil {
		return
	}
	ticker := time.NewTicker(workerTick)
	defer ticker.Stop()
	cleanup := time.NewTicker(time.Hour)
	defer cleanup.Stop()
	s.cleanupDeliveries(ctx)
	for {
		s.drain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-cleanup.C:
			s.cleanupDeliveries(ctx)
		}
	}
}

func (s *Service) drain(ctx context.Context) {
	for i := 0; i < workerBatch && ctx.Err() == nil; i++ {
		worked, err := s.refreshOne(ctx)
		if worked {
			continue
		}
		if err != nil {
			return
		}
		worked, _ = s.syncOne(ctx)
		if !worked {
			return
		}
	}
}

func (s *Service) cleanupDeliveries(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, _ = s.Pool.Exec(cleanupCtx, `DELETE FROM github_deliveries
		WHERE received_at < statement_timestamp() - interval '7 days'`)
}
