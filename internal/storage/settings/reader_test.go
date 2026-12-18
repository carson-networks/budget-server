package settings

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultSyncSettings(t *testing.T) {
	cfg := DefaultSyncSettings()
	assert.Equal(t, SyncSettings{
		Enabled:         false,
		IntervalMinutes: 360,
		TimeoutMinutes:  5,
	}, cfg)
	assert.Equal(t, 360*time.Minute, cfg.Interval())
	assert.Equal(t, 5*time.Minute, cfg.Timeout())
}

func TestDecodeOver_FullJSONOverridesDefaults(t *testing.T) {
	got, err := decodeOver(instanceNamespaceSync, []byte(`{"enabled":true,"interval_minutes":60,"timeout_minutes":10}`), DefaultSyncSettings())
	require.NoError(t, err)
	assert.Equal(t, SyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  10,
	}, got)
}

func TestDecodeOver_MissingFieldKeepsDefault(t *testing.T) {
	got, err := decodeOver(instanceNamespaceSync, []byte(`{"enabled":true}`), DefaultSyncSettings())
	require.NoError(t, err)
	assert.Equal(t, SyncSettings{
		Enabled:         true,
		IntervalMinutes: 360,
		TimeoutMinutes:  5,
	}, got)
}

func TestDecodeOver_UnknownFieldsIgnored(t *testing.T) {
	got, err := decodeOver(instanceNamespaceSync, []byte(`{"enabled":true,"interval_minutes":120,"unknown_field":"ignored"}`), DefaultSyncSettings())
	require.NoError(t, err)
	assert.Equal(t, SyncSettings{
		Enabled:         true,
		IntervalMinutes: 120,
		TimeoutMinutes:  5,
	}, got)
}

func TestDecodeOver_MalformedJSONReturnsError(t *testing.T) {
	_, err := decodeOver(instanceNamespaceSync, []byte(`{not-json`), DefaultSyncSettings())
	require.Error(t, err)
}
