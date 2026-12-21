package v1Settings

import (
	"context"
	"errors"
	"io"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	settingspb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
	"github.com/carson-networks/budget-server/internal/connecthandlers/v1"
	"github.com/carson-networks/budget-server/internal/logging"
	"github.com/carson-networks/budget-server/internal/operator"
	"github.com/carson-networks/budget-server/internal/operator/actions"
	"github.com/carson-networks/budget-server/internal/settings"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

func TestToProtoSync_MapsPlaidProvider(t *testing.T) {
	cfg := settingsstore.SyncSettings{
		Plaid: settingsstore.ProviderSyncSettings{
			Enabled:         true,
			IntervalMinutes: 120,
			TimeoutMinutes:  15,
		},
	}

	got := toProtoSync(cfg)
	require.NotNil(t, got)
	require.NotNil(t, got.GetPlaid())
	assert.True(t, got.GetPlaid().GetEnabled())
	assert.Equal(t, int32(120), got.GetPlaid().GetIntervalMinutes())
	assert.Equal(t, int32(15), got.GetPlaid().GetTimeoutMinutes())
}

func TestUpdateInstanceSettings_ValidationErrors(t *testing.T) {
	tests := []struct {
		name string
		req  *settingspb.UpdateInstanceSettingsRequest
	}{
		{
			name: "missing namespace",
			req:  &settingspb.UpdateInstanceSettingsRequest{},
		},
		{
			name: "nil sync namespace",
			req: &settingspb.UpdateInstanceSettingsRequest{
				Namespace: &settingspb.UpdateInstanceSettingsRequest_Sync{
					Sync: nil,
				},
			},
		},
		{
			name: "nil plaid settings",
			req: &settingspb.UpdateInstanceSettingsRequest{
				Namespace: &settingspb.UpdateInstanceSettingsRequest_Sync{
					Sync: &settingspb.SyncSettings{
						Plaid: nil,
					},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mockOp := operator.NewMockIProcessor(t)
			svc := &Service{Deps: connecthandlers.Deps{Operator: mockOp}}

			_, err := svc.UpdateInstanceSettings(context.Background(), tc.req)
			require.Error(t, err)
			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			mockOp.AssertNotCalled(t, "Process")
		})
	}
}

func TestUpdateInstanceSettings_DispatchesSyncActionAndLogsMetadata(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	logData := logging.NewLogData(logger)
	ctx := logging.WithLogData(context.Background(), logData)

	notifier := settings.NewNotifier()
	sentinelErr := errors.New("stop before storage reload")
	mockOp := operator.NewMockIProcessor(t)
	mockOp.EXPECT().Process(mock.Anything, &actions.UpdateSyncSettings{
		Settings: settingsstore.SyncSettings{
			Plaid: settingsstore.ProviderSyncSettings{
				Enabled:         true,
				IntervalMinutes: 120,
				TimeoutMinutes:  10,
			},
		},
		Notifier: notifier,
	}).Return(sentinelErr).Once()

	svc := &Service{Deps: connecthandlers.Deps{
		Operator:         mockOp,
		SettingsNotifier: notifier,
	}}
	_, err := svc.UpdateInstanceSettings(ctx, &settingspb.UpdateInstanceSettingsRequest{
		Namespace: &settingspb.UpdateInstanceSettingsRequest_Sync{
			Sync: &settingspb.SyncSettings{
				Plaid: &settingspb.ProviderSyncSettings{
					Enabled:         true,
					IntervalMinutes: 120,
					TimeoutMinutes:  10,
				},
			},
		},
	})
	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	mockOp.AssertExpectations(t)

	fields := logData.Log().Data
	assert.Equal(t, "sync", fields["namespace"])
	assert.Contains(t, fields, "updateInstanceSettingsMs")
}

func TestUpdateInstanceSettings_MapsActionErrors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode connect.Code
	}{
		{
			name:     "invalid sync settings",
			err:      actions.ErrInvalidSyncSettings,
			wantCode: connect.CodeInvalidArgument,
		},
		{
			name:     "internal error",
			err:      errors.New("db down"),
			wantCode: connect.CodeInternal,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mockOp := operator.NewMockIProcessor(t)
			mockOp.EXPECT().Process(mock.Anything, mock.AnythingOfType("*actions.UpdateSyncSettings")).
				Return(tc.err).Once()

			svc := &Service{Deps: connecthandlers.Deps{Operator: mockOp}}
			_, err := svc.UpdateInstanceSettings(context.Background(), &settingspb.UpdateInstanceSettingsRequest{
				Namespace: &settingspb.UpdateInstanceSettingsRequest_Sync{
					Sync: &settingspb.SyncSettings{
						Plaid: &settingspb.ProviderSyncSettings{
							Enabled:         true,
							IntervalMinutes: 120,
							TimeoutMinutes:  10,
						},
					},
				},
			})
			require.Error(t, err)
			assert.Equal(t, tc.wantCode, connect.CodeOf(err))
		})
	}
}
