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

type schedulerTimer interface {
	C() <-chan time.Time
	Stop() bool
}

type realTimer struct {
	timer *time.Timer
}

func (t *realTimer) C() <-chan time.Time { return t.timer.C }
func (t *realTimer) Stop() bool          { return t.timer.Stop() }

func newRealTimer(d time.Duration) schedulerTimer {
	return &realTimer{timer: time.NewTimer(d)}
}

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
	newTimer     func(time.Duration) schedulerTimer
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
		newTimer:     newRealTimer,
	}
}

func (s *Scheduler) Run(ctx context.Context) {
	changes := s.changes
	for {
		if ctx.Err() != nil {
			s.logger.Info("scheduled sync stopped")
			return
		}

		cfg, err := s.loadSettings(ctx)
		if err != nil {
			if ctx.Err() != nil {
				s.logger.Info("scheduled sync stopped during settings load")
				return
			}
			s.logger.WithError(err).Error("failed to load sync settings; retrying in 1m")
			retryTimer := s.newTimer(settingsRetryDelay)
			if s.waitTimerOrChange(ctx, retryTimer, &changes) == waitDone {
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

		timer := s.newTimer(cfg.Interval())
		outcome := s.waitTimerOrChange(ctx, timer, &changes)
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

func (s *Scheduler) waitTimerOrChange(ctx context.Context, timer schedulerTimer, changes *<-chan struct{}) waitOutcome {
	for {
		select {
		case <-timer.C():
			return waitTimer
		case _, ok := <-*changes:
			if !ok {
				// Disable the channel so a closed notifier never spins or resets the active timer.
				*changes = nil
				continue
			}
			timer.Stop()
			return waitChange
		case <-ctx.Done():
			timer.Stop()
			return waitDone
		}
	}
}

func (s *Scheduler) runOnce(ctx context.Context, cfg settingsstore.SyncSettings) {
	interval := cfg.Interval()
	timeout := cfg.Timeout()
	runCtx, cancel := context.WithTimeout(ctx, timeout)

	start := time.Now()
	s.logger.WithFields(logrus.Fields{
		"interval": interval.String(),
		"timeout":  timeout.String(),
	}).Info("scheduled sync started")

	err := s.syncer.Sync(runCtx, nil)
	cancel()

	fields := logrus.Fields{
		"duration": time.Since(start).String(),
	}
	switch {
	case errors.Is(err, ErrSyncInProgress):
		s.logger.WithFields(fields).Info("scheduled sync skipped: sync already in progress")
	case ctx.Err() != nil:
		// Check the parent ctx, not runCtx: a per-run timeout while running is a sync error.
		s.logger.WithFields(fields).Info("scheduled sync stopped during shutdown")
	case err != nil:
		s.logger.WithFields(fields).WithError(err).Error("scheduled sync failed")
	default:
		s.logger.WithFields(fields).Info("scheduled sync completed")
	}
}
