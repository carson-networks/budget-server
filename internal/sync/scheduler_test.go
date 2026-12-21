package sync

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
)

func discardLogger() *logrus.Logger {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	return logger
}

func startScheduler(t *testing.T, s *Scheduler) (context.CancelFunc, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() {
		s.Run(ctx)
	})
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			wg.Wait()
		})
	}
	t.Cleanup(stop)
	return cancel, stop
}

func TestNewScheduler_PlaidTicksOnSettingsIntervalAndTimeout(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		syncer := NewMockIOrchestrator(t)
		syncer.EXPECT().SyncProvider(mock.Anything, syncstore.SyncType_Plaid).
			Run(func(ctx context.Context, _ syncstore.SyncType) {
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
			discardLogger(),
		)

		_, stop := startScheduler(t, sched)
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

func TestNewScheduler_UpdatesPlaidSettingsLive(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		syncer := NewMockIOrchestrator(t)
		var timeouts []time.Duration
		var mu sync.Mutex
		getTimeouts := func() []time.Duration {
			mu.Lock()
			defer mu.Unlock()
			out := make([]time.Duration, len(timeouts))
			copy(out, timeouts)
			return out
		}
		syncer.EXPECT().SyncProvider(mock.Anything, syncstore.SyncType_Plaid).
			Run(func(ctx context.Context, _ syncstore.SyncType) {
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				mu.Lock()
				timeouts = append(timeouts, deadline.Sub(time.Now()))
				mu.Unlock()
			}).
			Return(nil).
			Twice()

		current := settingsstore.SyncSettings{
			Plaid: settingsstore.ProviderSyncSettings{
				Enabled:         true,
				IntervalMinutes: 30,
				TimeoutMinutes:  5,
			},
		}
		changes := make(chan struct{}, 4)

		sched := NewScheduler(
			syncer,
			func(_ context.Context) (settingsstore.SyncSettings, error) {
				mu.Lock()
				defer mu.Unlock()
				return current, nil
			},
			changes,
			discardLogger(),
		)

		_, stop := startScheduler(t, sched)
		defer stop()

		synctest.Wait()
		time.Sleep(30 * time.Minute)
		synctest.Wait()
		require.Equal(t, []time.Duration{5 * time.Minute}, getTimeouts())

		mu.Lock()
		current.Plaid = settingsstore.ProviderSyncSettings{
			Enabled:         true,
			IntervalMinutes: 10,
			TimeoutMinutes:  3,
		}
		mu.Unlock()
		changes <- struct{}{}
		synctest.Wait()

		time.Sleep(9 * time.Minute)
		synctest.Wait()
		assert.Len(t, getTimeouts(), 1)

		time.Sleep(time.Minute)
		synctest.Wait()
		require.Equal(t, []time.Duration{5 * time.Minute, 3 * time.Minute}, getTimeouts())

		mu.Lock()
		current.Plaid.Enabled = false
		mu.Unlock()
		changes <- struct{}{}
		synctest.Wait()

		time.Sleep(2 * time.Hour)
		synctest.Wait()
		assert.Len(t, getTimeouts(), 2)
	})
}

func TestNewScheduler_ErrSyncInProgressSkipsWithoutStoppingTicks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		syncer := NewMockIOrchestrator(t)
		syncer.EXPECT().SyncProvider(mock.Anything, syncstore.SyncType_Plaid).Return(ErrSyncInProgress).Once()
		syncer.EXPECT().SyncProvider(mock.Anything, syncstore.SyncType_Plaid).Return(nil).Once()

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
			discardLogger(),
		)

		_, stop := startScheduler(t, sched)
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

func TestNewScheduler_LoadSettingsErrorRetriesAfterOneMinuteAndRecovers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		syncer := NewMockIOrchestrator(t)
		syncer.EXPECT().SyncProvider(mock.Anything, syncstore.SyncType_Plaid).Return(nil).Once()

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
			discardLogger(),
		)

		_, stop := startScheduler(t, sched)
		defer stop()

		synctest.Wait()
		assert.Equal(t, int32(1), loadCalls.Load())
		syncer.AssertNotCalled(t, "SyncProvider", mock.Anything, mock.Anything)

		fail.Store(false)
		time.Sleep(time.Minute - time.Second)
		synctest.Wait()
		assert.Equal(t, int32(1), loadCalls.Load())

		time.Sleep(time.Second)
		synctest.Wait()
		assert.Equal(t, int32(2), loadCalls.Load())
		syncer.AssertNotCalled(t, "SyncProvider", mock.Anything, mock.Anything)

		time.Sleep(20 * time.Minute)
		synctest.Wait()
		syncer.AssertNumberOfCalls(t, "SyncProvider", 1)
	})
}

func TestNewScheduler_ParentCancelDrainsActiveChild(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		childCanceled := make(chan error, 1)

		syncer := NewMockIOrchestrator(t)
		syncer.EXPECT().SyncProvider(mock.Anything, syncstore.SyncType_Plaid).
			RunAndReturn(func(ctx context.Context, _ syncstore.SyncType) error {
				close(started)
				<-release
				childCanceled <- ctx.Err()
				return ctx.Err()
			}).
			Once()

		sched := NewScheduler(
			syncer,
			func(_ context.Context) (settingsstore.SyncSettings, error) {
				return settingsstore.SyncSettings{
					Plaid: settingsstore.ProviderSyncSettings{
						Enabled:         true,
						IntervalMinutes: 10,
						TimeoutMinutes:  5,
					},
				}, nil
			},
			nil,
			discardLogger(),
		)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			defer close(done)
			sched.Run(ctx)
		})

		synctest.Wait()
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		<-started

		cancel()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("scheduler returned before active child exited")
		default:
		}

		close(release)
		wg.Wait()
		<-done
		assert.ErrorIs(t, <-childCanceled, context.Canceled)
	})
}

func TestNewScheduler_MultiProviderIsolation_UpdateBDoesNotResetA(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const (
			providerA = syncstore.SyncType(100)
			providerB = syncstore.SyncType(101)
		)

		var mu sync.Mutex
		configs := map[syncstore.SyncType]settingsstore.ProviderSyncSettings{
			providerA: {Enabled: true, IntervalMinutes: 10, TimeoutMinutes: 2},
			providerB: {Enabled: true, IntervalMinutes: 30, TimeoutMinutes: 4},
		}
		var callsA []time.Duration
		var callsB []time.Duration
		snapshot := func(src *[]time.Duration) []time.Duration {
			mu.Lock()
			defer mu.Unlock()
			out := make([]time.Duration, len(*src))
			copy(out, *src)
			return out
		}

		syncer := NewMockIOrchestrator(t)
		syncer.EXPECT().SyncProvider(mock.Anything, providerA).
			Run(func(ctx context.Context, _ syncstore.SyncType) {
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				mu.Lock()
				callsA = append(callsA, deadline.Sub(time.Now()))
				mu.Unlock()
			}).
			Return(nil).
			Once()
		syncer.EXPECT().SyncProvider(mock.Anything, providerB).
			Run(func(ctx context.Context, _ syncstore.SyncType) {
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				mu.Lock()
				callsB = append(callsB, deadline.Sub(time.Now()))
				mu.Unlock()
			}).
			Return(nil).
			Once()

		selectConfig := func(syncType syncstore.SyncType) func(settingsstore.SyncSettings) settingsstore.ProviderSyncSettings {
			return func(_ settingsstore.SyncSettings) settingsstore.ProviderSyncSettings {
				mu.Lock()
				defer mu.Unlock()
				return configs[syncType]
			}
		}

		changes := make(chan struct{}, 4)
		sched := newSchedulerWithProviders(
			[]scheduledProvider{
				{name: "sync:a", syncType: providerA, selectFn: selectConfig(providerA)},
				{name: "sync:b", syncType: providerB, selectFn: selectConfig(providerB)},
			},
			syncer,
			func(_ context.Context) (settingsstore.SyncSettings, error) {
				return settingsstore.SyncSettings{}, nil
			},
			changes,
			discardLogger(),
		)

		_, stop := startScheduler(t, sched)
		defer stop()

		synctest.Wait()
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		assert.Empty(t, snapshot(&callsA))
		assert.Empty(t, snapshot(&callsB))

		// Update only provider B; provider A's remaining 5m countdown must remain intact.
		mu.Lock()
		configs[providerB] = settingsstore.ProviderSyncSettings{
			Enabled:         true,
			IntervalMinutes: 20,
			TimeoutMinutes:  6,
		}
		mu.Unlock()
		changes <- struct{}{}
		synctest.Wait()

		time.Sleep(5 * time.Minute)
		synctest.Wait()
		require.Equal(t, []time.Duration{2 * time.Minute}, snapshot(&callsA))
		assert.Empty(t, snapshot(&callsB))

		// Disable A after its first tick; B still fires at t=25m with its updated 6m timeout.
		mu.Lock()
		configs[providerA] = settingsstore.ProviderSyncSettings{
			Enabled:         false,
			IntervalMinutes: 10,
			TimeoutMinutes:  2,
		}
		mu.Unlock()
		changes <- struct{}{}
		synctest.Wait()

		time.Sleep(14 * time.Minute)
		synctest.Wait()
		assert.Len(t, snapshot(&callsA), 1)
		assert.Empty(t, snapshot(&callsB))

		time.Sleep(time.Minute)
		synctest.Wait()
		assert.Len(t, snapshot(&callsA), 1)
		require.Equal(t, []time.Duration{6 * time.Minute}, snapshot(&callsB))
	})
}

func TestNewScheduler_ClosedChangesChannelDoesNotSpin(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		syncer := NewMockIOrchestrator(t)
		syncer.EXPECT().SyncProvider(mock.Anything, syncstore.SyncType_Plaid).Return(nil).Once()

		var loadCalls atomic.Int32
		changes := make(chan struct{})
		sched := NewScheduler(
			syncer,
			func(_ context.Context) (settingsstore.SyncSettings, error) {
				loadCalls.Add(1)
				return settingsstore.SyncSettings{
					Plaid: settingsstore.ProviderSyncSettings{
						Enabled:         true,
						IntervalMinutes: 30,
						TimeoutMinutes:  5,
					},
				}, nil
			},
			changes,
			discardLogger(),
		)

		_, stop := startScheduler(t, sched)
		defer stop()

		synctest.Wait()
		assert.Equal(t, int32(1), loadCalls.Load())

		close(changes)
		synctest.Wait()
		assert.Equal(t, int32(1), loadCalls.Load())

		time.Sleep(30 * time.Minute)
		synctest.Wait()
		syncer.AssertNumberOfCalls(t, "SyncProvider", 1)
		assert.Equal(t, int32(1), loadCalls.Load())
	})
}

func TestNewScheduler_ClosedChangesChannelDuringRetryDoesNotSpin(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		syncer := NewMockIOrchestrator(t)
		syncer.EXPECT().SyncProvider(mock.Anything, syncstore.SyncType_Plaid).Return(nil).Once()

		var fail atomic.Bool
		fail.Store(true)
		var loadCalls atomic.Int32
		changes := make(chan struct{})

		sched := NewScheduler(
			syncer,
			func(_ context.Context) (settingsstore.SyncSettings, error) {
				loadCalls.Add(1)
				if fail.Load() {
					return settingsstore.SyncSettings{}, errors.New("db unavailable")
				}
				return settingsstore.SyncSettings{
					Plaid: settingsstore.ProviderSyncSettings{
						Enabled:         true,
						IntervalMinutes: 15,
						TimeoutMinutes:  5,
					},
				}, nil
			},
			changes,
			discardLogger(),
		)

		_, stop := startScheduler(t, sched)
		defer stop()

		synctest.Wait()
		assert.Equal(t, int32(1), loadCalls.Load())

		close(changes)
		synctest.Wait()
		assert.Equal(t, int32(1), loadCalls.Load())

		fail.Store(false)
		time.Sleep(time.Minute - time.Second)
		synctest.Wait()
		assert.Equal(t, int32(1), loadCalls.Load())

		time.Sleep(time.Second)
		synctest.Wait()
		assert.Equal(t, int32(2), loadCalls.Load())

		time.Sleep(15 * time.Minute)
		synctest.Wait()
		syncer.AssertNumberOfCalls(t, "SyncProvider", 1)
	})
}
