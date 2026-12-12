package providers

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plaidclient "github.com/carson-networks/budget-server/internal/plaid"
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
	pages map[string]*plaidclient.SyncResult
}

func (f *fakePlaidClient) SyncTransactions(_ context.Context, _, cursor string) (*plaidclient.SyncResult, error) {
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
