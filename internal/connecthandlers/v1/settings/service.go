package v1Settings

import (
	"context"

	settingspb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
	"github.com/carson-networks/budget-server/internal/connecthandlers/v1"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

// Service implements settings.v1.SettingsService.
type Service struct {
	connecthandlers.Deps
	settingspb.UnimplementedSettingsServiceHandler
}

// loadInstanceSettings loads every instance setting; add new instance settings here.
func (s *Service) loadInstanceSettings(ctx context.Context) (*settingspb.InstanceSettings, error) {
	syncSettings, err := s.Storage.Read().InstanceSettings.GetSync(ctx)
	if err != nil {
		return nil, err
	}
	return &settingspb.InstanceSettings{Sync: toProtoSync(syncSettings)}, nil
}

func toProtoSync(v settingsstore.SyncSettings) *settingspb.SyncSettings {
	return &settingspb.SyncSettings{
		Enabled:         v.Plaid.Enabled,
		IntervalMinutes: int32(v.Plaid.IntervalMinutes),
		TimeoutMinutes:  int32(v.Plaid.TimeoutMinutes),
	}
}
