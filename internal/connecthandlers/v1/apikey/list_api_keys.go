package v1APIKey

import (
	"context"

	"connectrpc.com/connect/v2"

	apikey "github.com/carson-networks/budget-server/internal/connecthandlers/gen/apikey/v1"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

func (s *Service) ListAPIKeys(ctx context.Context, _ *apikey.ListAPIKeysRequest) (*apikey.ListAPIKeysResponse, error) {
	keys, err := s.Storage.Read().APIKeys.List(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, "failed to list API keys").WithCause(err)
	}
	return buildListAPIKeysResponse(keys), nil
}

func buildListAPIKeysResponse(keys []*apikeystore.APIKey) *apikey.ListAPIKeysResponse {
	out := make([]*apikey.APIKey, len(keys))
	for i, k := range keys {
		out[i] = toProtoAPIKey(k)
	}
	return &apikey.ListAPIKeysResponse{ApiKeys: out}
}
