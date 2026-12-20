package scheduler

import (
	"context"
	"errors"
	"time"

	"github.com/sirupsen/logrus"
)

const retryDelay = time.Minute

// ErrSkipped signals that a scheduled job invocation was intentionally skipped without failing.
var ErrSkipped = errors.New("scheduled job skipped")

type Schedule struct {
	Enabled  bool
	Interval time.Duration
	Timeout  time.Duration
}

type Config struct {
	Name         string
	Run          func(ctx context.Context) error
	LoadSchedule func(ctx context.Context) (Schedule, error)
	Changes      <-chan struct{}
	Logger       *logrus.Logger
}

type waitOutcome uint8

const (
	waitTimer waitOutcome = iota
	waitChange
	waitDone
)

type Scheduler struct {
	name         string
	run          func(ctx context.Context) error
	loadSchedule func(ctx context.Context) (Schedule, error)
	changes      <-chan struct{}
	logger       *logrus.Logger
}

func New(cfg Config) *Scheduler {
	if cfg.Run == nil {
		panic("scheduler: Config.Run must not be nil")
	}
	if cfg.LoadSchedule == nil {
		panic("scheduler: Config.LoadSchedule must not be nil")
	}
	name := cfg.Name
	if name == "" {
		name = "job"
	}
	logger := cfg.Logger
	if logger == nil {
		logger = logrus.New()
	}
	return &Scheduler{
		name:         name,
		run:          cfg.Run,
		loadSchedule: cfg.LoadSchedule,
		changes:      cfg.Changes,
		logger:       logger,
	}
}

func (s *Scheduler) log() *logrus.Entry {
	return s.logger.WithField("job", s.name)
}

func (s *Scheduler) Run(ctx context.Context) {
	changes := s.changes
	for {
		if ctx.Err() != nil {
			s.log().Info("scheduled job stopped")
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

		schedule, err := s.loadSchedule(ctx)
		if err != nil {
			if ctx.Err() != nil {
				s.log().Info("scheduled job stopped during schedule load")
				return
			}
			s.log().WithError(err).Error("failed to load schedule; retrying in 1m")
			if s.waitTimerOrChange(ctx, retryDelay, &changes) == waitDone {
				s.log().Info("scheduled job stopped")
				return
			}
			continue
		}

		if !schedule.Enabled {
			s.log().Info("scheduled job disabled")
			if !s.waitForChange(ctx, &changes) {
				s.log().Info("scheduled job stopped")
				return
			}
			continue
		}

		if schedule.Interval <= 0 || schedule.Timeout <= 0 {
			s.log().WithFields(logrus.Fields{
				"interval": schedule.Interval.String(),
				"timeout":  schedule.Timeout.String(),
			}).Error("invalid schedule")
			if s.waitTimerOrChange(ctx, retryDelay, &changes) == waitDone {
				s.log().Info("scheduled job stopped")
				return
			}
			continue
		}

		outcome := s.waitTimerOrChange(ctx, schedule.Interval, &changes)
		switch outcome {
		case waitDone:
			s.log().Info("scheduled job stopped")
			return
		case waitChange:
			continue
		}

		if ctx.Err() != nil {
			s.log().Info("scheduled job stopped")
			return
		}

		s.runOnce(ctx, schedule.Timeout)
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

func (s *Scheduler) runOnce(ctx context.Context, timeout time.Duration) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	s.log().WithField("timeout", timeout.String()).Info("scheduled job started")

	err := s.run(runCtx)

	fields := logrus.Fields{
		"duration": time.Since(start).String(),
	}
	switch {
	case err == nil:
		s.log().WithFields(fields).Info("scheduled job completed")
	case errors.Is(err, ErrSkipped):
		s.log().WithFields(fields).WithField("reason", err.Error()).Info("scheduled job skipped")
	case ctx.Err() != nil:
		// Check the parent ctx, not runCtx: a per-run timeout while running is a job error.
		s.log().WithFields(fields).Info("scheduled job stopped during shutdown")
	default:
		s.log().WithFields(fields).WithError(err).Error("scheduled job failed")
	}
}
