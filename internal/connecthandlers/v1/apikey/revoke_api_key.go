package v1APIKey

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/gofrs/uuid/v5"

	apikey "github.com/carson-networks/budget-server/internal/connecthandlers/gen/apikey/v1"
)

func (s *Service) RevokeAPIKey(ctx context.Context, req *apikey.RevokeAPIKeyRequest) (*apikey.RevokeAPIKeyResponse, error) {
	id, err := uuid.FromString(strings.TrimSpace(req.GetId()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "id must be a valid UUID")
	}

	if err := s.store().Revoke(ctx, id, s.now()); err != nil {
		switch {
		case errors.Is(err, ErrNotFound):
			return nil, connect.NewError(connect.CodeNotFound, err.Error())
		case errors.Is(err, ErrAlreadyRevoked):
			return nil, connect.NewError(connect.CodeFailedPrecondition, err.Error())
		default:
			return nil, connect.NewError(connect.CodeInternal, "failed to revoke API key")
		}
	}

	return &apikey.RevokeAPIKeyResponse{}, nil
}
