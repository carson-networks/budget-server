package providers

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plaidclient "github.com/carson-networks/budget-server/internal/plaid"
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
