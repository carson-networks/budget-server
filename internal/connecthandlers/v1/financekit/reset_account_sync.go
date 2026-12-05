package v1FinanceKit

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/auth"
	financekit "github.com/carson-networks/budget-server/internal/connecthandlers/gen/financekit/v1"
	"github.com/carson-networks/budget-server/internal/operator/actions"
)

func (s *Service) ResetAccountSync(ctx context.Context, req *financekit.ResetAccountSyncRequest) (*financekit.ResetAccountSyncResponse, error) {
	keyInfo, ok := auth.KeyInfoFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "missing API key")
	}

	fkAccountID, err := uuid.FromString(strings.TrimSpace(req.GetFinancekitAccountId()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "financekit_account_id must be a valid UUID")
	}

	action := &actions.FinanceKitResetAccountSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            keyInfo.ID,
	}
	if err := s.Operator.Process(ctx, action); err != nil {
		if errors.Is(err, actions.ErrFinanceKitLinkNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
		}
		var ownedErr *actions.AccountOwnedByAnotherKeyError
		if errors.As(err, &ownedErr) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, ownedErr.Error()).WithCause(err)
		}
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return &financekit.ResetAccountSyncResponse{
		SyncVersion: action.SyncVersion,
	}, nil
}
