package v1Settings

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	pb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
	"github.com/carson-networks/budget-server/internal/connecthandlers/v1"
	"github.com/carson-networks/budget-server/internal/operator"
	"github.com/carson-networks/budget-server/internal/settings"
	"github.com/carson-networks/budget-server/internal/storage"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

// newService wires reader in as the storage reader's InstanceSettings; a nil reader leaves Storage unset so any read fails the test.
func newService(t *testing.T, op operator.IProcessor, reader settingsstore.IInstanceSettingsReader, n *settings.Notifier) *Service {
	deps := connecthandlers.Deps{Operator: op, Notifier: n}
	if reader != nil {
		store := connecthandlers.NewMockIStorage(t)
		store.EXPECT().Read().Return(&storage.Reader{InstanceSettings: reader})
		deps.Storage = store
	}
	return &Service{Deps: deps}
}

func TestGetInstanceSettings_ReturnsDefaultsWhenNothingSaved(t *testing.T) {
	reader := settingsstore.NewMockIInstanceSettingsReader(t)
	reader.EXPECT().GetSync(mock.Anything).Return(settingsstore.DefaultSyncSettings(), nil).Once()

	res, err := newService(t, nil, reader, nil).GetInstanceSettings(context.Background(), &pb.GetInstanceSettingsRequest{})

	require.NoError(t, err)
	require.NotNil(t, res.GetSettings().GetSync())
	assert.False(t, res.GetSettings().GetSync().GetEnabled())
	assert.Equal(t, int32(360), res.GetSettings().GetSync().GetIntervalMinutes())
	assert.Equal(t, int32(5), res.GetSettings().GetSync().GetTimeoutMinutes())
}

func TestGetInstanceSettings_ReflectsSavedValue(t *testing.T) {
	reader := settingsstore.NewMockIInstanceSettingsReader(t)
	reader.EXPECT().GetSync(mock.Anything).Return(settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  10,
	}, nil).Once()

	res, err := newService(t, nil, reader, nil).GetInstanceSettings(context.Background(), &pb.GetInstanceSettingsRequest{})

	require.NoError(t, err)
	assert.True(t, res.GetSettings().GetSync().GetEnabled())
	assert.Equal(t, int32(60), res.GetSettings().GetSync().GetIntervalMinutes())
	assert.Equal(t, int32(10), res.GetSettings().GetSync().GetTimeoutMinutes())
}

func TestGetInstanceSettings_ReaderErrorIsInternal(t *testing.T) {
	reader := settingsstore.NewMockIInstanceSettingsReader(t)
	reader.EXPECT().GetSync(mock.Anything).Return(settingsstore.SyncSettings{}, assert.AnError).Once()

	_, err := newService(t, nil, reader, nil).GetInstanceSettings(context.Background(), &pb.GetInstanceSettingsRequest{})

	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}
