package v1APIKey

import (
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/gofrs/uuid/v5"

	apikey "github.com/carson-networks/budget-server/internal/connecthandlers/gen/apikey/v1"
	"github.com/carson-networks/budget-server/internal/operator/actions"
)

func (s *Service) RevokeAPIKey(ctx context.Context, req *apikey.RevokeAPIKeyRequest) (*apikey.RevokeAPIKeyResponse, error) {
	id, err := uuid.FromString(strings.TrimSpace(req.GetId()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "id must be a valid UUID")
	}

	action := &actions.RevokeAPIKey{
		ID:        id,
		RevokedAt: time.Now().UTC(),
	}
	if err := s.Operator.Process(ctx, action); err != nil {
		switch {
		case errors.Is(err, actions.ErrAPIKeyNotFound):
			return nil, connect.NewError(connect.CodeNotFound, err.Error())
		case errors.Is(err, actions.ErrAPIKeyAlreadyRevoked):
			return nil, connect.NewError(connect.CodeFailedPrecondition, err.Error())
		default:
			return nil, connect.NewError(connect.CodeInternal, "failed to revoke API key")
		}
	}

	return &apikey.RevokeAPIKeyResponse{}, nil
}
