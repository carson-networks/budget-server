package sync

import (
	"context"
	"errors"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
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
	signal  chan capturedLog
}

func newLogCapture() (*logrus.Logger, *logCapture) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	logger.SetLevel(logrus.DebugLevel)

	capture := &logCapture{
		signal: make(chan capturedLog, 64),
	}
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
	select {
	case c.signal <- item:
	default:
	}
	return nil
}

func (c *logCapture) snapshot() []capturedLog {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]capturedLog, len(c.entries))
	copy(out, c.entries)
	return out
}

func (c *logCapture) waitFor(t *testing.T, level logrus.Level, message string) capturedLog {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		select {
		case item := <-c.signal:
			if item.level == level && item.message == message {
				return item
			}
		case <-timeout:
			t.Fatalf("timed out waiting for log level=%s message=%q; got=%+v", level, message, c.snapshot())
			return capturedLog{}
		}
	}
}

type fakeTimer struct {
	duration time.Duration
	ch       chan time.Time
	stopped  atomic.Bool
	stopCh   chan struct{}
	stopOnce sync.Once
}

func newFakeTimer(d time.Duration) *fakeTimer {
	return &fakeTimer{
		duration: d,
		ch:       make(chan time.Time, 1),
		stopCh:   make(chan struct{}),
	}
}

func (t *fakeTimer) C() <-chan time.Time { return t.ch }

func (t *fakeTimer) Stop() bool {
	wasActive := !t.stopped.Swap(true)
	t.stopOnce.Do(func() { close(t.stopCh) })
	return wasActive
}

func (t *fakeTimer) fire() {
	t.stopped.Store(true)
	t.ch <- time.Now()
}

type syncCall struct {
	accountIDs  []uuid.UUID
	deadline    time.Time
	hasDeadline bool
}

type fakeSyncer struct {
	mu    sync.Mutex
	fn    func(ctx context.Context, accountIDs []uuid.UUID) error
	calls chan syncCall
	count atomic.Int32
}

func newFakeSyncer() *fakeSyncer {
	return &fakeSyncer{
		calls: make(chan syncCall, 16),
	}
}

func (s *fakeSyncer) Sync(ctx context.Context, accountIDs []uuid.UUID) error {
	deadline, hasDeadline := ctx.Deadline()
	s.count.Add(1)
	s.calls <- syncCall{
		accountIDs:  accountIDs,
		deadline:    deadline,
		hasDeadline: hasDeadline,
	}
	s.mu.Lock()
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

type schedulerHarness struct {
	scheduler *Scheduler
	syncer    *fakeSyncer
	logs      *logCapture
	changes   chan struct{}
	timers    chan *fakeTimer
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
		timers:  make(chan *fakeTimer, 16),
		cfg:     initial,
	}
	h.scheduler = NewScheduler(h.syncer, h.load, h.changes, logger)
	h.scheduler.newTimer = func(d time.Duration) schedulerTimer {
		timer := newFakeTimer(d)
		h.timers <- timer
		return timer
	}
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

func (h *schedulerHarness) start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.scheduler.Run(ctx)
	}()
	return done
}

func await[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for value")
		var zero T
		return zero
	}
}

func awaitClosed(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for channel close")
	}
}

func TestScheduler_DisabledNeverSyncsThenEnablesOnChange(t *testing.T) {
	h := newSchedulerHarness(settingsstore.SyncSettings{
		Enabled:         false,
		IntervalMinutes: 60,
		TimeoutMinutes:  5,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := h.start(ctx)

	h.logs.waitFor(t, logrus.InfoLevel, "automatic sync is disabled")
	assert.Equal(t, int32(0), h.syncer.count.Load())
	assert.Empty(t, h.timers)

	h.setSettings(settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  5,
	})
	h.changes <- struct{}{}

	timer := await(t, h.timers)
	assert.Equal(t, 60*time.Minute, timer.duration)
	assert.Equal(t, int32(0), h.syncer.count.Load())

	timer.fire()
	call := await(t, h.syncer.calls)
	assert.Nil(t, call.accountIDs)

	cancel()
	awaitClosed(t, done)
}

func TestScheduler_TickPassesNilAccountIDsAndAppliesUpdatedTimeout(t *testing.T) {
	h := newSchedulerHarness(settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  5,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := h.start(ctx)

	firstTimer := await(t, h.timers)
	firstTimer.fire()

	firstCall := await(t, h.syncer.calls)
	assert.Nil(t, firstCall.accountIDs)
	require.True(t, firstCall.hasDeadline)
	remaining := time.Until(firstCall.deadline)
	assert.Greater(t, remaining, 4*time.Minute+55*time.Second)
	assert.LessOrEqual(t, remaining, 5*time.Minute)

	// Drain the next timer started after the first run completes.
	secondTimer := await(t, h.timers)

	h.setSettings(settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  15,
	})
	h.changes <- struct{}{}

	awaitClosed(t, secondTimer.stopCh)
	thirdTimer := await(t, h.timers)
	thirdTimer.fire()

	secondCall := await(t, h.syncer.calls)
	assert.Nil(t, secondCall.accountIDs)
	require.True(t, secondCall.hasDeadline)
	remaining = time.Until(secondCall.deadline)
	assert.Greater(t, remaining, 14*time.Minute+55*time.Second)
	assert.LessOrEqual(t, remaining, 15*time.Minute)

	cancel()
	awaitClosed(t, done)
}

func TestScheduler_IntervalChangeRestartsTimer(t *testing.T) {
	h := newSchedulerHarness(settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  5,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := h.start(ctx)

	firstTimer := await(t, h.timers)
	assert.Equal(t, 60*time.Minute, firstTimer.duration)

	h.setSettings(settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 15,
		TimeoutMinutes:  5,
	})
	h.changes <- struct{}{}

	awaitClosed(t, firstTimer.stopCh)
	assert.True(t, firstTimer.stopped.Load())

	secondTimer := await(t, h.timers)
	assert.Equal(t, 15*time.Minute, secondTimer.duration)

	secondTimer.fire()
	call := await(t, h.syncer.calls)
	assert.Nil(t, call.accountIDs)

	cancel()
	awaitClosed(t, done)
}

func TestScheduler_DisableWhileWaitingStopsTimerAndPreventsTicks(t *testing.T) {
	h := newSchedulerHarness(settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  5,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := h.start(ctx)

	timer := await(t, h.timers)
	assert.Equal(t, 60*time.Minute, timer.duration)

	h.setSettings(settingsstore.SyncSettings{
		Enabled:         false,
		IntervalMinutes: 60,
		TimeoutMinutes:  5,
	})
	h.changes <- struct{}{}

	awaitClosed(t, timer.stopCh)
	h.logs.waitFor(t, logrus.InfoLevel, "automatic sync is disabled")
	assert.Equal(t, int32(0), h.syncer.count.Load())
	assert.Empty(t, h.timers)

	cancel()
	awaitClosed(t, done)
}

func TestScheduler_ErrSyncInProgressLogsInfoAndContinues(t *testing.T) {
	h := newSchedulerHarness(settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 30,
		TimeoutMinutes:  5,
	})
	h.syncer.setFn(func(_ context.Context, _ []uuid.UUID) error {
		return ErrSyncInProgress
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := h.start(ctx)

	firstTimer := await(t, h.timers)
	firstTimer.fire()
	await(t, h.syncer.calls)

	h.logs.waitFor(t, logrus.InfoLevel, "scheduled sync skipped: sync already in progress")

	h.syncer.setFn(nil)
	secondTimer := await(t, h.timers)
	secondTimer.fire()
	await(t, h.syncer.calls)

	h.logs.waitFor(t, logrus.InfoLevel, "scheduled sync completed")
	for _, entry := range h.logs.snapshot() {
		assert.NotEqual(t, logrus.ErrorLevel, entry.level)
	}

	cancel()
	awaitClosed(t, done)
}

func TestScheduler_ProviderErrorLogsErrorAndContinues(t *testing.T) {
	h := newSchedulerHarness(settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 30,
		TimeoutMinutes:  5,
	})
	providerErr := errors.New("provider unavailable")
	h.syncer.setFn(func(_ context.Context, _ []uuid.UUID) error {
		return providerErr
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := h.start(ctx)

	firstTimer := await(t, h.timers)
	firstTimer.fire()
	await(t, h.syncer.calls)

	errLog := h.logs.waitFor(t, logrus.ErrorLevel, "scheduled sync failed")
	assert.ErrorIs(t, errLog.err, providerErr)

	h.syncer.setFn(nil)
	secondTimer := await(t, h.timers)
	secondTimer.fire()
	await(t, h.syncer.calls)

	h.logs.waitFor(t, logrus.InfoLevel, "scheduled sync completed")

	cancel()
	awaitClosed(t, done)
}

func TestScheduler_RunTimeoutWhileParentLiveLogsErrorAndContinues(t *testing.T) {
	h := newSchedulerHarness(settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 30,
		TimeoutMinutes:  5,
	})
	h.syncer.setFn(func(_ context.Context, _ []uuid.UUID) error {
		return context.DeadlineExceeded
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := h.start(ctx)

	firstTimer := await(t, h.timers)
	firstTimer.fire()
	await(t, h.syncer.calls)

	errLog := h.logs.waitFor(t, logrus.ErrorLevel, "scheduled sync failed")
	assert.ErrorIs(t, errLog.err, context.DeadlineExceeded)

	h.syncer.setFn(nil)
	secondTimer := await(t, h.timers)
	secondTimer.fire()
	await(t, h.syncer.calls)

	h.logs.waitFor(t, logrus.InfoLevel, "scheduled sync completed")

	cancel()
	awaitClosed(t, done)
}

func TestScheduler_SettingsLoadErrorRetriesAndRecovers(t *testing.T) {
	h := newSchedulerHarness(settingsstore.SyncSettings{})
	loadErr := errors.New("db unavailable")
	h.setLoadError(loadErr)

	ctx, cancel := context.WithCancel(context.Background())
	done := h.start(ctx)

	retryTimer := await(t, h.timers)
	assert.Equal(t, time.Minute, retryTimer.duration)
	errLog := h.logs.waitFor(t, logrus.ErrorLevel, "failed to load sync settings; retrying in 1m")
	assert.ErrorIs(t, errLog.err, loadErr)

	h.setSettings(settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 30,
		TimeoutMinutes:  5,
	})
	retryTimer.fire()

	syncTimer := await(t, h.timers)
	assert.Equal(t, 30*time.Minute, syncTimer.duration)
	syncTimer.fire()
	await(t, h.syncer.calls)

	cancel()
	awaitClosed(t, done)
}

func TestScheduler_SettingsLoadErrorWakesEarlyOnChange(t *testing.T) {
	h := newSchedulerHarness(settingsstore.SyncSettings{})
	h.setLoadError(errors.New("db unavailable"))

	ctx, cancel := context.WithCancel(context.Background())
	done := h.start(ctx)

	retryTimer := await(t, h.timers)
	assert.Equal(t, time.Minute, retryTimer.duration)

	h.setSettings(settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 45,
		TimeoutMinutes:  5,
	})
	h.changes <- struct{}{}

	awaitClosed(t, retryTimer.stopCh)
	syncTimer := await(t, h.timers)
	assert.Equal(t, 45*time.Minute, syncTimer.duration)

	cancel()
	awaitClosed(t, done)
}

func TestScheduler_CancelWhileDisabledStopsCleanly(t *testing.T) {
	h := newSchedulerHarness(settingsstore.SyncSettings{Enabled: false})
	ctx, cancel := context.WithCancel(context.Background())
	done := h.start(ctx)

	h.logs.waitFor(t, logrus.InfoLevel, "automatic sync is disabled")

	cancel()
	awaitClosed(t, done)
}

func TestScheduler_CancelWhileEnabledStopsTimerAndExits(t *testing.T) {
	h := newSchedulerHarness(settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  5,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := h.start(ctx)

	timer := await(t, h.timers)
	cancel()

	awaitClosed(t, timer.stopCh)
	awaitClosed(t, done)
}

func TestScheduler_CancelDuringInFlightSyncStopsCleanly(t *testing.T) {
	h := newSchedulerHarness(settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  5,
	})
	inFlight := make(chan struct{})
	h.syncer.setFn(func(ctx context.Context, _ []uuid.UUID) error {
		close(inFlight)
		<-ctx.Done()
		return ctx.Err()
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := h.start(ctx)

	timer := await(t, h.timers)
	timer.fire()

	awaitClosed(t, inFlight)
	cancel()

	awaitClosed(t, done)
	h.logs.waitFor(t, logrus.InfoLevel, "scheduled sync stopped during shutdown")
	for _, entry := range h.logs.snapshot() {
		assert.NotEqual(t, logrus.ErrorLevel, entry.level)
	}
}

func TestScheduler_ClosedChangesChannelDoesNotSpin(t *testing.T) {
	h := newSchedulerHarness(settingsstore.SyncSettings{Enabled: false})
	ctx, cancel := context.WithCancel(context.Background())
	done := h.start(ctx)

	h.logs.waitFor(t, logrus.InfoLevel, "automatic sync is disabled")
	close(h.changes)
	runtime.Gosched()

	cancel()
	awaitClosed(t, done)
	assert.Equal(t, int32(1), h.loadCalls.Load())
}
