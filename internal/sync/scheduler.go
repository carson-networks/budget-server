package sync

import (
	"context"
	"errors"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/sirupsen/logrus"

	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

const settingsRetryDelay = time.Minute

type Syncer interface {
	Sync(ctx context.Context, accountIDs []uuid.UUID) error
}

var _ Syncer = (*Orchestrator)(nil)

type waitOutcome uint8

const (
	waitTimer waitOutcome = iota
	waitChange
	waitDone
)

type Scheduler struct {
	syncer       Syncer
	loadSettings func(ctx context.Context) (settingsstore.SyncSettings, error)
	changes      <-chan struct{}
	logger       *logrus.Logger
}

func NewScheduler(
	syncer Syncer,
	loadSettings func(ctx context.Context) (settingsstore.SyncSettings, error),
	changes <-chan struct{},
	logger *logrus.Logger,
) *Scheduler {
	if logger == nil {
		logger = logrus.New()
	}
	return &Scheduler{
		syncer:       syncer,
		loadSettings: loadSettings,
		changes:      changes,
		logger:       logger,
	}
}

func (s *Scheduler) Run(ctx context.Context) {
	changes := s.changes
	for {
		if ctx.Err() != nil {
			s.logger.Info("scheduled sync stopped")
			return
		}

		// Drain one stale notification before reading so updates queued during runOnce do not trigger a duplicate load.
		if changes != nil {
			select {
			case _, ok := <-changes:
				if !ok {
					changes = nil
				}
			default:
			}
		}

		cfg, err := s.loadSettings(ctx)
		if err != nil {
			if ctx.Err() != nil {
				s.logger.Info("scheduled sync stopped during settings load")
				return
			}
			s.logger.WithError(err).Error("failed to load sync settings; retrying in 1m")
			if s.waitTimerOrChange(ctx, settingsRetryDelay, &changes) == waitDone {
				s.logger.Info("scheduled sync stopped")
				return
			}
			continue
		}

		if !cfg.Enabled {
			s.logger.Info("automatic sync is disabled")
			if !s.waitForChange(ctx, &changes) {
				s.logger.Info("scheduled sync stopped")
				return
			}
			continue
		}

		outcome := s.waitTimerOrChange(ctx, cfg.Interval(), &changes)
		switch outcome {
		case waitDone:
			s.logger.Info("scheduled sync stopped")
			return
		case waitChange:
			continue
		}

		if ctx.Err() != nil {
			s.logger.Info("scheduled sync stopped")
			return
		}

		s.runOnce(ctx, cfg)
		if ctx.Err() != nil {
			return
		}
	}
}

func (s *Scheduler) waitForChange(ctx context.Context, changes *<-chan struct{}) bool {
	for {
		if *changes == nil {
			<-ctx.Done()
			return false
		}
		select {
		case _, ok := <-*changes:
			if !ok {
				// Disable the channel so a closed notifier never spins the loop.
				*changes = nil
				continue
			}
			return true
		case <-ctx.Done():
			return false
		}
	}
}

func (s *Scheduler) waitTimerOrChange(ctx context.Context, d time.Duration, changes *<-chan struct{}) waitOutcome {
	timer := time.NewTimer(d)
	defer timer.Stop()

	for {
		select {
		case <-timer.C:
			return waitTimer
		case _, ok := <-*changes:
			if !ok {
				// Disable the channel so a closed notifier never spins or resets the active timer.
				*changes = nil
				continue
			}
			return waitChange
		case <-ctx.Done():
			return waitDone
		}
	}
}

func (s *Scheduler) runOnce(ctx context.Context, cfg settingsstore.SyncSettings) {
	interval := cfg.Interval()
	timeout := cfg.Timeout()
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	s.logger.WithFields(logrus.Fields{
		"interval": interval.String(),
		"timeout":  timeout.String(),
	}).Info("scheduled sync started")

	err := s.syncer.Sync(runCtx, nil)

	fields := logrus.Fields{
		"duration": time.Since(start).String(),
	}
	switch {
	case err == nil:
		s.logger.WithFields(fields).Info("scheduled sync completed")
	case errors.Is(err, ErrSyncInProgress):
		s.logger.WithFields(fields).Info("scheduled sync skipped: sync already in progress")
	case ctx.Err() != nil:
		// Check the parent ctx, not runCtx: a per-run timeout while running is a sync error.
		s.logger.WithFields(fields).Info("scheduled sync stopped during shutdown")
	default:
		s.logger.WithFields(fields).WithError(err).Error("scheduled sync failed")
	}
}
