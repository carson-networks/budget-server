package v1Settings

import (
	"context"

	"connectrpc.com/connect/v2"

	pb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
	"github.com/carson-networks/budget-server/internal/settings"
)

func (s *Service) GetInstanceSettings(ctx context.Context, _ *pb.GetInstanceSettingsRequest) (*pb.GetInstanceSettingsResponse, error) {
	out, err := s.loadInstanceSettings(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, "failed to load instance settings").WithCause(err)
	}
	return &pb.GetInstanceSettingsResponse{Settings: out}, nil
}

// loadInstanceSettings loads every instance namespace; add new namespaces here.
func (s *Service) loadInstanceSettings(ctx context.Context) (*pb.InstanceSettings, error) {
	syncSettings, err := settings.LoadInstance(ctx, s.reader(), settings.DefaultSyncSettings())
	if err != nil {
		return nil, err
	}
	return &pb.InstanceSettings{Sync: toProtoSync(syncSettings)}, nil
}
