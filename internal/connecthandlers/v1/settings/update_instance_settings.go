package v1Settings

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/sirupsen/logrus"

	pb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
	"github.com/carson-networks/budget-server/internal/settings"
)

func (s *Service) UpdateInstanceSettings(ctx context.Context, req *pb.UpdateInstanceSettingsRequest) (*pb.UpdateInstanceSettingsResponse, error) {
	var namespace string
	var err error
	switch ns := req.GetNamespace().(type) {
	case *pb.UpdateInstanceSettingsRequest_Sync:
		namespace = settings.SyncSettings{}.Namespace()
		err = settings.SaveInstance(ctx, s.Operator, s.Notifier, fromProtoSync(ns.Sync))
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "a settings namespace is required")
	}

	log := logrus.WithField("namespace", namespace)
	if err != nil {
		if errors.Is(err, settings.ErrInvalid) {
			log.WithField("outcome", "invalid").Info("UpdateInstanceSettings")
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
		}
		log.WithField("outcome", "error").Error("UpdateInstanceSettings")
		return nil, connect.NewError(connect.CodeInternal, "failed to save instance settings").WithCause(err)
	}

	out, err := s.loadInstanceSettings(ctx)
	if err != nil {
		log.WithField("outcome", "saved_reload_failed").Error("UpdateInstanceSettings")
		return nil, connect.NewError(connect.CodeInternal, "failed to load instance settings").WithCause(err)
	}
	log.WithField("outcome", "saved").Info("UpdateInstanceSettings")
	return &pb.UpdateInstanceSettingsResponse{Settings: out}, nil
}
