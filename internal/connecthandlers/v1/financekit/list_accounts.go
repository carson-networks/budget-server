package v1FinanceKit

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/gofrs/uuid/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/carson-networks/budget-server/internal/auth"
	account "github.com/carson-networks/budget-server/internal/connecthandlers/gen/account/v1"
	financekit "github.com/carson-networks/budget-server/internal/connecthandlers/gen/financekit/v1"
	v1Account "github.com/carson-networks/budget-server/internal/connecthandlers/v1/account"
	storageaccount "github.com/carson-networks/budget-server/internal/storage/account"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
	fkstore "github.com/carson-networks/budget-server/internal/storage/financekit"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
)

func (s *Service) ListAccounts(ctx context.Context, _ *financekit.ListAccountsRequest) (*financekit.ListAccountsResponse, error) {
	keyInfo, ok := auth.KeyInfoFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "missing API key")
	}

	reader := s.Storage.Read()
	fkSyncs, err := reader.Sync.ListByType(ctx, syncstore.SyncType_FinanceKit)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	if len(fkSyncs) == 0 {
		return &financekit.ListAccountsResponse{Accounts: []*financekit.LinkedAccount{}}, nil
	}

	accountIDs := make([]uuid.UUID, len(fkSyncs))
	for i, syncRow := range fkSyncs {
		accountIDs[i] = syncRow.AccountID
	}

	accounts, err := reader.Accounts.ListByIDs(ctx, accountIDs)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	links, err := reader.FinanceKit.ListAllAccountLinks(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	keys, err := reader.APIKeys.List(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}

	return buildListAccountsResponse(keyInfo.ID, fkSyncs, accounts, links, keys), nil
}

func buildListAccountsResponse(
	callerKeyID uuid.UUID,
	fkSyncs []*syncstore.Sync,
	accounts []*storageaccount.Account,
	links []*fkstore.AccountLink,
	keys []*apikeystore.APIKey,
) *financekit.ListAccountsResponse {
	fkSyncByAccount := make(map[uuid.UUID]*syncstore.Sync, len(fkSyncs))
	for _, s := range fkSyncs {
		if s.SyncType == syncstore.SyncType_FinanceKit {
			fkSyncByAccount[s.AccountID] = s
		}
	}

	linksByAccount := make(map[uuid.UUID][]*fkstore.AccountLink)
	for _, link := range links {
		linksByAccount[link.AccountID] = append(linksByAccount[link.AccountID], link)
	}

	keyByID := make(map[uuid.UUID]*apikeystore.APIKey, len(keys))
	for _, k := range keys {
		keyByID[k.ID] = k
	}

	out := make([]*financekit.LinkedAccount, 0, len(accounts))
	for _, acc := range accounts {
		syncRow, ok := fkSyncByAccount[acc.ID]
		if !ok {
			continue
		}
		accLinks := linksByAccount[acc.ID]
		fkIDs := make([]string, len(accLinks))
		var syncStates []*financekit.AccountSyncState
		ownerKeyName := ""
		ownedByCaller := false
		for i, link := range accLinks {
			fkIDs[i] = link.FinanceKitAccountID.String()
			ownerKey, hasKey := keyByID[link.APIKeyID]
			keyActive := hasKey && ownerKey.RevokedAt == nil
			if ownerKeyName == "" && keyActive {
				ownerKeyName = ownerKey.Name
				ownedByCaller = ownerKey.ID == callerKeyID
			}
			if link.APIKeyID == callerKeyID && keyActive {
				syncStates = append(syncStates, &financekit.AccountSyncState{
					FinancekitAccountId: link.FinanceKitAccountID.String(),
					TransactionToken:    link.TransactionToken,
					SyncVersion:         link.SyncVersion,
					NeedsReconcile:      link.NeedsReconcile,
				})
			}
		}

		var lastSyncedAt *timestamppb.Timestamp
		if syncRow.LastSyncedAt != nil {
			lastSyncedAt = timestamppb.New(*syncRow.LastSyncedAt)
		}
		var creditLimit *string
		if acc.CreditLimit != nil {
			v := acc.CreditLimit.String()
			creditLimit = &v
		}

		out = append(out, &financekit.LinkedAccount{
			Account: &account.Account{
				Id:              acc.ID.String(),
				Name:            acc.Name,
				Type:            v1Account.ToConnectAccountType(acc.Type),
				SubType:         acc.SubType,
				Balance:         acc.Balance.String(),
				StartingBalance: acc.StartingBalance.String(),
				CreatedAt:       timestamppb.New(acc.CreatedAt),
				Integration:     account.AccountIntegration_ACCOUNT_INTEGRATION_FINANCEKIT,
				LastSyncedAt:    lastSyncedAt,
				CreditLimit:     creditLimit,
			},
			FinancekitAccountIds: fkIDs,
			OwnerKeyName:         ownerKeyName,
			OwnedByCaller:        ownedByCaller,
			SyncStates:           syncStates,
		})
	}

	return &financekit.ListAccountsResponse{Accounts: out}
}
