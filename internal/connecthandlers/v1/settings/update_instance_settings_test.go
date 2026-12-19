package v1Settings

import (
	"context"
	"fmt"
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

func TestUpdateInstanceSettings_ProcessesActionAndReturnsLoadedValue(t *testing.T) {
	n := settings.NewNotifier()
	wantAction := &actions.UpdateSyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  10,
		Notifier:        n,
	}
	loaded := settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  10,
	}

	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, wantAction).Return(nil).Once()
	reader := settingsstore.NewMockIInstanceSettingsReader(t)
	reader.EXPECT().GetSync(mock.Anything).Return(loaded, nil).Once()

	res, err := newService(t, op, reader, n).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{
		Namespace: &pb.UpdateInstanceSettingsRequest_Sync{
			Sync: &pb.SyncSettings{Enabled: true, IntervalMinutes: 60, TimeoutMinutes: 10},
		},
	})

	require.NoError(t, err)
	assert.True(t, res.GetSettings().GetSync().GetEnabled())
	assert.Equal(t, int32(60), res.GetSettings().GetSync().GetIntervalMinutes())
	assert.Equal(t, int32(10), res.GetSettings().GetSync().GetTimeoutMinutes())
}

func TestUpdateInstanceSettings_InvalidSyncSettingsIsInvalidArgument(t *testing.T) {
	n := settings.NewNotifier()
	wantAction := &actions.UpdateSyncSettings{
		Enabled:         true,
		IntervalMinutes: 14,
		TimeoutMinutes:  5,
		Notifier:        n,
	}

	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, wantAction).Return(fmt.Errorf("%w: bad interval", actions.ErrInvalidSyncSettings)).Once()

	_, err := newService(t, op, nil, n).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{
		Namespace: &pb.UpdateInstanceSettingsRequest_Sync{
			Sync: &pb.SyncSettings{Enabled: true, IntervalMinutes: 14, TimeoutMinutes: 5},
		},
	})

	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestUpdateInstanceSettings_MissingNamespaceIsInvalidArgument(t *testing.T) {
	op := operator.NewMockIProcessor(t)

	_, err := newService(t, op, nil, settings.NewNotifier()).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{})

	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	op.AssertNotCalled(t, "Process")
}

func TestUpdateInstanceSettings_OperatorErrorIsInternal(t *testing.T) {
	n := settings.NewNotifier()
	wantAction := &actions.UpdateSyncSettings{
		Enabled:         false,
		IntervalMinutes: 60,
		TimeoutMinutes:  5,
		Notifier:        n,
	}

	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, wantAction).Return(assert.AnError).Once()

	_, err := newService(t, op, nil, n).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{
		Namespace: &pb.UpdateInstanceSettingsRequest_Sync{
			Sync: &pb.SyncSettings{IntervalMinutes: 60, TimeoutMinutes: 5},
		},
	})

	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}
