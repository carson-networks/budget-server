package v1Settings

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	pb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
	"github.com/carson-networks/budget-server/internal/logging"
	"github.com/carson-networks/budget-server/internal/settings"
)

func (s *Service) UpdateInstanceSettings(ctx context.Context, req *pb.UpdateInstanceSettingsRequest) (*pb.UpdateInstanceSettingsResponse, error) {
	logData := logging.GetLogData(ctx)

	var err error
	switch ns := req.GetNamespace().(type) {
	case *pb.UpdateInstanceSettingsRequest_Sync:
		if logData != nil {
			logData.AddData("namespace", settings.SyncSettings{}.Namespace())
		}
		err = settings.SaveInstance(ctx, s.Operator, s.Notifier, fromProtoSync(ns.Sync))
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "a settings namespace is required")
	}
	if err != nil {
		if errors.Is(err, settings.ErrInvalid) {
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
