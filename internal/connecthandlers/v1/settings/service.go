package v1Settings

import (
	pb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
	"github.com/carson-networks/budget-server/internal/connecthandlers/v1"
	"github.com/carson-networks/budget-server/internal/settings"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

// Service implements settings.v1.SettingsService.
type Service struct {
	connecthandlers.Deps
	// Reader overrides the database reader (tests).
	Reader settingsstore.ISettingsReader
	pb.UnimplementedSettingsServiceHandler
}

func (s *Service) reader() settingsstore.ISettingsReader {
	if s.Reader != nil {
		return s.Reader
	}
	return s.Storage.Read().Settings
}

func toProtoSync(v settings.SyncSettings) *pb.SyncSettings {
	return &pb.SyncSettings{
		Enabled:         v.Enabled,
		IntervalMinutes: int32(v.IntervalMinutes),
		TimeoutMinutes:  int32(v.TimeoutMinutes),
	}
}

func fromProtoSync(v *pb.SyncSettings) settings.SyncSettings {
	return settings.SyncSettings{
		Enabled:         v.GetEnabled(),
		IntervalMinutes: int(v.GetIntervalMinutes()),
		TimeoutMinutes:  int(v.GetTimeoutMinutes()),
	}
}
