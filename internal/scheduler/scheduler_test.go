package scheduler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func (c *logCapture) hasEntry(level logrus.Level, message string) bool {
	_, ok := c.find(level, message)
	return ok
}

type jobCall struct {
	calledAt    time.Time
	deadline    time.Time
	hasDeadline bool
}

type fakeJob struct {
	mu       sync.Mutex
	fn       func(ctx context.Context) error
	recorded []jobCall
}

func newFakeJob() *fakeJob {
	return &fakeJob{}
}

func (j *fakeJob) run(ctx context.Context) error {
	deadline, hasDeadline := ctx.Deadline()
	j.mu.Lock()
	j.recorded = append(j.recorded, jobCall{
		calledAt:    time.Now(),
		deadline:    deadline,
		hasDeadline: hasDeadline,
	})
	fn := j.fn
	j.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return nil
}

func (j *fakeJob) setFn(fn func(ctx context.Context) error) {
	j.mu.Lock()
	j.fn = fn
	j.mu.Unlock()
}

func (j *fakeJob) calls() []jobCall {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]jobCall, len(j.recorded))
	copy(out, j.recorded)
	return out
}

func (j *fakeJob) count() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.recorded)
}

type schedulerHarness struct {
	scheduler *Scheduler
	job       *fakeJob
	logs      *logCapture
	changes   chan struct{}
	loadCalls atomic.Int32

	mu       sync.Mutex
	schedule Schedule
	loadErr  error
}

func newSchedulerHarness(name string, initial Schedule) *schedulerHarness {
	logger, logs := newLogCapture()
	h := &schedulerHarness{
		job:      newFakeJob(),
		logs:     logs,
		changes:  make(chan struct{}, 4),
		schedule: initial,
	}
	h.scheduler = New(Config{
		Name:         name,
		Run:          h.job.run,
		LoadSchedule: h.load,
		Changes:      h.changes,
		Logger:       logger,
	})
	return h
}

func (h *schedulerHarness) load(_ context.Context) (Schedule, error) {
	h.loadCalls.Add(1)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.loadErr != nil {
		return Schedule{}, h.loadErr
	}
	return h.schedule, nil
}

func (h *schedulerHarness) setSchedule(schedule Schedule) {
	h.mu.Lock()
	h.schedule = schedule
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

func TestNew_PanicsOnNilCallbacks(t *testing.T) {
	t.Parallel()

	noopRun := func(context.Context) error { return nil }
	noopLoad := func(context.Context) (Schedule, error) { return Schedule{}, nil }

	tests := []struct {
		name string
		cfg  Config
	}{
		{
			name: "nil Run",
			cfg:  Config{LoadSchedule: noopLoad},
		},
		{
			name: "nil LoadSchedule",
			cfg:  Config{Run: noopRun},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Panics(t, func() {
				New(tc.cfg)
			})
		})
	}
}

func TestScheduler_DisabledNeverRunsThenEnablesOnChange(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("", Schedule{
			Enabled:  false,
			Interval: 60 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		disabledLog, ok := h.logs.find(logrus.InfoLevel, "scheduled job disabled")
		require.True(t, ok)
		assert.Equal(t, "job", disabledLog.fields["job"])
		assert.Equal(t, 0, h.job.count())

		time.Sleep(24 * time.Hour)
		synctest.Wait()
		assert.Equal(t, 0, h.job.count())

		h.setSchedule(Schedule{
			Enabled:  true,
			Interval: 60 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		h.changes <- struct{}{}
		synctest.Wait()
		assert.Equal(t, 0, h.job.count())

		time.Sleep(60 * time.Minute)
		synctest.Wait()

		require.Len(t, h.job.calls(), 1)
	})
}

func TestScheduler_TickAppliesUpdatedTimeout(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{
			Enabled:  true,
			Interval: 60 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(60 * time.Minute)
		synctest.Wait()

		calls := h.job.calls()
		require.Len(t, calls, 1)
		require.True(t, calls[0].hasDeadline)
		assert.Equal(t, 5*time.Minute, calls[0].deadline.Sub(calls[0].calledAt))

		h.setSchedule(Schedule{
			Enabled:  true,
			Interval: 60 * time.Minute,
			Timeout:  15 * time.Minute,
		})
		h.changes <- struct{}{}
		synctest.Wait()

		time.Sleep(60 * time.Minute)
		synctest.Wait()

		calls = h.job.calls()
		require.Len(t, calls, 2)
		require.True(t, calls[1].hasDeadline)
		assert.Equal(t, 15*time.Minute, calls[1].deadline.Sub(calls[1].calledAt))
	})
}

func TestScheduler_IntervalChangeRestartsTimer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{
			Enabled:  true,
			Interval: 60 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(30 * time.Minute)
		synctest.Wait()
		assert.Equal(t, 0, h.job.count())

		h.setSchedule(Schedule{
			Enabled:  true,
			Interval: 15 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		h.changes <- struct{}{}
		synctest.Wait()

		time.Sleep(14 * time.Minute)
		synctest.Wait()
		assert.Equal(t, 0, h.job.count())

		time.Sleep(time.Minute)
		synctest.Wait()

		require.Len(t, h.job.calls(), 1)
	})
}

func TestScheduler_DisableWhileWaitingStopsTimerAndPreventsTicks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{
			Enabled:  true,
			Interval: 60 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()

		h.setSchedule(Schedule{
			Enabled:  false,
			Interval: 60 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		h.changes <- struct{}{}
		synctest.Wait()

		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled job disabled"))

		time.Sleep(2 * time.Hour)
		synctest.Wait()
		assert.Equal(t, 0, h.job.count())
	})
}

func TestScheduler_ErrSkippedLogsInfoAndContinues(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{
			Enabled:  true,
			Interval: 30 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		h.job.setFn(func(_ context.Context) error {
			return fmt.Errorf("%w: already running", ErrSkipped)
		})

		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(30 * time.Minute)
		synctest.Wait()

		assert.Equal(t, 1, h.job.count())
		skippedLog, ok := h.logs.find(logrus.InfoLevel, "scheduled job skipped")
		require.True(t, ok)
		assert.Equal(t, "backup", skippedLog.fields["job"])
		assert.Contains(t, skippedLog.fields["reason"], "already running")
		_, hasErrField := skippedLog.fields[logrus.ErrorKey]
		assert.False(t, hasErrField)

		h.job.setFn(nil)
		time.Sleep(30 * time.Minute)
		synctest.Wait()

		assert.Equal(t, 2, h.job.count())
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled job completed"))
		for _, entry := range h.logs.snapshot() {
			assert.NotEqual(t, logrus.ErrorLevel, entry.level)
		}
	})
}

func TestScheduler_JobErrorLogsErrorAndContinues(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{
			Enabled:  true,
			Interval: 30 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		jobErr := errors.New("upstream unavailable")
		h.job.setFn(func(_ context.Context) error {
			return jobErr
		})

		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(30 * time.Minute)
		synctest.Wait()

		assert.Equal(t, 1, h.job.count())
		errLog, ok := h.logs.find(logrus.ErrorLevel, "scheduled job failed")
		require.True(t, ok)
		assert.Equal(t, "backup", errLog.fields["job"])
		assert.ErrorIs(t, errLog.err, jobErr)

		h.job.setFn(nil)
		time.Sleep(30 * time.Minute)
		synctest.Wait()

		assert.Equal(t, 2, h.job.count())
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled job completed"))
	})
}

func TestScheduler_RunTimeoutWhileParentLiveLogsErrorAndContinues(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{
			Enabled:  true,
			Interval: 30 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		h.job.setFn(func(runCtx context.Context) error {
			<-runCtx.Done()
			return runCtx.Err()
		})

		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(30 * time.Minute)
		synctest.Wait()

		assert.Equal(t, 1, h.job.count())
		assert.False(t, h.logs.hasEntry(logrus.ErrorLevel, "scheduled job failed"))

		time.Sleep(5 * time.Minute)
		synctest.Wait()

		errLog, ok := h.logs.find(logrus.ErrorLevel, "scheduled job failed")
		require.True(t, ok)
		assert.Equal(t, "backup", errLog.fields["job"])
		assert.ErrorIs(t, errLog.err, context.DeadlineExceeded)

		h.job.setFn(nil)
		time.Sleep(30 * time.Minute)
		synctest.Wait()

		assert.Equal(t, 2, h.job.count())
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled job completed"))
	})
}

func TestScheduler_ScheduleLoadErrorRetriesAndRecovers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{})
		loadErr := errors.New("db unavailable")
		h.setLoadError(loadErr)

		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		assert.Equal(t, int32(1), h.loadCalls.Load())
		errLog, ok := h.logs.find(logrus.ErrorLevel, "failed to load schedule; retrying in 1m")
		require.True(t, ok)
		assert.Equal(t, "backup", errLog.fields["job"])
		assert.ErrorIs(t, errLog.err, loadErr)

		h.setSchedule(Schedule{
			Enabled:  true,
			Interval: 30 * time.Minute,
			Timeout:  5 * time.Minute,
		})

		time.Sleep(time.Minute - time.Second)
		synctest.Wait()
		assert.Equal(t, int32(1), h.loadCalls.Load())

		time.Sleep(time.Second)
		synctest.Wait()
		assert.Equal(t, int32(2), h.loadCalls.Load())
		assert.Equal(t, 0, h.job.count())

		time.Sleep(30 * time.Minute)
		synctest.Wait()
		assert.Equal(t, 1, h.job.count())
	})
}

func TestScheduler_ScheduleLoadErrorWakesEarlyOnChange(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{})
		h.setLoadError(errors.New("db unavailable"))

		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		assert.Equal(t, int32(1), h.loadCalls.Load())

		h.setSchedule(Schedule{
			Enabled:  true,
			Interval: 45 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		h.changes <- struct{}{}
		synctest.Wait()

		assert.Equal(t, int32(2), h.loadCalls.Load())
		assert.Equal(t, 0, h.job.count())

		time.Sleep(44 * time.Minute)
		synctest.Wait()
		assert.Equal(t, 0, h.job.count())

		time.Sleep(time.Minute)
		synctest.Wait()
		assert.Equal(t, 1, h.job.count())
	})
}

func TestScheduler_InvalidEnabledScheduleLogsErrorRetriesAndRecovers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		schedule Schedule
	}{
		{
			name: "zero interval",
			schedule: Schedule{
				Enabled:  true,
				Interval: 0,
				Timeout:  5 * time.Minute,
			},
		},
		{
			name: "negative interval",
			schedule: Schedule{
				Enabled:  true,
				Interval: -time.Minute,
				Timeout:  5 * time.Minute,
			},
		},
		{
			name: "zero timeout",
			schedule: Schedule{
				Enabled:  true,
				Interval: 30 * time.Minute,
				Timeout:  0,
			},
		},
		{
			name: "negative timeout",
			schedule: Schedule{
				Enabled:  true,
				Interval: 30 * time.Minute,
				Timeout:  -time.Minute,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h := newSchedulerHarness("backup", tc.schedule)
				_, stop := h.start(t)
				defer stop()

				synctest.Wait()
				assert.Equal(t, int32(1), h.loadCalls.Load())
				assert.Equal(t, 0, h.job.count())

				errLog, ok := h.logs.find(logrus.ErrorLevel, "invalid schedule")
				require.True(t, ok)
				assert.Equal(t, "backup", errLog.fields["job"])
				assert.Equal(t, tc.schedule.Interval.String(), errLog.fields["interval"])
				assert.Equal(t, tc.schedule.Timeout.String(), errLog.fields["timeout"])

				h.setSchedule(Schedule{
					Enabled:  true,
					Interval: 30 * time.Minute,
					Timeout:  5 * time.Minute,
				})

				time.Sleep(time.Minute - time.Second)
				synctest.Wait()
				assert.Equal(t, int32(1), h.loadCalls.Load())
				assert.Equal(t, 0, h.job.count())

				time.Sleep(time.Second)
				synctest.Wait()
				assert.Equal(t, int32(2), h.loadCalls.Load())
				assert.Equal(t, 0, h.job.count())

				time.Sleep(30 * time.Minute)
				synctest.Wait()
				assert.Equal(t, 1, h.job.count())
			})
		})
	}
}

func TestScheduler_InvalidEnabledScheduleWakesEarlyOnChange(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{
			Enabled:  true,
			Interval: 0,
			Timeout:  5 * time.Minute,
		})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		assert.Equal(t, int32(1), h.loadCalls.Load())
		assert.True(t, h.logs.hasEntry(logrus.ErrorLevel, "invalid schedule"))

		h.setSchedule(Schedule{
			Enabled:  true,
			Interval: 20 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		h.changes <- struct{}{}
		synctest.Wait()

		assert.Equal(t, int32(2), h.loadCalls.Load())
		assert.Equal(t, 0, h.job.count())

		time.Sleep(19 * time.Minute)
		synctest.Wait()
		assert.Equal(t, 0, h.job.count())

		time.Sleep(time.Minute)
		synctest.Wait()
		assert.Equal(t, 1, h.job.count())
	})
}

func TestScheduler_CancelWhileDisabledStopsCleanly(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{Enabled: false})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled job disabled"))

		stop()
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled job stopped"))
	})
}

func TestScheduler_CancelWhileEnabledStopsTimerAndExits(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{
			Enabled:  true,
			Interval: 60 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()

		stop()
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled job stopped"))
		assert.Equal(t, 0, h.job.count())
	})
}

func TestScheduler_CancelDuringInFlightJobStopsCleanly(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{
			Enabled:  true,
			Interval: 60 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		h.job.setFn(func(runCtx context.Context) error {
			<-runCtx.Done()
			return runCtx.Err()
		})

		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(60 * time.Minute)
		synctest.Wait()

		assert.Equal(t, 1, h.job.count())

		stop()
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled job stopped during shutdown"))
		for _, entry := range h.logs.snapshot() {
			assert.NotEqual(t, logrus.ErrorLevel, entry.level)
		}
	})
}

func TestScheduler_ClosedChangesChannelDoesNotSpin(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{Enabled: false})
		_, stop := h.start(t)
		defer stop()

		synctest.Wait()
		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled job disabled"))

		close(h.changes)
		synctest.Wait()

		stop()
		assert.Equal(t, int32(1), h.loadCalls.Load())
	})
}

func TestScheduler_ClosedChangesChannelWhileEnabledContinuesTicking(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{
			Enabled:  true,
			Interval: 60 * time.Minute,
			Timeout:  5 * time.Minute,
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
		assert.Equal(t, 0, h.job.count())

		time.Sleep(time.Minute)
		synctest.Wait()
		assert.Equal(t, 1, h.job.count())

		stop()
		assert.Equal(t, int32(2), h.loadCalls.Load())
	})
}

func TestScheduler_ChangeQueuedDuringInFlightJobCoalescesLoad(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{
			Enabled:  true,
			Interval: 60 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		release := make(chan struct{})
		h.job.setFn(func(_ context.Context) error {
			h.setSchedule(Schedule{
				Enabled:  true,
				Interval: 15 * time.Minute,
				Timeout:  10 * time.Minute,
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
		assert.Equal(t, 1, h.job.count())

		h.job.setFn(nil)
		close(release)
		synctest.Wait()

		assert.Equal(t, int32(2), h.loadCalls.Load())

		time.Sleep(15 * time.Minute)
		synctest.Wait()

		calls := h.job.calls()
		require.Len(t, calls, 2)
		require.True(t, calls[1].hasDeadline)
		assert.Equal(t, 10*time.Minute, calls[1].deadline.Sub(calls[1].calledAt))
	})
}

func TestScheduler_JobSuccessConcurrentWithCancelLogsCompleted(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{
			Enabled:  true,
			Interval: 60 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		release := make(chan struct{})
		h.job.setFn(func(_ context.Context) error {
			<-release
			return nil
		})

		cancel, stop := h.start(t)
		defer stop()

		synctest.Wait()
		time.Sleep(60 * time.Minute)
		synctest.Wait()
		assert.Equal(t, 1, h.job.count())

		cancel()
		synctest.Wait()
		close(release)
		stop()

		assert.True(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled job completed"))
		assert.False(t, h.logs.hasEntry(logrus.InfoLevel, "scheduled job stopped during shutdown"))
		assert.Equal(t, int32(1), h.loadCalls.Load())
		for _, entry := range h.logs.snapshot() {
			assert.NotEqual(t, logrus.ErrorLevel, entry.level)
		}
	})
}
