package scheduler_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/scheduler"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	budgetsync "github.com/carson-networks/budget-server/internal/sync"
	syncscheduler "github.com/carson-networks/budget-server/internal/sync/scheduler"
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

func TestNew_RunsSyncProviderWithSettingsSchedule(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		syncer := budgetsync.NewMockIOrchestrator(t)
		syncer.EXPECT().SyncProvider(mock.Anything, syncstore.SyncType_Plaid).
			Run(func(ctx context.Context, _ syncstore.SyncType) {
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				assert.Equal(t, 7*time.Minute, deadline.Sub(time.Now()))
			}).
			Return(nil).
			Once()

		sched := syncscheduler.New(
			"sync:plaid",
			syncstore.SyncType_Plaid,
			syncer,
			func(_ context.Context) (settingsstore.ProviderSyncSettings, error) {
				return settingsstore.ProviderSyncSettings{
					Enabled:         true,
					IntervalMinutes: 30,
					TimeoutMinutes:  7,
				}, nil
			},
			nil,
			nil,
		)

		stop := startScheduler(t, sched)
		defer stop()

		synctest.Wait()
		syncer.AssertNotCalled(t, "SyncProvider", mock.Anything, mock.Anything)

		time.Sleep(29 * time.Minute)
		synctest.Wait()
		syncer.AssertNotCalled(t, "SyncProvider", mock.Anything, mock.Anything)

		time.Sleep(time.Minute)
		synctest.Wait()
		syncer.AssertNumberOfCalls(t, "SyncProvider", 1)
	})
}

func TestNew_ErrSyncInProgressContinuesNextTick(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		syncer := budgetsync.NewMockIOrchestrator(t)
		syncer.EXPECT().SyncProvider(mock.Anything, syncstore.SyncType_Plaid).Return(budgetsync.ErrSyncInProgress).Once()
		syncer.EXPECT().SyncProvider(mock.Anything, syncstore.SyncType_Plaid).Return(nil).Once()

		sched := syncscheduler.New(
			"sync:plaid",
			syncstore.SyncType_Plaid,
			syncer,
			func(_ context.Context) (settingsstore.ProviderSyncSettings, error) {
				return settingsstore.ProviderSyncSettings{
					Enabled:         true,
					IntervalMinutes: 15,
					TimeoutMinutes:  5,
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
		syncer.AssertNumberOfCalls(t, "SyncProvider", 1)

		time.Sleep(15 * time.Minute)
		synctest.Wait()
		syncer.AssertNumberOfCalls(t, "SyncProvider", 2)
	})
}

func TestNew_PropagatesLoadSettingsError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		syncer := budgetsync.NewMockIOrchestrator(t)
		syncer.EXPECT().SyncProvider(mock.Anything, syncstore.SyncType_Plaid).Return(nil).Once()

		loadErr := errors.New("settings store unavailable")
		var fail atomic.Bool
		fail.Store(true)
		var loadCalls atomic.Int32

		sched := syncscheduler.New(
			"sync:plaid",
			syncstore.SyncType_Plaid,
			syncer,
			func(_ context.Context) (settingsstore.ProviderSyncSettings, error) {
				loadCalls.Add(1)
				if fail.Load() {
					return settingsstore.ProviderSyncSettings{}, loadErr
				}
				return settingsstore.ProviderSyncSettings{
					Enabled:         true,
					IntervalMinutes: 20,
					TimeoutMinutes:  5,
				}, nil
			},
			nil,
			nil,
		)

		stop := startScheduler(t, sched)
		defer stop()

		synctest.Wait()
		assert.Equal(t, int32(1), loadCalls.Load())
		syncer.AssertNotCalled(t, "SyncProvider", mock.Anything, mock.Anything)

		fail.Store(false)
		time.Sleep(time.Minute)
		synctest.Wait()
		assert.Equal(t, int32(2), loadCalls.Load())
		syncer.AssertNotCalled(t, "SyncProvider", mock.Anything, mock.Anything)

		time.Sleep(20 * time.Minute)
		synctest.Wait()
		syncer.AssertNumberOfCalls(t, "SyncProvider", 1)
	})
}
