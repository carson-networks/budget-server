package scheduler

import (
	"context"
	"errors"
	"fmt"

	"github.com/sirupsen/logrus"

	"github.com/carson-networks/budget-server/internal/scheduler"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	budgetsync "github.com/carson-networks/budget-server/internal/sync"
)

type Syncer interface {
	SyncProvider(ctx context.Context, syncType syncstore.SyncType) error
}

var _ Syncer = (*budgetsync.Orchestrator)(nil)

func New(
	name string,
	syncType syncstore.SyncType,
	syncer Syncer,
	loadSettings func(ctx context.Context) (settingsstore.ProviderSyncSettings, error),
	changes <-chan struct{},
	logger *logrus.Logger,
) *scheduler.Scheduler {
	if syncer == nil {
		panic("sync/scheduler: syncer must not be nil")
	}
	if loadSettings == nil {
		panic("sync/scheduler: loadSettings must not be nil")
	}
	return scheduler.New(scheduler.Config{
		Name: name,
		Run: func(ctx context.Context) error {
			err := syncer.SyncProvider(ctx, syncType)
			if errors.Is(err, budgetsync.ErrSyncInProgress) {
				// Wrap both sentinels so scheduler logs skip status while preserving ErrSyncInProgress.
				return fmt.Errorf("%w: %w", scheduler.ErrSkipped, err)
			}
			return err
		},
		LoadSchedule: func(ctx context.Context) (scheduler.Schedule, error) {
			cfg, err := loadSettings(ctx)
			if err != nil {
				return scheduler.Schedule{}, err
			}
			return scheduler.Schedule{
				Enabled:  cfg.Enabled,
				Interval: cfg.Interval(),
				Timeout:  cfg.Timeout(),
			}, nil
		},
		Changes: changes,
		Logger:  logger,
	})
}
