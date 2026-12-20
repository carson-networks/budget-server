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

func TestUpdateInstanceSettings_MissingNamespaceIsInvalidArgument(t *testing.T) {
	op := operator.NewMockIProcessor(t)

	_, err := newService(t, op, nil, settings.NewNotifier()).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{})

	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestUpdateInstanceSettings_OperatorErrors(t *testing.T) {
	tests := []struct {
		name     string
		sync     *pb.SyncSettings
		opErr    error
		wantCode connect.Code
	}{
		{
			name:     "invalid sync settings",
			sync:     &pb.SyncSettings{Enabled: true, IntervalMinutes: 59, TimeoutMinutes: 5},
			opErr:    fmt.Errorf("%w: bad interval", actions.ErrInvalidSyncSettings),
			wantCode: connect.CodeInvalidArgument,
		},
		{
			name:     "unexpected operator error",
			sync:     &pb.SyncSettings{IntervalMinutes: 60, TimeoutMinutes: 5},
			opErr:    assert.AnError,
			wantCode: connect.CodeInternal,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			n := settings.NewNotifier()
			wantAction := &actions.UpdateSyncSettings{
				Enabled:         tc.sync.GetEnabled(),
				IntervalMinutes: int(tc.sync.GetIntervalMinutes()),
				TimeoutMinutes:  int(tc.sync.GetTimeoutMinutes()),
				Notifier:        n,
			}

			op := operator.NewMockIProcessor(t)
			op.EXPECT().Process(mock.Anything, wantAction).Return(tc.opErr).Once()

			_, err := newService(t, op, nil, n).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{
				Namespace: &pb.UpdateInstanceSettingsRequest_Sync{Sync: tc.sync},
			})

			require.Error(t, err)
			assert.Equal(t, tc.wantCode, connect.CodeOf(err))
		})
	}
}

func TestUpdateInstanceSettings_ReloadErrorIsInternal(t *testing.T) {
	n := settings.NewNotifier()
	wantAction := &actions.UpdateSyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  10,
		Notifier:        n,
	}

	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, wantAction).Return(nil).Once()
	reader := settingsstore.NewMockIInstanceSettingsReader(t)
	reader.EXPECT().GetSync(mock.Anything).Return(settingsstore.SyncSettings{}, assert.AnError).Once()

	_, err := newService(t, op, reader, n).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{
		Namespace: &pb.UpdateInstanceSettingsRequest_Sync{
			Sync: &pb.SyncSettings{Enabled: true, IntervalMinutes: 60, TimeoutMinutes: 10},
		},
	})

	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}
