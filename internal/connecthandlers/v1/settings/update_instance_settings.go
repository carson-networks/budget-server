package v1Settings

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	settingspb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
	"github.com/carson-networks/budget-server/internal/logging"
	"github.com/carson-networks/budget-server/internal/operator/actions"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

func (s *Service) UpdateInstanceSettings(ctx context.Context, req *settingspb.UpdateInstanceSettingsRequest) (*settingspb.UpdateInstanceSettingsResponse, error) {
	logData := logging.GetLogData(ctx)

	var action actions.IAction
	switch ns := req.GetNamespace().(type) {
	case *settingspb.UpdateInstanceSettingsRequest_Sync:
		if ns.Sync == nil || ns.Sync.GetPlaid() == nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "sync settings with plaid configuration are required")
		}
		if logData != nil {
			logData.AddData("namespace", "sync")
		}
		plaid := ns.Sync.GetPlaid()
		action = &actions.UpdateSyncSettings{
			Settings: settingsstore.SyncSettings{
				Plaid: settingsstore.ProviderSyncSettings{
					Enabled:         plaid.GetEnabled(),
					IntervalMinutes: int(plaid.GetIntervalMinutes()),
					TimeoutMinutes:  int(plaid.GetTimeoutMinutes()),
				},
			},
			Notifier: s.SettingsNotifier,
		}
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "a settings namespace is required")
	}

	var stopTimer func()
	if logData != nil {
		stopTimer = logData.AddTiming("updateInstanceSettingsMs")
	}
	err := s.Operator.Process(ctx, action)
	if stopTimer != nil {
		stopTimer()
	}
	if err != nil {
		if errors.Is(err, actions.ErrInvalidSyncSettings) {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}

	out, err := s.loadInstanceSettings(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return &settingspb.UpdateInstanceSettingsResponse{Settings: out}, nil
}
