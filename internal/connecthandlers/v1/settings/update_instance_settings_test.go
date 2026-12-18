package v1Settings

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	pb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
	"github.com/carson-networks/budget-server/internal/operator"
	"github.com/carson-networks/budget-server/internal/operator/actions"
	"github.com/carson-networks/budget-server/internal/settings"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

func TestUpdateInstanceSettings_PersistsNotifiesAndReturnsNewValue(t *testing.T) {
	want := settingsstore.SyncSettings{Enabled: true, IntervalMinutes: 60, TimeoutMinutes: 10}
	var stored settingsstore.SyncSettings

	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, &actions.UpdateSyncSettings{Settings: want}).
		Run(func(_ context.Context, action actions.IAction) {
			stored = action.(*actions.UpdateSyncSettings).Settings
		}).Return(nil).Once()
	reader := settingsstore.NewMockIInstanceSettingsReader(t)
	reader.EXPECT().GetSync(mock.Anything).
		RunAndReturn(func(context.Context) (settingsstore.SyncSettings, error) {
			return stored, nil
		}).Once()
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeSync()
	defer unsub()

	res, err := newService(t, op, reader, n).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{
		Namespace: &pb.UpdateInstanceSettingsRequest_Sync{Sync: &pb.SyncSettings{Enabled: true, IntervalMinutes: 60, TimeoutMinutes: 10}},
	})

	require.NoError(t, err)
	assert.Equal(t, want, stored)
	assert.True(t, res.GetSettings().GetSync().GetEnabled())
	assert.Equal(t, int32(60), res.GetSettings().GetSync().GetIntervalMinutes())
	assert.Equal(t, int32(10), res.GetSettings().GetSync().GetTimeoutMinutes())
	assert.Len(t, ch, 1)
}

func TestUpdateInstanceSettings_InvalidIntervalIsInvalidArgumentAndNotSaved(t *testing.T) {
	op := operator.NewMockIProcessor(t)
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeSync()
	defer unsub()

	_, err := newService(t, op, nil, n).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{
		Namespace: &pb.UpdateInstanceSettingsRequest_Sync{Sync: &pb.SyncSettings{Enabled: true, IntervalMinutes: 14, TimeoutMinutes: 5}},
	})

	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	assert.Len(t, ch, 0)
}

func TestUpdateInstanceSettings_MissingNamespaceIsInvalidArgument(t *testing.T) {
	op := operator.NewMockIProcessor(t)

	_, err := newService(t, op, nil, settings.NewNotifier()).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{})

	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestUpdateInstanceSettings_OperatorErrorIsInternalAndDoesNotNotify(t *testing.T) {
	cfg := settingsstore.SyncSettings{IntervalMinutes: 60, TimeoutMinutes: 5}
	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, &actions.UpdateSyncSettings{Settings: cfg}).Return(assert.AnError).Once()
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeSync()
	defer unsub()

	_, err := newService(t, op, nil, n).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{
		Namespace: &pb.UpdateInstanceSettingsRequest_Sync{Sync: &pb.SyncSettings{IntervalMinutes: 60, TimeoutMinutes: 5}},
	})

	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	assert.Len(t, ch, 0)
}
