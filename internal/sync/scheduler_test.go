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

	"github.com/gofrs/uuid/v5"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

type capturedLog struct {
	level   logrus.Level
	message string
	err     error
}

type logCapture struct {
	mu      sync.Mutex
	entries []capturedLog
}

func newLogCapture() (*logrus.Logger, *logCapture) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	logger.SetLevel(logrus.DebugLevel)

	capture := &logCapture{}
	logger.AddHook(capture)
	return logger, capture
}

func (c *logCapture) Levels() []logrus.Level {
	return logrus.AllLevels
}

func (c *logCapture) Fire(entry *logrus.Entry) error {
	item := capturedLog{
		level:   entry.Level,
		message: entry.Message,
	}
	if errVal, ok := entry.Data[logrus.ErrorKey].(error); ok {
		item.err = errVal
	}
	c.mu.Lock()
	c.entries = append(c.entries, item)
	c.mu.Unlock()
	return nil
}

func (c *logCapture) snapshot() []capturedLog {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]capturedLog, len(c.entries))
	copy(out, c.entries)
	return out
}

func (c *logCapture) find(level logrus.Level, message string) (capturedLog, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, entry := range c.entries {
		if entry.level == level && entry.message == message {
			return entry, true
		}
	}
	return capturedLog{}, false
}

func (c *logCapture) hasEntry(level logrus.Level, message string) bool {
	_, ok := c.find(level, message)
	return ok
}

type syncCall struct {
	accountIDs  []uuid.UUID
	calledAt    time.Time
	deadline    time.Time
	hasDeadline bool
}

type fakeSyncer struct {
	mu       sync.Mutex
	fn       func(ctx context.Context, accountIDs []uuid.UUID) error
	recorded []syncCall
}

func newFakeSyncer() *fakeSyncer {
	return &fakeSyncer{}
}

func (s *fakeSyncer) Sync(ctx context.Context, accountIDs []uuid.UUID) error {
	deadline, hasDeadline := ctx.Deadline()
	s.mu.Lock()
	s.recorded = append(s.recorded, syncCall{
		accountIDs:  accountIDs,
		calledAt:    time.Now(),
		deadline:    deadline,
		hasDeadline: hasDeadline,
	})
	fn := s.fn
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, accountIDs)
	}
	return nil
}

func (s *fakeSyncer) setFn(fn func(ctx context.Context, accountIDs []uuid.UUID) error) {
	s.mu.Lock()
	s.fn = fn
	s.mu.Unlock()
}

func (s *fakeSyncer) calls() []syncCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]syncCall, len(s.recorded))
	copy(out, s.recorded)
	return out
}

func (s *fakeSyncer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.recorded)
}

type schedulerHarness struct {
	scheduler *Scheduler
	syncer    *fakeSyncer
	logs      *logCapture
	changes   chan struct{}
	loadCalls atomic.Int32

	mu      sync.Mutex
	cfg     settingsstore.SyncSettings
	loadErr error
}

func newSchedulerHarness(initial settingsstore.SyncSettings) *schedulerHarness {
	logger, logs := newLogCapture()
	h := &schedulerHarness{
		syncer:  newFakeSyncer(),
		logs:    logs,
		changes: make(chan struct{}, 4),
		cfg:     initial,
	}
	h.scheduler = NewScheduler(h.syncer, h.load, h.changes, logger)
	return h
}

func (h *schedulerHarness) load(_ context.Context) (settingsstore.SyncSettings, error) {
	h.loadCalls.Add(1)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.loadErr != nil {
		return settingsstore.SyncSettings{}, h.loadErr
	}
	return h.cfg, nil
}

func (h *schedulerHarness) setSettings(cfg settingsstore.SyncSettings) {
	h.mu.Lock()
	h.cfg = cfg
	h.loadErr = nil
	h.mu.Unlock()
}

func (h *schedulerHarness) setLoadError(err error) {
	h.mu.Lock()
	h.loadErr = err
	h.mu.Unlock()
}

// start must be called inside synctest.Test with `defer stop()` so the bubble exits cleanly on early failure.
func (h *schedulerHarness) start(t *testing.T) (context.CancelFunc, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() {
		h.scheduler.Run(ctx)
	})
	return cancel, func() {
		cancel()
		wg.Wait()
	}
}

func TestScheduler_DisabledNeverSyncsThenEnablesOnChange(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{
			Enabled:         false,
			IntervalMinutes: 60,
			TimeoutMinutes:  5,
		})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "automatic sync is disabled"))
		assert.Equal(t, 0, h.syncer.count())

		time.Sleep(24 * time.Hour)
		synctest.Wait()
		assert.Equal(t, 0, h.syncer.count())

		h.setSettings(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 60,
			TimeoutMinutes:  5,
		})
		h.changes <- struct{}{}
		synctest.Wait()
		assert.Equal(t, 0, h.syncer.count())

		time.Sleep(60 * time.Minute)
		synctest.Wait()

		calls := h.syncer.calls()
		require.Len(t, calls, 1)
		assert.Nil(t, calls[0].accountIDs)
	})
}

func TestScheduler_TickPassesNilAccountIDsAndAppliesUpdatedTimeout(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 60,
			TimeoutMinutes:  5,
		})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(60 * time.Minute)
		synctest.Wait()

		calls := h.syncer.calls()
		require.Len(t, calls, 1)
		assert.Nil(t, calls[0].accountIDs)
		require.True(t, calls[0].hasDeadline)
		assert.Equal(t, 5*time.Minute, calls[0].deadline.Sub(calls[0].calledAt))

		h.setSettings(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 60,
			TimeoutMinutes:  15,
		})
		h.changes <- struct{}{}
		synctest.Wait()

		time.Sleep(60 * time.Minute)
		synctest.Wait()

		calls = h.syncer.calls()
		require.Len(t, calls, 2)
		assert.Nil(t, calls[1].accountIDs)
		require.True(t, calls[1].hasDeadline)
		assert.Equal(t, 15*time.Minute, calls[1].deadline.Sub(calls[1].calledAt))
	})
}

func TestScheduler_IntervalChangeRestartsTimer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 60,
			TimeoutMinutes:  5,
		})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(30 * time.Minute)
		synctest.Wait()
		assert.Equal(t, 0, h.syncer.count())

		h.setSettings(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 15,
			TimeoutMinutes:  5,
		})
		h.changes <- struct{}{}
		synctest.Wait()

		time.Sleep(14 * time.Minute)
		synctest.Wait()
		assert.Equal(t, 0, h.syncer.count())

		time.Sleep(time.Minute)
		synctest.Wait()

		calls := h.syncer.calls()
		require.Len(t, calls, 1)
		assert.Nil(t, calls[0].accountIDs)
	})
}

func TestScheduler_DisableWhileWaitingStopsTimerAndPreventsTicks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 60,
			TimeoutMinutes:  5,
		})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()

		h.setSettings(settingsstore.SyncSettings{
			Enabled:         false,
			IntervalMinutes: 60,
			TimeoutMinutes:  5,
		})
		h.changes <- struct{}{}
		synctest.Wait()

		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "automatic sync is disabled"))

		time.Sleep(2 * time.Hour)
		synctest.Wait()
		assert.Equal(t, 0, h.syncer.count())
	})
}

func TestScheduler_ErrSyncInProgressLogsInfoAndContinues(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 30,
			TimeoutMinutes:  5,
		})
		h.syncer.setFn(func(_ context.Context, _ []uuid.UUID) error {
			return ErrSyncInProgress
		})

		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(30 * time.Minute)
		synctest.Wait()

		assert.Equal(t, 1, h.syncer.count())
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled sync skipped: sync already in progress"))

		h.syncer.setFn(nil)
		time.Sleep(30 * time.Minute)
		synctest.Wait()

		assert.Equal(t, 2, h.syncer.count())
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled sync completed"))
		for _, entry := range h.logs.snapshot() {
			assert.NotEqual(t, logrus.ErrorLevel, entry.level)
		}
	})
}

func TestScheduler_ProviderErrorLogsErrorAndContinues(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 30,
			TimeoutMinutes:  5,
		})
		providerErr := errors.New("provider unavailable")
		h.syncer.setFn(func(_ context.Context, _ []uuid.UUID) error {
			return providerErr
		})

		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(30 * time.Minute)
		synctest.Wait()

		assert.Equal(t, 1, h.syncer.count())
		errLog, ok := h.logs.find(logrus.ErrorLevel, "scheduled sync failed")
		require.True(t, ok)
		assert.ErrorIs(t, errLog.err, providerErr)

		h.syncer.setFn(nil)
		time.Sleep(30 * time.Minute)
		synctest.Wait()

		assert.Equal(t, 2, h.syncer.count())
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled sync completed"))
	})
}

func TestScheduler_RunTimeoutWhileParentLiveLogsErrorAndContinues(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 30,
			TimeoutMinutes:  5,
		})
		h.syncer.setFn(func(runCtx context.Context, _ []uuid.UUID) error {
			<-runCtx.Done()
			return runCtx.Err()
		})

		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(30 * time.Minute)
		synctest.Wait()

		assert.Equal(t, 1, h.syncer.count())
		assert.False(t, h.logs.hasEntry(logrus.ErrorLevel, "scheduled sync failed"))

		time.Sleep(5 * time.Minute)
		synctest.Wait()

		errLog, ok := h.logs.find(logrus.ErrorLevel, "scheduled sync failed")
		require.True(t, ok)
		assert.ErrorIs(t, errLog.err, context.DeadlineExceeded)

		h.syncer.setFn(nil)
		time.Sleep(30 * time.Minute)
		synctest.Wait()

		assert.Equal(t, 2, h.syncer.count())
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled sync completed"))
	})
}

func TestScheduler_SettingsLoadErrorRetriesAndRecovers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{})
		loadErr := errors.New("db unavailable")
		h.setLoadError(loadErr)

		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		assert.Equal(t, int32(1), h.loadCalls.Load())
		errLog, ok := h.logs.find(logrus.ErrorLevel, "failed to load sync settings; retrying in 1m")
		require.True(t, ok)
		assert.ErrorIs(t, errLog.err, loadErr)

		h.setSettings(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 30,
			TimeoutMinutes:  5,
		})

		time.Sleep(time.Minute - time.Second)
		synctest.Wait()
		assert.Equal(t, int32(1), h.loadCalls.Load())

		time.Sleep(time.Second)
		synctest.Wait()
		assert.Equal(t, int32(2), h.loadCalls.Load())
		assert.Equal(t, 0, h.syncer.count())

		time.Sleep(30 * time.Minute)
		synctest.Wait()
		assert.Equal(t, 1, h.syncer.count())
	})
}

func TestScheduler_SettingsLoadErrorWakesEarlyOnChange(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{})
		h.setLoadError(errors.New("db unavailable"))

		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		assert.Equal(t, int32(1), h.loadCalls.Load())

		h.setSettings(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 45,
			TimeoutMinutes:  5,
		})
		h.changes <- struct{}{}
		synctest.Wait()

		assert.Equal(t, int32(2), h.loadCalls.Load())
		assert.Equal(t, 0, h.syncer.count())

		time.Sleep(44 * time.Minute)
		synctest.Wait()
		assert.Equal(t, 0, h.syncer.count())

		time.Sleep(time.Minute)
		synctest.Wait()
		assert.Equal(t, 1, h.syncer.count())
	})
}

func TestScheduler_CancelWhileDisabledStopsCleanly(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{Enabled: false})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "automatic sync is disabled"))

		stop()
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled sync stopped"))
	})
}

func TestScheduler_CancelWhileEnabledStopsTimerAndExits(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 60,
			TimeoutMinutes:  5,
		})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()

		stop()
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled sync stopped"))
		assert.Equal(t, 0, h.syncer.count())
	})
}

func TestScheduler_CancelDuringInFlightSyncStopsCleanly(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 60,
			TimeoutMinutes:  5,
		})
		h.syncer.setFn(func(runCtx context.Context, _ []uuid.UUID) error {
			<-runCtx.Done()
			return runCtx.Err()
		})

		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(60 * time.Minute)
		synctest.Wait()

		assert.Equal(t, 1, h.syncer.count())

		stop()
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled sync stopped during shutdown"))
		for _, entry := range h.logs.snapshot() {
			assert.NotEqual(t, logrus.ErrorLevel, entry.level)
		}
	})
}

func TestScheduler_ClosedChangesChannelDoesNotSpin(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{Enabled: false})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "automatic sync is disabled"))

		close(h.changes)
		synctest.Wait()

		stop()
		assert.Equal(t, int32(1), h.loadCalls.Load())
	})
}

func TestScheduler_ClosedChangesChannelWhileEnabledContinuesTicking(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 60,
			TimeoutMinutes:  5,
		})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(20 * time.Minute)
		synctest.Wait()

		close(h.changes)
		synctest.Wait()
		assert.Equal(t, int32(1), h.loadCalls.Load())

		time.Sleep(39 * time.Minute)
		synctest.Wait()
		assert.Equal(t, 0, h.syncer.count())

		time.Sleep(time.Minute)
		synctest.Wait()
		assert.Equal(t, 1, h.syncer.count())

		stop()
		assert.Equal(t, int32(2), h.loadCalls.Load())
	})
}

func TestScheduler_ChangeQueuedDuringInFlightSyncCoalescesLoad(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 60,
			TimeoutMinutes:  5,
		})
		release := make(chan struct{})
		h.syncer.setFn(func(_ context.Context, _ []uuid.UUID) error {
			h.setSettings(settingsstore.SyncSettings{
				Enabled:         true,
				IntervalMinutes: 15,
				TimeoutMinutes:  10,
			})
			h.changes <- struct{}{}
			<-release
			return nil
		})

		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(60 * time.Minute)
		synctest.Wait()

		assert.Equal(t, int32(1), h.loadCalls.Load())
		assert.Equal(t, 1, h.syncer.count())

		h.syncer.setFn(nil)
		close(release)
		synctest.Wait()

		assert.Equal(t, int32(2), h.loadCalls.Load())

		time.Sleep(15 * time.Minute)
		synctest.Wait()

		calls := h.syncer.calls()
		require.Len(t, calls, 2)
		require.True(t, calls[1].hasDeadline)
		assert.Equal(t, 10*time.Minute, calls[1].deadline.Sub(calls[1].calledAt))
	})
}

func TestScheduler_SyncSuccessConcurrentWithCancelLogsCompleted(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness(settingsstore.SyncSettings{
			Enabled:         true,
			IntervalMinutes: 60,
			TimeoutMinutes:  5,
		})
		release := make(chan struct{})
		h.syncer.setFn(func(_ context.Context, _ []uuid.UUID) error {
			<-release
			return nil
		})

		cancel, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(60 * time.Minute)
		synctest.Wait()
		assert.Equal(t, 1, h.syncer.count())

		cancel()
		synctest.Wait()
		close(release)
		stop()

		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled sync completed"))
		assert.False(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled sync stopped during shutdown"))
		assert.Equal(t, int32(1), h.loadCalls.Load())
		for _, entry := range h.logs.snapshot() {
			assert.NotEqual(t, logrus.ErrorLevel, entry.level)
		}
	})
}
