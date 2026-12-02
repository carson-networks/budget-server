package v1APIKey

import (
	"context"

	"connectrpc.com/connect/v2"

	apikey "github.com/carson-networks/budget-server/internal/connecthandlers/gen/apikey/v1"
)

func (s *Service) ListAPIKeys(ctx context.Context, _ *apikey.ListAPIKeysRequest) (*apikey.ListAPIKeysResponse, error) {
	keys, err := s.store().List(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, "failed to list API keys").WithCause(err)
	}
	out := make([]*apikey.APIKey, len(keys))
	for i, k := range keys {
		out[i] = toProtoAPIKey(k)
	}
	return &apikey.ListAPIKeysResponse{ApiKeys: out}, nil
}
