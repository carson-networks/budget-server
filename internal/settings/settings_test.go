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
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

func TestLoadInstance_MissingRowReturnsDefaults(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.EXPECT().GetInstance(mock.Anything, settingsstore.InstanceNamespace_Sync).Return(nil, nil).Once()

	got, err := settings.LoadInstance(context.Background(), reader, settings.DefaultSyncSettings())

	require.NoError(t, err)
	assert.Equal(t, settings.DefaultSyncSettings(), got)
}

func TestLoadInstance_StoredDocumentOverridesDefaults(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.EXPECT().GetInstance(mock.Anything, settingsstore.InstanceNamespace_Sync).Return(&settingsstore.InstanceSetting{
		Namespace: settingsstore.InstanceNamespace_Sync,
		Value:     []byte(`{"enabled":true,"interval_minutes":60,"timeout_minutes":10}`),
	}, nil).Once()

	got, err := settings.LoadInstance(context.Background(), reader, settings.DefaultSyncSettings())

	require.NoError(t, err)
	assert.Equal(t, settings.SyncSettings{Enabled: true, IntervalMinutes: 60, TimeoutMinutes: 10}, got)
}

func TestLoadInstance_MissingFieldKeepsDefault(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.EXPECT().GetInstance(mock.Anything, settingsstore.InstanceNamespace_Sync).Return(&settingsstore.InstanceSetting{
		Namespace: settingsstore.InstanceNamespace_Sync,
		Value:     []byte(`{"enabled":true}`),
	}, nil).Once()

	got, err := settings.LoadInstance(context.Background(), reader, settings.DefaultSyncSettings())

	require.NoError(t, err)
	assert.Equal(t, settings.SyncSettings{Enabled: true, IntervalMinutes: 360, TimeoutMinutes: 5}, got)
}

func TestLoadInstance_UnknownFieldsIgnored(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.EXPECT().GetInstance(mock.Anything, settingsstore.InstanceNamespace_Sync).Return(&settingsstore.InstanceSetting{
		Namespace: settingsstore.InstanceNamespace_Sync,
		Value:     []byte(`{"enabled":true,"from_the_future":42}`),
	}, nil).Once()

	got, err := settings.LoadInstance(context.Background(), reader, settings.DefaultSyncSettings())

	require.NoError(t, err)
	assert.True(t, got.Enabled)
}

func TestLoadInstance_MalformedJSONIsError(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.EXPECT().GetInstance(mock.Anything, settingsstore.InstanceNamespace_Sync).Return(&settingsstore.InstanceSetting{
		Namespace: settingsstore.InstanceNamespace_Sync,
		Value:     []byte(`{not json`),
	}, nil).Once()

	_, err := settings.LoadInstance(context.Background(), reader, settings.DefaultSyncSettings())

	require.Error(t, err)
}

func TestLoadInstance_ReaderErrorIsReturned(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.EXPECT().GetInstance(mock.Anything, settingsstore.InstanceNamespace_Sync).Return(nil, errors.New("db down")).Once()

	_, err := settings.LoadInstance(context.Background(), reader, settings.DefaultSyncSettings())

	require.Error(t, err)
}

func TestSaveInstance_NotifiesOnceAfterSuccess(t *testing.T) {
	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, &actions.SetInstanceSettings{
		Namespace: settingsstore.InstanceNamespace_Sync,
		Value:     []byte(`{"enabled":true,"interval_minutes":60,"timeout_minutes":5}`),
	}).Return(nil).Once()
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeInstance(settingsstore.InstanceNamespace_Sync)
	defer unsub()

	err := settings.SaveInstance(context.Background(), op, n, settings.SyncSettings{Enabled: true, IntervalMinutes: 60, TimeoutMinutes: 5})

	require.NoError(t, err)
	assert.Equal(t, 1, pending(ch))
}

func TestSaveInstance_TwoSavesCollapseIntoOneWakeUp(t *testing.T) {
	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, mock.Anything).Return(nil).Twice()
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeInstance(settingsstore.InstanceNamespace_Sync)
	defer unsub()

	require.NoError(t, settings.SaveInstance(context.Background(), op, n, settings.DefaultSyncSettings()))
	require.NoError(t, settings.SaveInstance(context.Background(), op, n, settings.DefaultSyncSettings()))

	assert.Equal(t, 1, pending(ch))
}

func TestSaveInstance_FailedRunDoesNotNotify(t *testing.T) {
	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, mock.Anything).Return(errors.New("commit failed")).Once()
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeInstance(settingsstore.InstanceNamespace_Sync)
	defer unsub()

	err := settings.SaveInstance(context.Background(), op, n, settings.DefaultSyncSettings())

	require.Error(t, err)
	assert.Equal(t, 0, pending(ch))
}

func TestSaveInstance_InvalidValueSkipsOperatorAndNotify(t *testing.T) {
	op := operator.NewMockIProcessor(t)
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeInstance(settingsstore.InstanceNamespace_Sync)
	defer unsub()

	err := settings.SaveInstance(context.Background(), op, n, settings.SyncSettings{IntervalMinutes: 14, TimeoutMinutes: 5})

	require.Error(t, err)
	assert.ErrorIs(t, err, settings.ErrInvalid)
	assert.Equal(t, 0, pending(ch))
}
