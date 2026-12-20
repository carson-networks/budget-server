package scheduler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type schedulerHarness struct {
	scheduler *Scheduler
	changes   chan struct{}
	loadCalls atomic.Int32

	mu       sync.Mutex
	schedule Schedule
	loadErr  error
	jobFn    func(context.Context) error
	timeouts []time.Duration
}

func newSchedulerHarness(name string, initial Schedule) *schedulerHarness {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	h := &schedulerHarness{
		changes:  make(chan struct{}, 4),
		schedule: initial,
	}
	h.scheduler = New(Config{
		Name:         name,
		Run:          h.runJob,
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

func (h *schedulerHarness) runJob(ctx context.Context) error {
	timeout := time.Duration(-1)
	if deadline, ok := ctx.Deadline(); ok {
		timeout = deadline.Sub(time.Now())
	}
	h.mu.Lock()
	h.timeouts = append(h.timeouts, timeout)
	fn := h.jobFn
	h.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return nil
}

func (h *schedulerHarness) setJobFn(fn func(context.Context) error) {
	h.mu.Lock()
	h.jobFn = fn
	h.mu.Unlock()
}

func (h *schedulerHarness) jobCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.timeouts)
}

func (h *schedulerHarness) jobTimeouts() []time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]time.Duration, len(h.timeouts))
	copy(out, h.timeouts)
	return out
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

func (h *schedulerHarness) notify(schedule Schedule) {
	h.setSchedule(schedule)
	h.changes <- struct{}{}
	synctest.Wait()
}

func (h *schedulerHarness) advance(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// start must be called inside synctest.Test; cleanup stops the scheduler before the bubble exits.
func (h *schedulerHarness) start(t *testing.T) (context.CancelFunc, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() {
		h.scheduler.Run(ctx)
	})
	stop := func() {
		cancel()
		wg.Wait()
	}
	t.Cleanup(stop)
	synctest.Wait()
	return cancel, stop
}

func TestNew(t *testing.T) {
	t.Parallel()

	noopRun := func(context.Context) error { return nil }
	noopLoad := func(context.Context) (Schedule, error) { return Schedule{}, nil }

	assert.Panics(t, func() { New(Config{LoadSchedule: noopLoad}) })
	assert.Panics(t, func() { New(Config{Run: noopRun}) })

	s := New(Config{Run: noopRun, LoadSchedule: noopLoad})
	assert.Equal(t, "job", s.name)
	assert.NotNil(t, s.logger)
}

func TestScheduler_ScheduleLifecycle(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{
			Enabled:  false,
			Interval: 60 * time.Minute,
			Timeout:  5 * time.Minute,
		})
		h.start(t)

		// Disabled schedule never ticks.
		h.advance(24 * time.Hour)
		assert.Equal(t, 0, h.jobCount())

		// Enabling starts the interval timer and applies the configured timeout.
		h.notify(Schedule{Enabled: true, Interval: 60 * time.Minute, Timeout: 5 * time.Minute})
		assert.Equal(t, 0, h.jobCount())

		h.advance(60 * time.Minute)
		require.Equal(t, []time.Duration{5 * time.Minute}, h.jobTimeouts())

		// Updating interval and timeout mid-wait restarts the timer and applies the new timeout.
		h.advance(30 * time.Minute)
		assert.Equal(t, 1, h.jobCount())

		h.notify(Schedule{Enabled: true, Interval: 15 * time.Minute, Timeout: 10 * time.Minute})
		h.advance(14 * time.Minute)
		assert.Equal(t, 1, h.jobCount())

		h.advance(time.Minute)
		require.Equal(t, []time.Duration{5 * time.Minute, 10 * time.Minute}, h.jobTimeouts())

		// Disabling while waiting stops the timer and prevents further ticks.
		h.notify(Schedule{Enabled: false, Interval: 15 * time.Minute, Timeout: 10 * time.Minute})
		h.advance(2 * time.Hour)
		assert.Equal(t, 2, h.jobCount())
	})
}

func TestScheduler_RunOutcomesContinueNextTick(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		jobFn     func(errCh chan<- error) func(context.Context) error
		extraWait time.Duration
		wantErr   error
	}{
		{
			name: "ErrSkipped",
			jobFn: func(_ chan<- error) func(context.Context) error {
				return func(_ context.Context) error {
					return fmt.Errorf("%w: already running", ErrSkipped)
				}
			},
		},
		{
			name: "job error",
			jobFn: func(_ chan<- error) func(context.Context) error {
				return func(_ context.Context) error {
					return errors.New("upstream unavailable")
				}
			},
		},
		{
			name: "per-run timeout while parent live",
			jobFn: func(errCh chan<- error) func(context.Context) error {
				return func(runCtx context.Context) error {
					<-runCtx.Done()
					errCh <- runCtx.Err()
					return runCtx.Err()
				}
			},
			extraWait: 5 * time.Minute,
			wantErr:   context.DeadlineExceeded,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				errCh := make(chan error, 1)
				h := newSchedulerHarness("backup", Schedule{
					Enabled:  true,
					Interval: 30 * time.Minute,
					Timeout:  5 * time.Minute,
				})
				h.setJobFn(tc.jobFn(errCh))
				h.start(t)

				h.advance(30 * time.Minute)
				assert.Equal(t, 1, h.jobCount())

				if tc.extraWait > 0 {
					assert.Empty(t, errCh)
					h.advance(tc.extraWait)
					assert.ErrorIs(t, <-errCh, tc.wantErr)
				}

				h.setJobFn(nil)
				h.advance(30 * time.Minute)
				assert.Equal(t, 2, h.jobCount())
			})
		})
	}
}

func TestScheduler_RetryAndRecovery(t *testing.T) {
	t.Parallel()

	modes := []struct {
		name  string
		setup func() *schedulerHarness
	}{
		{
			name: "load error",
			setup: func() *schedulerHarness {
				h := newSchedulerHarness("backup", Schedule{})
				h.setLoadError(errors.New("db unavailable"))
				return h
			},
		},
		{
			name: "invalid schedule",
			setup: func() *schedulerHarness {
				return newSchedulerHarness("backup", Schedule{Enabled: true, Interval: 0, Timeout: 5 * time.Minute})
			},
		},
	}

	for _, mode := range modes {
		t.Run(mode.name+"/retries after 1m", func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h := mode.setup()
				h.start(t)

				assert.Equal(t, int32(1), h.loadCalls.Load())
				assert.Equal(t, 0, h.jobCount())

				h.setSchedule(Schedule{Enabled: true, Interval: 30 * time.Minute, Timeout: 5 * time.Minute})
				h.advance(time.Minute - time.Second)
				assert.Equal(t, int32(1), h.loadCalls.Load())

				h.advance(time.Second)
				assert.Equal(t, int32(2), h.loadCalls.Load())
				assert.Equal(t, 0, h.jobCount())

				h.advance(30 * time.Minute)
				assert.Equal(t, 1, h.jobCount())
			})
		})

		t.Run(mode.name+"/wakes early on change", func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h := mode.setup()
				h.start(t)

				assert.Equal(t, int32(1), h.loadCalls.Load())
				h.notify(Schedule{Enabled: true, Interval: 20 * time.Minute, Timeout: 5 * time.Minute})
				assert.Equal(t, int32(2), h.loadCalls.Load())
				assert.Equal(t, 0, h.jobCount())

				h.advance(19 * time.Minute)
				assert.Equal(t, 0, h.jobCount())

				h.advance(time.Minute)
				assert.Equal(t, 1, h.jobCount())
			})
		})
	}
}

func TestScheduler_InvalidScheduleVariants(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		schedule Schedule
	}{
		{"zero interval", Schedule{Enabled: true, Interval: 0, Timeout: 5 * time.Minute}},
		{"negative interval", Schedule{Enabled: true, Interval: -time.Minute, Timeout: 5 * time.Minute}},
		{"zero timeout", Schedule{Enabled: true, Interval: 30 * time.Minute, Timeout: 0}},
		{"negative timeout", Schedule{Enabled: true, Interval: 30 * time.Minute, Timeout: -time.Minute}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h := newSchedulerHarness("backup", tc.schedule)
				h.start(t)

				h.advance(time.Minute - time.Second)
				assert.Equal(t, int32(1), h.loadCalls.Load())
				assert.Equal(t, 0, h.jobCount())
			})
		})
	}
}

func TestScheduler_Cancellation(t *testing.T) {
	t.Parallel()

	t.Run("while disabled", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			h := newSchedulerHarness("backup", Schedule{Enabled: false})
			_, stop := h.start(t)

			stop()
			assert.Equal(t, 0, h.jobCount())
		})
	})

	t.Run("while enabled", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			h := newSchedulerHarness("backup", Schedule{Enabled: true, Interval: 60 * time.Minute, Timeout: 5 * time.Minute})
			_, stop := h.start(t)

			stop()
			assert.Equal(t, 0, h.jobCount())
		})
	})

	t.Run("during in-flight job", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			h := newSchedulerHarness("backup", Schedule{Enabled: true, Interval: 60 * time.Minute, Timeout: 5 * time.Minute})
			errCh := make(chan error, 1)
			h.setJobFn(func(runCtx context.Context) error {
				<-runCtx.Done()
				errCh <- runCtx.Err()
				return runCtx.Err()
			})
			_, stop := h.start(t)

			h.advance(60 * time.Minute)
			assert.Equal(t, 1, h.jobCount())

			stop()
			assert.ErrorIs(t, <-errCh, context.Canceled)
			assert.Equal(t, int32(1), h.loadCalls.Load())
		})
	})

	t.Run("job succeeds concurrently with cancel", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			h := newSchedulerHarness("backup", Schedule{Enabled: true, Interval: 60 * time.Minute, Timeout: 5 * time.Minute})
			release := make(chan struct{})
			h.setJobFn(func(_ context.Context) error {
				<-release
				return nil
			})
			cancel, stop := h.start(t)

			h.advance(60 * time.Minute)
			assert.Equal(t, 1, h.jobCount())

			cancel()
			synctest.Wait()
			close(release)
			stop()

			assert.Equal(t, int32(1), h.loadCalls.Load())
		})
	})
}

func TestScheduler_ClosedChangesChannel(t *testing.T) {
	t.Parallel()

	t.Run("while disabled does not spin", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			h := newSchedulerHarness("backup", Schedule{Enabled: false})
			_, stop := h.start(t)

			close(h.changes)
			synctest.Wait()

			stop()
			assert.Equal(t, int32(1), h.loadCalls.Load())
		})
	})

	t.Run("while enabled continues ticking", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			h := newSchedulerHarness("backup", Schedule{Enabled: true, Interval: 60 * time.Minute, Timeout: 5 * time.Minute})
			_, stop := h.start(t)

			h.advance(20 * time.Minute)
			close(h.changes)
			synctest.Wait()
			assert.Equal(t, int32(1), h.loadCalls.Load())

			h.advance(39 * time.Minute)
			assert.Equal(t, 0, h.jobCount())

			h.advance(time.Minute)
			assert.Equal(t, 1, h.jobCount())

			stop()
			assert.Equal(t, int32(2), h.loadCalls.Load())
		})
	})
}

func TestScheduler_ChangeQueuedDuringInFlightJobCoalescesLoad(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSchedulerHarness("backup", Schedule{Enabled: true, Interval: 60 * time.Minute, Timeout: 5 * time.Minute})
		release := make(chan struct{})
		h.setJobFn(func(_ context.Context) error {
			h.setSchedule(Schedule{Enabled: true, Interval: 15 * time.Minute, Timeout: 10 * time.Minute})
			h.changes <- struct{}{}
			<-release
			return nil
		})
		h.start(t)

		h.advance(60 * time.Minute)
		assert.Equal(t, int32(1), h.loadCalls.Load())
		assert.Equal(t, 1, h.jobCount())

		h.setJobFn(nil)
		close(release)
		synctest.Wait()
		assert.Equal(t, int32(2), h.loadCalls.Load())

		h.advance(15 * time.Minute)
		require.Equal(t, []time.Duration{5 * time.Minute, 10 * time.Minute}, h.jobTimeouts())
	})
}
