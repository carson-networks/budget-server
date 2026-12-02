package v1APIKey

import (
	"context"
	"strings"

	"connectrpc.com/connect/v2"

	apikey "github.com/carson-networks/budget-server/internal/connecthandlers/gen/apikey/v1"
	"github.com/carson-networks/budget-server/internal/operator/actions"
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

	action := &actions.CreateAPIKey{
		Name:    name,
		KeyHash: keyHash,
	}
	if err := s.Operator.Process(ctx, action); err != nil {
		return nil, connect.NewError(connect.CodeInternal, "failed to create API key")
	}

	return &apikey.CreateAPIKeyResponse{
		ApiKey: toProtoAPIKey(action.Created),
		Token:  token,
	}, nil
}
