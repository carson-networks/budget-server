package settings

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProviderSyncSettingsDurations(t *testing.T) {
	cfg := ProviderSyncSettings{
		IntervalMinutes: 360,
		TimeoutMinutes:  5,
	}
	assert.Equal(t, 360*time.Minute, cfg.Interval())
	assert.Equal(t, 5*time.Minute, cfg.Timeout())

	var zero ProviderSyncSettings
	assert.Equal(t, time.Duration(0), zero.Interval())
	assert.Equal(t, time.Duration(0), zero.Timeout())
}

func TestDecode_FullJSON(t *testing.T) {
	got, err := decode[SyncSettings](instanceNamespaceSync, []byte(`{"plaid":{"enabled":true,"interval_minutes":60,"timeout_minutes":10}}`))
	require.NoError(t, err)
	assert.Equal(t, SyncSettings{
		Plaid: ProviderSyncSettings{
			Enabled:         true,
			IntervalMinutes: 60,
			TimeoutMinutes:  10,
		},
	}, got)
}

func TestDecode_MissingAndPartialPlaidStayZero(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want SyncSettings
	}{
		{
			name: "empty object stays empty",
			raw:  `{}`,
			want: SyncSettings{},
		},
		{
			name: "null plaid stays empty",
			raw:  `{"plaid":null}`,
			want: SyncSettings{},
		},
		{
			name: "partial plaid leaves omitted fields zero",
			raw:  `{"plaid":{"enabled":true}}`,
			want: SyncSettings{
				Plaid: ProviderSyncSettings{
					Enabled: true,
				},
			},
		},
		{
			name: "partial plaid overrides interval and leaves other fields zero",
			raw:  `{"plaid":{"interval_minutes":120}}`,
			want: SyncSettings{
				Plaid: ProviderSyncSettings{
					IntervalMinutes: 120,
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decode[SyncSettings](instanceNamespaceSync, []byte(tt.raw))
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDecode_UnknownAndLegacyTopLevelFieldsIgnored(t *testing.T) {
	got, err := decode[SyncSettings](instanceNamespaceSync, []byte(`{"enabled":true,"interval_minutes":120,"timeout_minutes":15,"unknown_field":"ignored","plaid":{"enabled":true,"unknown_nested":123}}`))
	require.NoError(t, err)
	assert.Equal(t, SyncSettings{
		Plaid: ProviderSyncSettings{
			Enabled: true,
		},
	}, got)
}

func TestDecode_MalformedJSONReturnsError(t *testing.T) {
	_, err := decode[SyncSettings](instanceNamespaceSync, []byte(`{not-json`))
	require.Error(t, err)
}
