package v1Account

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/gofrs/uuid/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	account "github.com/carson-networks/budget-server/internal/connecthandlers/gen/account/v1"
	"github.com/carson-networks/budget-server/internal/logging"
	storageaccount "github.com/carson-networks/budget-server/internal/storage/account"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
)

// ListAccounts implements account.v1.AccountService.ListAccounts.
func (s *Service) ListAccounts(ctx context.Context, req *account.ListAccountsRequest) (*account.ListAccountsResponse, error) {
	logData := logging.GetLogData(ctx)
	limit := 20
	offset := 0
	if c := req.GetCursor(); c != nil {
		if c.GetPosition() < 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, "cursor position must be non-negative")
		}
		offset = int(c.GetPosition())
		if c.GetLimit() > 0 {
			limit = int(c.GetLimit())
		}
	}
	filter := &storageaccount.AccountFilter{
		Limit:  limit,
		Offset: offset,
	}

	var stopTimer func()
	if logData != nil {
		stopTimer = logData.AddTiming("listAccountsMs")
	}
	reader := s.Storage.Read()
	result, err := reader.Accounts.List(ctx, filter)
	if stopTimer != nil {
		stopTimer()
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}

	accounts := result.Accounts
	if accounts == nil {
		accounts = []*storageaccount.Account{}
	}
	if logData != nil {
		logData.AddData("accountCount", len(accounts))
	}

	var syncs []*syncstore.Sync
	if len(accounts) > 0 {
		ids := make([]uuid.UUID, len(accounts))
		for i, acc := range accounts {
			ids[i] = acc.ID
		}
		syncs, err = reader.Sync.ListByAccountIDs(ctx, ids)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
		}
	}

	return listAccountsResponse(result, accounts, syncs), nil
}

func listAccountsResponse(result *storageaccount.AccountListResult, accounts []*storageaccount.Account, syncs []*syncstore.Sync) *account.ListAccountsResponse {
	syncByAccountID := make(map[uuid.UUID]*syncstore.Sync, len(syncs))
	for _, s := range syncs {
		syncByAccountID[s.AccountID] = s
	}

	out := &account.ListAccountsResponse{
		Accounts: make([]*account.Account, len(accounts)),
	}
	for i, acc := range accounts {
		syncRow, hasSync := syncByAccountID[acc.ID]
		var syncType syncstore.SyncType
		var lastSyncedAt *timestamppb.Timestamp
		if hasSync {
			syncType = syncRow.SyncType
			if syncRow.LastSyncedAt != nil {
				lastSyncedAt = timestamppb.New(*syncRow.LastSyncedAt)
			}
		}
		var creditLimit *string
		if acc.CreditLimit != nil {
			v := acc.CreditLimit.String()
			creditLimit = &v
		}
		out.Accounts[i] = &account.Account{
			Id:              acc.ID.String(),
			Name:            acc.Name,
			Type:            ToConnectAccountType(acc.Type),
			SubType:         acc.SubType,
			Balance:         acc.Balance.String(),
			StartingBalance: acc.StartingBalance.String(),
			CreatedAt:       timestamppb.New(acc.CreatedAt),
			Integration:     toConnectAccountIntegration(syncType, hasSync),
			LastSyncedAt:    lastSyncedAt,
			CreditLimit:     creditLimit,
		}
	}
	if result != nil && result.NextCursor != nil {
		out.NextCursor = &account.ListAccountsCursor{
			Position: int32(result.NextCursor.Position),
			Limit:    int32(result.NextCursor.Limit),
		}
	}
	return out
}

func toConnectAccountIntegration(syncType syncstore.SyncType, hasSync bool) account.AccountIntegration {
	if !hasSync {
		return account.AccountIntegration_ACCOUNT_INTEGRATION_MANUAL
	}
	switch syncType {
	case syncstore.SyncType_Plaid:
		return account.AccountIntegration_ACCOUNT_INTEGRATION_PLAID
	case syncstore.SyncType_FinanceKit:
		return account.AccountIntegration_ACCOUNT_INTEGRATION_FINANCEKIT
	default:
		return account.AccountIntegration_ACCOUNT_INTEGRATION_UNSPECIFIED
	}
}
