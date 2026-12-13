package providers

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/operator/actions"
	plaidclient "github.com/carson-networks/budget-server/internal/plaid"
	"github.com/carson-networks/budget-server/internal/storage"
	plaidstore "github.com/carson-networks/budget-server/internal/storage/plaid"
)

func TestNormalizePlaidTransaction_MapsMerchantNameAndSign(t *testing.T) {
	merchant := "Uber"

	tx, err := normalizePlaidTransaction(plaidclient.SyncTransaction{
		PlaidTransactionID: "p-txn-1",
		PlaidAccountID:     "p-acc-1",
		Amount:             15.50,
		Name:               "UBER   TRIP",
		MerchantName:       &merchant,
		Date:               "2025-03-01",
	})
	require.NoError(t, err)

	assert.Equal(t, "p-txn-1", tx.ExternalID)
	assert.True(t, tx.Amount.Equal(decimal.RequireFromString("-15.5")))
	assert.Equal(t, "UBER   TRIP", tx.Name)
	require.NotNil(t, tx.MerchantName)
	assert.Equal(t, "Uber", *tx.MerchantName)
	assert.Equal(t, time.Date(2025, 3, 1, 0, 0, 0, 0, time.UTC), tx.Date)
}

func TestNormalizePlaidTransaction_NilMerchantName(t *testing.T) {
	tx, err := normalizePlaidTransaction(plaidclient.SyncTransaction{
		PlaidTransactionID: "p-txn-2",
		PlaidAccountID:     "p-acc-1",
		Amount:             50,
		Name:               "WIRE TRANSFER",
		MerchantName:       nil,
		Date:               "2025-03-02",
	})
	require.NoError(t, err)

	assert.Equal(t, "p-txn-2", tx.ExternalID)
	assert.True(t, tx.Amount.Equal(decimal.RequireFromString("-50")))
	assert.Nil(t, tx.MerchantName)
}

func TestNormalizePlaidTransaction_CarriesOverPending(t *testing.T) {
	tx, err := normalizePlaidTransaction(plaidclient.SyncTransaction{
		PlaidTransactionID: "p-txn-pending",
		PlaidAccountID:     "p-acc-1",
		Amount:             24.75,
		Name:               "COFFEE SHOP",
		Date:               "2025-03-03",
		Pending:            true,
	})
	require.NoError(t, err)

	assert.True(t, tx.Pending)

	settled, err := normalizePlaidTransaction(plaidclient.SyncTransaction{
		PlaidTransactionID: "p-txn-settled",
		PlaidAccountID:     "p-acc-1",
		Amount:             24.75,
		Name:               "COFFEE SHOP",
		Date:               "2025-03-03",
		Pending:            false,
	})
	require.NoError(t, err)

	assert.False(t, settled.Pending)
}

type fakePlaidClient struct {
	pages  map[string]*plaidclient.SyncResult
	syncFn func(ctx context.Context, accessToken, cursor string) (*plaidclient.SyncResult, error)
}

func (f *fakePlaidClient) SyncTransactions(ctx context.Context, accessToken, cursor string) (*plaidclient.SyncResult, error) {
	if f.syncFn != nil {
		return f.syncFn(ctx, accessToken, cursor)
	}
	return f.pages[cursor], nil
}

func (f *fakePlaidClient) GetAccountBalances(_ context.Context, _ string) ([]plaidclient.AccountBalance, error) {
	return nil, nil
}

func TestFetchAllPages_IncludesPendingTransactions(t *testing.T) {
	client := &fakePlaidClient{
		pages: map[string]*plaidclient.SyncResult{
			"c0": {
				Added: []plaidclient.SyncTransaction{
					{PlaidTransactionID: "a-pending", Pending: true},
					{PlaidTransactionID: "a-posted", Pending: false},
				},
				Modified: []plaidclient.SyncTransaction{
					{PlaidTransactionID: "m-pending", Pending: true},
					{PlaidTransactionID: "m-posted", Pending: false},
				},
				Removed:    []string{"r-1"},
				NextCursor: "c1",
				HasMore:    false,
			},
		},
	}

	p := NewPlaidProvider(client)
	item := &plaidstore.PlaidItem{
		ID:          uuid.Must(uuid.NewV4()),
		AccessToken: "tok",
		Cursor:      "c0",
	}

	added, modified, removed, nextCursor, err := p.fetchAllPages(context.Background(), item)
	require.NoError(t, err)

	assert.Equal(t, []plaidclient.SyncTransaction{
		{PlaidTransactionID: "a-pending", Pending: true},
		{PlaidTransactionID: "a-posted", Pending: false},
	}, added)
	assert.Equal(t, []plaidclient.SyncTransaction{
		{PlaidTransactionID: "m-pending", Pending: true},
		{PlaidTransactionID: "m-posted", Pending: false},
	}, modified)
	assert.Equal(t, []string{"r-1"}, removed)
	assert.Equal(t, "c1", nextCursor)
}

func TestPlaidProvider_Sync_ZeroChangeEmitsPlaidSyncPerLinkedAccount(t *testing.T) {
	itemID := uuid.Must(uuid.NewV4())
	acc1ID := uuid.Must(uuid.NewV4())
	acc2ID := uuid.Must(uuid.NewV4())
	now := time.Now().UTC()

	mockPlaid := plaidstore.NewMockIPlaidReader(t)
	mockPlaid.EXPECT().ListItemsForSync(mock.Anything, []uuid.UUID(nil)).Return([]*plaidstore.PlaidItem{
		{
			ID:          itemID,
			AccessToken: "tok-1",
			PlaidItemID: "plaid-item-1",
			Cursor:      "c0",
			CreatedAt:   now,
		},
	}, nil)
	mockPlaid.EXPECT().ListAccountLinksByItemID(mock.Anything, itemID).Return([]*plaidstore.AccountLink{
		{PlaidAccountID: "p-acc-1", AccountID: acc1ID, PlaidItemID: itemID},
		{PlaidAccountID: "p-acc-2", AccountID: acc2ID, PlaidItemID: itemID},
	}, nil)

	client := &fakePlaidClient{
		pages: map[string]*plaidclient.SyncResult{
			"c0": {NextCursor: "c1", HasMore: false},
		},
	}

	p := NewPlaidProvider(client)
	res, err := p.Sync(context.Background(), &storage.Reader{Plaid: mockPlaid}, nil)
	require.NoError(t, err)
	require.NotNil(t, res)
	require.Len(t, res.ByAccount, 2)

	require.Len(t, res.ByAccount[acc1ID], 1)
	sync1, ok := res.ByAccount[acc1ID][0].(*actions.PlaidSync)
	require.True(t, ok)
	assert.Equal(t, acc1ID, sync1.AccountID)
	assert.Equal(t, "p-acc-1", sync1.PlaidAccountID)
	assert.Empty(t, sync1.Transactions)
	assert.Empty(t, sync1.DeletedIDs)
	assert.Nil(t, sync1.Balance)

	require.Len(t, res.ByAccount[acc2ID], 1)
	sync2, ok := res.ByAccount[acc2ID][0].(*actions.PlaidSync)
	require.True(t, ok)
	assert.Equal(t, acc2ID, sync2.AccountID)
	assert.Equal(t, "p-acc-2", sync2.PlaidAccountID)
	assert.Empty(t, sync2.Transactions)
	assert.Empty(t, sync2.DeletedIDs)
	assert.Nil(t, sync2.Balance)

	require.Len(t, res.OnSuccess, 1)
	cursorUpdate, ok := res.OnSuccess[0].(*actions.PlaidUpdateCursor)
	require.True(t, ok)
	assert.Equal(t, itemID, cursorUpdate.ItemID)
	assert.Equal(t, "c1", cursorUpdate.NextCursor)
}

func TestPlaidProvider_Sync_IsolatesPerItemErrors(t *testing.T) {
	badItemID := uuid.Must(uuid.NewV4())
	goodItemID := uuid.Must(uuid.NewV4())
	badAccID := uuid.Must(uuid.NewV4())
	goodAccID := uuid.Must(uuid.NewV4())
	now := time.Now().UTC()

	mockPlaid := plaidstore.NewMockIPlaidReader(t)
	mockPlaid.EXPECT().ListItemsForSync(mock.Anything, []uuid.UUID(nil)).Return([]*plaidstore.PlaidItem{
		{
			ID:          badItemID,
			AccessToken: "tok-bad",
			PlaidItemID: "plaid-item-bad",
			Cursor:      "c0",
			CreatedAt:   now,
		},
		{
			ID:          goodItemID,
			AccessToken: "tok-good",
			PlaidItemID: "plaid-item-good",
			Cursor:      "c1",
			CreatedAt:   now.Add(time.Second),
		},
	}, nil)
	mockPlaid.EXPECT().ListAccountLinksByItemID(mock.Anything, badItemID).Return([]*plaidstore.AccountLink{
		{PlaidAccountID: "p-acc-bad", AccountID: badAccID, PlaidItemID: badItemID},
	}, nil)
	mockPlaid.EXPECT().ListAccountLinksByItemID(mock.Anything, goodItemID).Return([]*plaidstore.AccountLink{
		{PlaidAccountID: "p-acc-good", AccountID: goodAccID, PlaidItemID: goodItemID},
	}, nil)

	itemErr := errors.New("ITEM_LOGIN_REQUIRED")
	client := &fakePlaidClient{
		syncFn: func(_ context.Context, accessToken, _ string) (*plaidclient.SyncResult, error) {
			if accessToken == "tok-bad" {
				return nil, itemErr
			}
			return &plaidclient.SyncResult{NextCursor: "c2", HasMore: false}, nil
		},
	}

	p := NewPlaidProvider(client)
	res, err := p.Sync(context.Background(), &storage.Reader{Plaid: mockPlaid}, nil)
	require.ErrorIs(t, err, itemErr)
	require.NotNil(t, res)

	_, hasBadAcc := res.ByAccount[badAccID]
	assert.False(t, hasBadAcc)

	require.Len(t, res.ByAccount[goodAccID], 1)
	goodSync, ok := res.ByAccount[goodAccID][0].(*actions.PlaidSync)
	require.True(t, ok)
	assert.Equal(t, goodAccID, goodSync.AccountID)
	assert.Equal(t, "p-acc-good", goodSync.PlaidAccountID)

	require.Len(t, res.OnSuccess, 1)
	cursorUpdate, ok := res.OnSuccess[0].(*actions.PlaidUpdateCursor)
	require.True(t, ok)
	assert.Equal(t, goodItemID, cursorUpdate.ItemID)
	assert.Equal(t, "c2", cursorUpdate.NextCursor)
}
