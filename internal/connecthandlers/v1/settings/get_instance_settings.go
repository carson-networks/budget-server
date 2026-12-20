package v1Settings

import (
	"context"

	"connectrpc.com/connect/v2"

	settingspb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
	"github.com/carson-networks/budget-server/internal/logging"
)

func (s *Service) GetInstanceSettings(ctx context.Context, _ *settingspb.GetInstanceSettingsRequest) (*settingspb.GetInstanceSettingsResponse, error) {
	logData := logging.GetLogData(ctx)

	var stopTimer func()
	if logData != nil {
		stopTimer = logData.AddTiming("getInstanceSettingsMs")
	}
	out, err := s.loadInstanceSettings(ctx)
	if stopTimer != nil {
		stopTimer()
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return &settingspb.GetInstanceSettingsResponse{Settings: out}, nil
}
