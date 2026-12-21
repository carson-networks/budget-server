package sync

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/scheduler"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

func startScheduler(t *testing.T, s *scheduler.Scheduler) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() {
		s.Run(ctx)
	})
	return func() {
		cancel()
		wg.Wait()
	}
}

func TestNewScheduler_RunsSyncWithNilAccountIDsAndSettingsSchedule(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		syncer := NewMockIOrchestrator(t)
		syncer.EXPECT().Sync(mock.Anything, ([]uuid.UUID)(nil)).
			Run(func(ctx context.Context, _ []uuid.UUID) {
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				assert.Equal(t, 7*time.Minute, deadline.Sub(time.Now()))
			}).
			Return(nil).
			Once()

		sched := NewScheduler(
			syncer,
			func(_ context.Context) (settingsstore.SyncSettings, error) {
				return settingsstore.SyncSettings{
					Plaid: settingsstore.ProviderSyncSettings{
						Enabled:         true,
						IntervalMinutes: 30,
						TimeoutMinutes:  7,
					},
				}, nil
			},
			nil,
			nil,
		)

		stop := startScheduler(t, sched)
		defer stop()

		synctest.Wait()
		syncer.AssertNotCalled(t, "Sync", mock.Anything, mock.Anything)

		time.Sleep(29 * time.Minute)
		synctest.Wait()
		syncer.AssertNotCalled(t, "Sync", mock.Anything, mock.Anything)

		time.Sleep(time.Minute)
		synctest.Wait()
		syncer.AssertNumberOfCalls(t, "Sync", 1)
	})
}

func TestNewScheduler_ErrSyncInProgressContinuesNextTick(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		syncer := NewMockIOrchestrator(t)
		syncer.EXPECT().Sync(mock.Anything, ([]uuid.UUID)(nil)).Return(ErrSyncInProgress).Once()
		syncer.EXPECT().Sync(mock.Anything, ([]uuid.UUID)(nil)).Return(nil).Once()

		sched := NewScheduler(
			syncer,
			func(_ context.Context) (settingsstore.SyncSettings, error) {
				return settingsstore.SyncSettings{
					Plaid: settingsstore.ProviderSyncSettings{
						Enabled:         true,
						IntervalMinutes: 15,
						TimeoutMinutes:  5,
					},
				}, nil
			},
			nil,
			nil,
		)

		stop := startScheduler(t, sched)
		defer stop()

		synctest.Wait()
		time.Sleep(15 * time.Minute)
		synctest.Wait()
		syncer.AssertNumberOfCalls(t, "Sync", 1)

		time.Sleep(15 * time.Minute)
		synctest.Wait()
		syncer.AssertNumberOfCalls(t, "Sync", 2)
	})
}

func TestNewScheduler_PropagatesLoadSettingsError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		syncer := NewMockIOrchestrator(t)
		syncer.EXPECT().Sync(mock.Anything, ([]uuid.UUID)(nil)).Return(nil).Once()

		loadErr := errors.New("settings store unavailable")
		var fail atomic.Bool
		fail.Store(true)
		var loadCalls atomic.Int32

		sched := NewScheduler(
			syncer,
			func(_ context.Context) (settingsstore.SyncSettings, error) {
				loadCalls.Add(1)
				if fail.Load() {
					return settingsstore.SyncSettings{}, loadErr
				}
				return settingsstore.SyncSettings{
					Plaid: settingsstore.ProviderSyncSettings{
						Enabled:         true,
						IntervalMinutes: 20,
						TimeoutMinutes:  5,
					},
				}, nil
			},
			nil,
			nil,
		)

		stop := startScheduler(t, sched)
		defer stop()

		synctest.Wait()
		assert.Equal(t, int32(1), loadCalls.Load())
		syncer.AssertNotCalled(t, "Sync", mock.Anything, mock.Anything)

		fail.Store(false)
		time.Sleep(time.Minute)
		synctest.Wait()
		assert.Equal(t, int32(2), loadCalls.Load())
		syncer.AssertNotCalled(t, "Sync", mock.Anything, mock.Anything)

		time.Sleep(20 * time.Minute)
		synctest.Wait()
		syncer.AssertNumberOfCalls(t, "Sync", 1)
	})
}
