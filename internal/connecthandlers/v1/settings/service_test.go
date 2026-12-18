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
	"github.com/carson-networks/budget-server/internal/operator/actions"
	"github.com/carson-networks/budget-server/internal/settings"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

func newService(op operator.IProcessor, reader settingsstore.ISettingsReader, n *settings.Notifier) *Service {
	return &Service{Deps: connecthandlers.Deps{Operator: op, Notifier: n}, Reader: reader}
}

func TestGetInstanceSettings_ReturnsDefaultsWhenNothingSaved(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.On("GetInstance", mock.Anything, "sync").Return(nil, nil).Once()

	res, err := newService(nil, reader, nil).GetInstanceSettings(context.Background(), &pb.GetInstanceSettingsRequest{})

	require.NoError(t, err)
	require.NotNil(t, res.GetSettings().GetSync())
	assert.False(t, res.GetSettings().GetSync().GetEnabled())
	assert.Equal(t, int32(360), res.GetSettings().GetSync().GetIntervalMinutes())
	assert.Equal(t, int32(5), res.GetSettings().GetSync().GetTimeoutMinutes())
}

func TestGetInstanceSettings_ReflectsSavedValue(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.On("GetInstance", mock.Anything, "sync").Return(&settingsstore.InstanceSetting{
		Namespace: "sync",
		Value:     []byte(`{"enabled":true,"interval_minutes":60,"timeout_minutes":10}`),
	}, nil).Once()

	res, err := newService(nil, reader, nil).GetInstanceSettings(context.Background(), &pb.GetInstanceSettingsRequest{})

	require.NoError(t, err)
	assert.True(t, res.GetSettings().GetSync().GetEnabled())
	assert.Equal(t, int32(60), res.GetSettings().GetSync().GetIntervalMinutes())
	assert.Equal(t, int32(10), res.GetSettings().GetSync().GetTimeoutMinutes())
}

func TestGetInstanceSettings_ReaderErrorIsInternal(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.On("GetInstance", mock.Anything, "sync").Return(nil, assert.AnError).Once()

	_, err := newService(nil, reader, nil).GetInstanceSettings(context.Background(), &pb.GetInstanceSettingsRequest{})

	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

// storedReader reads back whatever the fake operator stored, standing in for the database.
type storedReader struct {
	settingsstore.ISettingsReader
	value []byte
}

func (r *storedReader) GetInstance(context.Context, string) (*settingsstore.InstanceSetting, error) {
	return &settingsstore.InstanceSetting{Namespace: "sync", Value: r.value}, nil
}

func TestUpdateInstanceSettings_PersistsNotifiesAndReturnsNewValue(t *testing.T) {
	reader := &storedReader{}
	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, mock.AnythingOfType("*actions.SetInstanceSettings")).
		Run(func(_ context.Context, action actions.IAction) {
			a := action.(*actions.SetInstanceSettings)
			assert.Equal(t, "sync", a.Namespace)
			reader.value = a.Value
		}).Return(nil).Once()
	n := settings.NewNotifier()
	ch, unsub := n.Subscribe("sync")
	defer unsub()

	res, err := newService(op, reader, n).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{
		Namespace: &pb.UpdateInstanceSettingsRequest_Sync{Sync: &pb.SyncSettings{Enabled: true, IntervalMinutes: 60, TimeoutMinutes: 10}},
	})

	require.NoError(t, err)
	assert.JSONEq(t, `{"enabled":true,"interval_minutes":60,"timeout_minutes":10}`, string(reader.value))
	assert.True(t, res.GetSettings().GetSync().GetEnabled())
	assert.Equal(t, int32(60), res.GetSettings().GetSync().GetIntervalMinutes())
	assert.Equal(t, int32(10), res.GetSettings().GetSync().GetTimeoutMinutes())
	assert.Len(t, ch, 1)
}

func TestUpdateInstanceSettings_InvalidIntervalIsInvalidArgumentAndNotSaved(t *testing.T) {
	op := operator.NewMockIProcessor(t)
	n := settings.NewNotifier()
	ch, unsub := n.Subscribe("sync")
	defer unsub()

	_, err := newService(op, nil, n).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{
		Namespace: &pb.UpdateInstanceSettingsRequest_Sync{Sync: &pb.SyncSettings{Enabled: true, IntervalMinutes: 14, TimeoutMinutes: 5}},
	})

	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	assert.Len(t, ch, 0)
}

func TestUpdateInstanceSettings_MissingNamespaceIsInvalidArgument(t *testing.T) {
	op := operator.NewMockIProcessor(t)

	_, err := newService(op, nil, settings.NewNotifier()).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{})

	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestUpdateInstanceSettings_OperatorErrorIsInternalAndDoesNotNotify(t *testing.T) {
	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, mock.AnythingOfType("*actions.SetInstanceSettings")).Return(assert.AnError).Once()
	n := settings.NewNotifier()
	ch, unsub := n.Subscribe("sync")
	defer unsub()

	_, err := newService(op, nil, n).UpdateInstanceSettings(context.Background(), &pb.UpdateInstanceSettingsRequest{
		Namespace: &pb.UpdateInstanceSettingsRequest_Sync{Sync: &pb.SyncSettings{IntervalMinutes: 60, TimeoutMinutes: 5}},
	})

	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	assert.Len(t, ch, 0)
}
