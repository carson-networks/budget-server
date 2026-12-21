package sync

import (
	"context"
	"errors"
	"fmt"

	"github.com/gofrs/uuid/v5"
	"github.com/sirupsen/logrus"

	"github.com/carson-networks/budget-server/internal/scheduler"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

type Syncer interface {
	Sync(ctx context.Context, accountIDs []uuid.UUID) error
}

var _ Syncer = (*Orchestrator)(nil)

func NewScheduler(
	syncer Syncer,
	loadSettings func(ctx context.Context) (settingsstore.SyncSettings, error),
	changes <-chan struct{},
	logger *logrus.Logger,
) *scheduler.Scheduler {
	if syncer == nil {
		panic("sync: syncer must not be nil")
	}
	if loadSettings == nil {
		panic("sync: loadSettings must not be nil")
	}
	return scheduler.New(scheduler.Config{
		Name: "sync",
		Run: func(ctx context.Context) error {
			err := syncer.Sync(ctx, nil)
			if errors.Is(err, ErrSyncInProgress) {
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
				Enabled:  cfg.Plaid.Enabled,
				Interval: cfg.Plaid.Interval(),
				Timeout:  cfg.Plaid.Timeout(),
			}, nil
		},
		Changes: changes,
		Logger:  logger,
	})
}
