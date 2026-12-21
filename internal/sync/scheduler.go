package sync

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/carson-networks/budget-server/internal/scheduler"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
)

const retryDelay = time.Minute

type Syncer interface {
	SyncProvider(ctx context.Context, syncType syncstore.SyncType) error
}

var _ Syncer = (*Orchestrator)(nil)

type scheduledProvider struct {
	name     string
	syncType syncstore.SyncType
	selectFn func(settingsstore.SyncSettings) settingsstore.ProviderSyncSettings
}

var defaultScheduledProviders = []scheduledProvider{
	{
		name:     "sync:plaid",
		syncType: syncstore.SyncType_Plaid,
		selectFn: func(s settingsstore.SyncSettings) settingsstore.ProviderSyncSettings {
			return s.Plaid
		},
	},
}

type providerEntry struct {
	mu      sync.Mutex
	last    settingsstore.ProviderSyncSettings
	changes chan struct{}
}

type waitOutcome uint8

const (
	waitTimer waitOutcome = iota
	waitChange
	waitDone
)

type Scheduler struct {
	providers    []scheduledProvider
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
	return newSchedulerWithProviders(defaultScheduledProviders, syncer, loadSettings, changes, logger)
}

func newSchedulerWithProviders(
	providers []scheduledProvider,
	syncer Syncer,
	loadSettings func(ctx context.Context) (settingsstore.SyncSettings, error),
	changes <-chan struct{},
	logger *logrus.Logger,
) *Scheduler {
	if syncer == nil {
		panic("sync: syncer must not be nil")
	}
	if loadSettings == nil {
		panic("sync: loadSettings must not be nil")
	}
	if logger == nil {
		logger = logrus.New()
	}
	return &Scheduler{
		providers:    providers,
		syncer:       syncer,
		loadSettings: loadSettings,
		changes:      changes,
		logger:       logger,
	}
}

func (s *Scheduler) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()

	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	entries := make(map[syncstore.SyncType]*providerEntry, len(s.providers))
	changes := s.changes

	for {
		if ctx.Err() != nil {
			return
		}

		cfg, err := s.loadSettings(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.logger.WithError(err).Error("failed to load sync settings; retrying in 1m")
			if s.waitRetryOrChange(ctx, retryDelay, &changes) == waitDone {
				return
			}
			continue
		}

		s.reconcile(childCtx, &wg, entries, cfg)

		if !s.waitForChange(ctx, &changes) {
			return
		}
	}
}

func (s *Scheduler) reconcile(
	ctx context.Context,
	wg *sync.WaitGroup,
	entries map[syncstore.SyncType]*providerEntry,
	cfg settingsstore.SyncSettings,
) {
	for _, p := range s.providers {
		next := p.selectFn(cfg)
		entry, exists := entries[p.syncType]
		if !exists {
			entry = &providerEntry{
				last:    next,
				changes: make(chan struct{}, 1),
			}
			entries[p.syncType] = entry

			child := scheduler.New(scheduler.Config{
				Name: p.name,
				Run: func(runCtx context.Context) error {
					err := s.syncer.SyncProvider(runCtx, p.syncType)
					if errors.Is(err, ErrSyncInProgress) {
						// Wrap both sentinels so scheduler logs skip status while preserving ErrSyncInProgress.
						return fmt.Errorf("%w: %w", scheduler.ErrSkipped, err)
					}
					return err
				},
				LoadSchedule: func(_ context.Context) (scheduler.Schedule, error) {
					entry.mu.Lock()
					current := entry.last
					entry.mu.Unlock()
					return scheduler.Schedule{
						Enabled:  current.Enabled,
						Interval: current.Interval(),
						Timeout:  current.Timeout(),
					}, nil
				},
				Changes: entry.changes,
				Logger:  s.logger,
			})
			wg.Go(func() {
				child.Run(ctx)
			})
			continue
		}

		entry.mu.Lock()
		changed := entry.last != next
		if changed {
			entry.last = next
		}
		entry.mu.Unlock()

		if changed {
			// Signal only when this provider changed so unaffected providers keep their active timers.
			select {
			case entry.changes <- struct{}{}:
			default:
			}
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

func (s *Scheduler) waitRetryOrChange(ctx context.Context, d time.Duration, changes *<-chan struct{}) waitOutcome {
	timer := time.NewTimer(d)
	defer timer.Stop()

	for {
		select {
		case <-timer.C:
			return waitTimer
		case _, ok := <-*changes:
			if !ok {
				// Disable the channel so a closed notifier never spins or resets the retry timer.
				*changes = nil
				continue
			}
			return waitChange
		case <-ctx.Done():
			return waitDone
		}
	}
}
