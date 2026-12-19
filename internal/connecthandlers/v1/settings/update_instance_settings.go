package v1Settings

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	pb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
	"github.com/carson-networks/budget-server/internal/logging"
	"github.com/carson-networks/budget-server/internal/operator/actions"
)

func (s *Service) UpdateInstanceSettings(ctx context.Context, req *pb.UpdateInstanceSettingsRequest) (*pb.UpdateInstanceSettingsResponse, error) {
	logData := logging.GetLogData(ctx)

	var err error
	switch ns := req.GetNamespace().(type) {
	case *pb.UpdateInstanceSettingsRequest_Sync:
		if logData != nil {
			logData.AddData("namespace", "sync")
		}
		action := &actions.UpdateSyncSettings{
			Enabled:         ns.Sync.GetEnabled(),
			IntervalMinutes: int(ns.Sync.GetIntervalMinutes()),
			TimeoutMinutes:  int(ns.Sync.GetTimeoutMinutes()),
			Notifier:        s.Notifier,
		}
		err = s.Operator.Process(ctx, action)
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "a settings namespace is required")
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
	return &pb.UpdateInstanceSettingsResponse{Settings: out}, nil
}
