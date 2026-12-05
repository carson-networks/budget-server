package v1Account

import (
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	account "github.com/carson-networks/budget-server/internal/connecthandlers/gen/account/v1"
	storageaccount "github.com/carson-networks/budget-server/internal/storage/account"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
)

func TestListAccountsResponse_ReportsAllThreeIntegrations(t *testing.T) {
	manualID := uuid.Must(uuid.NewV4())
	plaidID := uuid.Must(uuid.NewV4())
	fkID := uuid.Must(uuid.NewV4())
	created := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)

	accounts := []*storageaccount.Account{
		{
			ID:              manualID,
			Name:            "Cash Wallet",
			Type:            storageaccount.AccountTypeCash,
			SubType:         "cash",
			Balance:         decimal.NewFromInt(100),
			StartingBalance: decimal.NewFromInt(100),
			CreatedAt:       created,
		},
		{
			ID:              plaidID,
			Name:            "Chase Checking",
			Type:            storageaccount.AccountTypeCash,
			SubType:         "checking",
			Balance:         decimal.NewFromInt(500),
			StartingBalance: decimal.NewFromInt(500),
			CreatedAt:       created,
		},
		{
			ID:              fkID,
			Name:            "Apple Card",
			Type:            storageaccount.AccountTypeCreditCards,
			SubType:         "apple_card",
			Balance:         decimal.NewFromInt(250),
			StartingBalance: decimal.Zero,
			CreatedAt:       created,
		},
	}
	syncs := []*syncstore.Sync{
		{AccountID: plaidID, SyncType: syncstore.SyncType_Plaid},
		{AccountID: fkID, SyncType: syncstore.SyncType_FinanceKit},
	}

	res := listAccountsResponse(&storageaccount.AccountListResult{Accounts: accounts}, accounts, syncs)
	require.Len(t, res.Accounts, 3)
	assert.Equal(t, account.AccountIntegration_ACCOUNT_INTEGRATION_MANUAL, res.Accounts[0].GetIntegration())
	assert.Equal(t, account.AccountIntegration_ACCOUNT_INTEGRATION_PLAID, res.Accounts[1].GetIntegration())
	assert.Equal(t, account.AccountIntegration_ACCOUNT_INTEGRATION_FINANCEKIT, res.Accounts[2].GetIntegration())
}

func TestListAccountsResponse_PopulatesCreditLimitAndLastSyncedAt(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	created := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	syncedAt := time.Date(2026, 5, 1, 14, 30, 0, 0, time.UTC)
	limit := decimal.RequireFromString("5000.00")

	accounts := []*storageaccount.Account{
		{
			ID:          fkID,
			Name:        "Apple Card",
			Type:        storageaccount.AccountTypeCreditCards,
			SubType:     "apple_card",
			Balance:     decimal.RequireFromString("125.00"),
			CreditLimit: &limit,
			CreatedAt:   created,
		},
	}
	syncs := []*syncstore.Sync{
		{AccountID: fkID, SyncType: syncstore.SyncType_FinanceKit, LastSyncedAt: &syncedAt},
	}

	res := listAccountsResponse(&storageaccount.AccountListResult{Accounts: accounts}, accounts, syncs)
	require.Len(t, res.Accounts, 1)
	assert.Equal(t, "5000", res.Accounts[0].GetCreditLimit())
	require.NotNil(t, res.Accounts[0].GetLastSyncedAt())
	assert.True(t, res.Accounts[0].GetLastSyncedAt().AsTime().Equal(syncedAt))
}
