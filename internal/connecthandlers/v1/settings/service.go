package v1Settings

import (
	pb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
	"github.com/carson-networks/budget-server/internal/connecthandlers/v1"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

// Service implements settings.v1.SettingsService.
type Service struct {
	connecthandlers.Deps
	pb.UnimplementedSettingsServiceHandler
}

func toProtoSync(v settingsstore.SyncSettings) *pb.SyncSettings {
	return &pb.SyncSettings{
		Enabled:         v.Enabled,
		IntervalMinutes: int32(v.IntervalMinutes),
		TimeoutMinutes:  int32(v.TimeoutMinutes),
	}
}

func fromProtoSync(v *pb.SyncSettings) settingsstore.SyncSettings {
	return settingsstore.SyncSettings{
		Enabled:         v.GetEnabled(),
		IntervalMinutes: int(v.GetIntervalMinutes()),
		TimeoutMinutes:  int(v.GetTimeoutMinutes()),
	}
}
