package settings

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultProviderSyncSettings(t *testing.T) {
	cfg := DefaultProviderSyncSettings()
	assert.Equal(t, ProviderSyncSettings{
		Enabled:         false,
		IntervalMinutes: 360,
		TimeoutMinutes:  5,
	}, cfg)
	assert.Equal(t, 360*time.Minute, cfg.Interval())
	assert.Equal(t, 5*time.Minute, cfg.Timeout())
}

func TestDefaultSyncSettings(t *testing.T) {
	cfg := DefaultSyncSettings()
	assert.Equal(t, SyncSettings{
		Plaid: DefaultProviderSyncSettings(),
	}, cfg)
}

func TestDecodeOver_FullJSONOverridesDefaults(t *testing.T) {
	got, err := decodeOver(instanceNamespaceSync, []byte(`{"plaid":{"enabled":true,"interval_minutes":60,"timeout_minutes":10}}`), DefaultSyncSettings())
	require.NoError(t, err)
	assert.Equal(t, SyncSettings{
		Plaid: ProviderSyncSettings{
			Enabled:         true,
			IntervalMinutes: 60,
			TimeoutMinutes:  10,
		},
	}, got)
}

func TestDecodeOver_MissingAndPartialPlaidKeepDefaults(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want SyncSettings
	}{
		{
			name: "empty object keeps defaults",
			raw:  `{}`,
			want: DefaultSyncSettings(),
		},
		{
			name: "null plaid keeps defaults",
			raw:  `{"plaid":null}`,
			want: DefaultSyncSettings(),
		},
		{
			name: "partial plaid keeps remaining defaults",
			raw:  `{"plaid":{"enabled":true}}`,
			want: SyncSettings{
				Plaid: ProviderSyncSettings{
					Enabled:         true,
					IntervalMinutes: 360,
					TimeoutMinutes:  5,
				},
			},
		},
		{
			name: "partial plaid overrides interval and keeps other defaults",
			raw:  `{"plaid":{"interval_minutes":120}}`,
			want: SyncSettings{
				Plaid: ProviderSyncSettings{
					Enabled:         false,
					IntervalMinutes: 120,
					TimeoutMinutes:  5,
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeOver(instanceNamespaceSync, []byte(tt.raw), DefaultSyncSettings())
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDecodeOver_UnknownAndLegacyTopLevelFieldsIgnored(t *testing.T) {
	got, err := decodeOver(instanceNamespaceSync, []byte(`{"enabled":true,"interval_minutes":120,"timeout_minutes":15,"unknown_field":"ignored","plaid":{"enabled":true,"unknown_nested":123}}`), DefaultSyncSettings())
	require.NoError(t, err)
	assert.Equal(t, SyncSettings{
		Plaid: ProviderSyncSettings{
			Enabled:         true,
			IntervalMinutes: 360,
			TimeoutMinutes:  5,
		},
	}, got)
}

func TestDecodeOver_MalformedJSONReturnsError(t *testing.T) {
	_, err := decodeOver(instanceNamespaceSync, []byte(`{not-json`), DefaultSyncSettings())
	require.Error(t, err)
}
