package sync

import (
	"context"
	"errors"
	"io"
	"maps"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/scheduler"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

type capturedLog struct {
	level   logrus.Level
	message string
	err     error
	fields  logrus.Fields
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
		fields:  make(logrus.Fields, len(entry.Data)),
	}
	maps.Copy(item.fields, entry.Data)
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
		logger, _ := newLogCapture()
		syncer := &fakeSyncer{}
		sched := NewScheduler(
			syncer,
			func(_ context.Context) (settingsstore.SyncSettings, error) {
				return settingsstore.SyncSettings{
					Enabled:         true,
					IntervalMinutes: 30,
					TimeoutMinutes:  7,
				}, nil
			},
			nil,
			logger,
		)

		stop := startScheduler(t, sched)
		defer stop()

		synctest.Wait()
		assert.Empty(t, syncer.calls())

		time.Sleep(29 * time.Minute)
		synctest.Wait()
		assert.Empty(t, syncer.calls())

		time.Sleep(time.Minute)
		synctest.Wait()

		calls := syncer.calls()
		require.Len(t, calls, 1)
		assert.Nil(t, calls[0].accountIDs)
		require.True(t, calls[0].hasDeadline)
		assert.Equal(t, 7*time.Minute, calls[0].deadline.Sub(calls[0].calledAt))
	})
}

func TestNewScheduler_ErrSyncInProgressLoggedAsSkipped(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		logger, logs := newLogCapture()
		syncer := &fakeSyncer{}
		syncer.setFn(func(_ context.Context, _ []uuid.UUID) error {
			return ErrSyncInProgress
		})
		sched := NewScheduler(
			syncer,
			func(_ context.Context) (settingsstore.SyncSettings, error) {
				return settingsstore.SyncSettings{
					Enabled:         true,
					IntervalMinutes: 15,
					TimeoutMinutes:  5,
				}, nil
			},
			nil,
			logger,
		)

		stop := startScheduler(t, sched)
		defer stop()

		synctest.Wait()
		time.Sleep(15 * time.Minute)
		synctest.Wait()

		require.Len(t, syncer.calls(), 1)
		skippedLog, ok := logs.find(logrus.InfoLevel, "scheduled job skipped")
		require.True(t, ok)
		assert.Equal(t, "sync", skippedLog.fields["job"])
		assert.Contains(t, skippedLog.fields["reason"], ErrSyncInProgress.Error())
		_, hasErrField := skippedLog.fields[logrus.ErrorKey]
		assert.False(t, hasErrField)

		syncer.setFn(nil)
		time.Sleep(15 * time.Minute)
		synctest.Wait()

		require.Len(t, syncer.calls(), 2)
		completedLog, ok := logs.find(logrus.InfoLevel, "scheduled job completed")
		require.True(t, ok)
		assert.Equal(t, "sync", completedLog.fields["job"])
		for _, entry := range logs.snapshot() {
			assert.NotEqual(t, logrus.ErrorLevel, entry.level)
		}
	})
}

func TestNewScheduler_PropagatesLoadSettingsError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		logger, logs := newLogCapture()
		syncer := &fakeSyncer{}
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
					Enabled:         true,
					IntervalMinutes: 20,
					TimeoutMinutes:  5,
				}, nil
			},
			nil,
			logger,
		)

		stop := startScheduler(t, sched)
		defer stop()

		synctest.Wait()
		assert.Equal(t, int32(1), loadCalls.Load())
		errLog, ok := logs.find(logrus.ErrorLevel, "failed to load schedule; retrying in 1m")
		require.True(t, ok)
		assert.Equal(t, "sync", errLog.fields["job"])
		assert.ErrorIs(t, errLog.err, loadErr)

		fail.Store(false)
		time.Sleep(time.Minute)
		synctest.Wait()
		assert.Equal(t, int32(2), loadCalls.Load())
		assert.Empty(t, syncer.calls())

		time.Sleep(20 * time.Minute)
		synctest.Wait()
		require.Len(t, syncer.calls(), 1)
	})
}
