package v1Settings

import (
	"context"

	"connectrpc.com/connect/v2"

	pb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
)

func (s *Service) GetInstanceSettings(ctx context.Context, _ *pb.GetInstanceSettingsRequest) (*pb.GetInstanceSettingsResponse, error) {
	out, err := s.loadInstanceSettings(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return &pb.GetInstanceSettingsResponse{Settings: out}, nil
}

// loadInstanceSettings loads every instance setting; add new instance settings here.
func (s *Service) loadInstanceSettings(ctx context.Context) (*pb.InstanceSettings, error) {
	syncSettings, err := s.Storage.Read().InstanceSettings.GetSync(ctx)
	if err != nil {
		return nil, err
	}
	return &pb.InstanceSettings{Sync: toProtoSync(syncSettings)}, nil
}
