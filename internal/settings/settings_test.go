package settings_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/settings"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

func TestLoadInstance_MissingRowReturnsDefaults(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.On("GetInstance", mock.Anything, "sync").Return(nil, nil).Once()

	got, err := settings.LoadInstance(context.Background(), reader, settings.DefaultSyncSettings())

	require.NoError(t, err)
	assert.Equal(t, settings.DefaultSyncSettings(), got)
}

func TestLoadInstance_StoredDocumentOverridesDefaults(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.On("GetInstance", mock.Anything, "sync").Return(&settingsstore.InstanceSetting{
		Namespace: "sync",
		Value:     []byte(`{"enabled":true,"interval_minutes":60,"timeout_minutes":10}`),
	}, nil).Once()

	got, err := settings.LoadInstance(context.Background(), reader, settings.DefaultSyncSettings())

	require.NoError(t, err)
	assert.Equal(t, settings.SyncSettings{Enabled: true, IntervalMinutes: 60, TimeoutMinutes: 10}, got)
}

func TestLoadInstance_MissingFieldKeepsDefault(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.On("GetInstance", mock.Anything, "sync").Return(&settingsstore.InstanceSetting{
		Namespace: "sync",
		Value:     []byte(`{"enabled":true}`),
	}, nil).Once()

	got, err := settings.LoadInstance(context.Background(), reader, settings.DefaultSyncSettings())

	require.NoError(t, err)
	assert.Equal(t, settings.SyncSettings{Enabled: true, IntervalMinutes: 360, TimeoutMinutes: 5}, got)
}

func TestLoadInstance_UnknownFieldsIgnored(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.On("GetInstance", mock.Anything, "sync").Return(&settingsstore.InstanceSetting{
		Namespace: "sync",
		Value:     []byte(`{"enabled":true,"from_the_future":42}`),
	}, nil).Once()

	got, err := settings.LoadInstance(context.Background(), reader, settings.DefaultSyncSettings())

	require.NoError(t, err)
	assert.True(t, got.Enabled)
}

func TestLoadInstance_MalformedJSONIsError(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.On("GetInstance", mock.Anything, "sync").Return(&settingsstore.InstanceSetting{
		Namespace: "sync",
		Value:     []byte(`{not json`),
	}, nil).Once()

	_, err := settings.LoadInstance(context.Background(), reader, settings.DefaultSyncSettings())

	require.Error(t, err)
}

func TestLoadInstance_ReaderErrorIsReturned(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.On("GetInstance", mock.Anything, "sync").Return(nil, errors.New("db down")).Once()

	_, err := settings.LoadInstance(context.Background(), reader, settings.DefaultSyncSettings())

	require.Error(t, err)
}
