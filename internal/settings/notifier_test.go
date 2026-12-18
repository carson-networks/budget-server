package settings_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/operator"
	"github.com/carson-networks/budget-server/internal/operator/actions"
	"github.com/carson-networks/budget-server/internal/settings"
)

func pending(ch <-chan struct{}) int {
	n := 0
	for {
		select {
		case <-ch:
			n++
		default:
			return n
		}
	}
}

func TestNotifier_NotifyReachesOnlyMatchingNamespace(t *testing.T) {
	n := settings.NewNotifier()
	syncCh, unsubSync := n.Subscribe("sync")
	defer unsubSync()
	otherCh, unsubOther := n.Subscribe("other")
	defer unsubOther()

	n.Notify("sync")

	assert.Equal(t, 1, pending(syncCh))
	assert.Equal(t, 0, pending(otherCh))
}

func TestNotifier_RepeatedNotifiesCollapseAndNeverBlock(t *testing.T) {
	n := settings.NewNotifier()
	ch, unsub := n.Subscribe("sync")
	defer unsub()

	n.Notify("sync")
	n.Notify("sync")
	n.Notify("sync")

	assert.Equal(t, 1, pending(ch))
}

func TestNotifier_UnsubscribeStopsSignals(t *testing.T) {
	n := settings.NewNotifier()
	ch, unsub := n.Subscribe("sync")
	unsub()

	n.Notify("sync")

	assert.Equal(t, 0, pending(ch))
}

func TestSaveInstance_NotifiesOnceAfterSuccess(t *testing.T) {
	op := operator.NewMockIProcessor(t)
	op.On("Process", mock.Anything, &actions.SetInstanceSettings{
		Namespace: "sync",
		Value:     []byte(`{"enabled":true,"interval_minutes":60,"timeout_minutes":5}`),
	}).Return(nil).Once()
	n := settings.NewNotifier()
	ch, unsub := n.Subscribe("sync")
	defer unsub()

	err := settings.SaveInstance(context.Background(), op, n, settings.SyncSettings{Enabled: true, IntervalMinutes: 60, TimeoutMinutes: 5})

	require.NoError(t, err)
	assert.Equal(t, 1, pending(ch))
}

func TestSaveInstance_TwoSavesCollapseIntoOneWakeUp(t *testing.T) {
	op := operator.NewMockIProcessor(t)
	op.On("Process", mock.Anything, mock.Anything).Return(nil).Twice()
	n := settings.NewNotifier()
	ch, unsub := n.Subscribe("sync")
	defer unsub()

	require.NoError(t, settings.SaveInstance(context.Background(), op, n, settings.DefaultSyncSettings()))
	require.NoError(t, settings.SaveInstance(context.Background(), op, n, settings.DefaultSyncSettings()))

	assert.Equal(t, 1, pending(ch))
}

func TestSaveInstance_FailedRunDoesNotNotify(t *testing.T) {
	op := operator.NewMockIProcessor(t)
	op.On("Process", mock.Anything, mock.Anything).Return(errors.New("commit failed")).Once()
	n := settings.NewNotifier()
	ch, unsub := n.Subscribe("sync")
	defer unsub()

	err := settings.SaveInstance(context.Background(), op, n, settings.DefaultSyncSettings())

	require.Error(t, err)
	assert.Equal(t, 0, pending(ch))
}

func TestSaveInstance_InvalidValueSkipsOperatorAndNotify(t *testing.T) {
	op := operator.NewMockIProcessor(t)
	n := settings.NewNotifier()
	ch, unsub := n.Subscribe("sync")
	defer unsub()

	err := settings.SaveInstance(context.Background(), op, n, settings.SyncSettings{IntervalMinutes: 14, TimeoutMinutes: 5})

	require.Error(t, err)
	assert.True(t, errors.Is(err, settings.ErrInvalid))
	assert.Equal(t, 0, pending(ch))
}
