package v1Account

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/gofrs/uuid/v5"

	account "github.com/carson-networks/budget-server/internal/connecthandlers/gen/account/v1"
	"github.com/carson-networks/budget-server/internal/logging"
	budgetsync "github.com/carson-networks/budget-server/internal/sync"
)

func (s *Service) SyncAccounts(ctx context.Context, req *account.SyncAccountsRequest) (*account.SyncAccountsResponse, error) {
	logData := logging.GetLogData(ctx)
	accountUUIDs := make([]uuid.UUID, 0, len(req.GetAccountIds()))
	for _, idStr := range req.GetAccountIds() {
		id, err := uuid.FromString(idStr)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
		accountUUIDs = append(accountUUIDs, id)
	}
	if logData != nil {
		logData.AddData("requestedAccountCount", len(accountUUIDs))
	}

	var stopTimer func()
	if logData != nil {
		stopTimer = logData.AddTiming("syncAccountsMs")
	}
	err := s.Orchestrator.Sync(ctx, accountUUIDs)
	if stopTimer != nil {
		stopTimer()
	}
	if err != nil {
		if errors.Is(err, budgetsync.ErrSyncInProgress) {
			return nil, connect.NewError(connect.CodeAborted, "sync already in progress").WithCause(err)
		}
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return &account.SyncAccountsResponse{}, nil
}
