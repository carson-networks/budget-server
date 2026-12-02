package v1APIKey

import (
	"context"
	"strings"

	"connectrpc.com/connect/v2"

	apikey "github.com/carson-networks/budget-server/internal/connecthandlers/gen/apikey/v1"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

func (s *Service) CreateAPIKey(ctx context.Context, req *apikey.CreateAPIKeyRequest) (*apikey.CreateAPIKeyResponse, error) {
	name := strings.TrimSpace(req.GetName())
	if name == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "name is required")
	}

	token, keyHash, err := s.generateKey()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, "failed to generate API key")
	}

	created, err := s.store().Create(ctx, &apikeystore.APIKeyCreate{
		Name:    name,
		KeyHash: keyHash,
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, "failed to create API key")
	}

	return &apikey.CreateAPIKeyResponse{
		ApiKey: toProtoAPIKey(created),
		Token:  token,
	}, nil
}
