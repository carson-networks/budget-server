package financekit

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnclaimedTransactionLinkQuery_UsesWalletFactsWithTimestampProximityOrder(t *testing.T) {
	accountID := uuid.Must(uuid.NewV4())
	claimingFKID := uuid.Must(uuid.NewV4())
	amount := decimal.RequireFromString("-12.50")
	txDate := time.Date(2026, 12, 5, 14, 30, 0, 0, time.UTC)

	sqlStr, args, err := unclaimedTransactionLinkQuery(accountID, claimingFKID, amount, txDate, "Coffee Shop").Build(context.Background())
	require.NoError(t, err)
	assert.Contains(t, sqlStr, `COALESCE("financekit_transaction_links"."wallet_amount", "transactions"."amount") = $3`)
	assert.Contains(t, sqlStr, `COALESCE("financekit_transaction_links"."wallet_transaction_date", "transactions"."transaction_date") >= $4`)
	assert.Contains(t, sqlStr, `COALESCE("financekit_transaction_links"."wallet_transaction_date", "transactions"."transaction_date") < $5`)
	assert.Contains(t, sqlStr, `COALESCE("financekit_transaction_links"."wallet_transaction_name", "transactions"."transaction_name") = $6`)
	assert.Contains(t, sqlStr, `ORDER BY ABS(EXTRACT(EPOCH FROM (COALESCE("financekit_transaction_links"."wallet_transaction_date", "transactions"."transaction_date") - $7::timestamptz))) ASC`)
	require.Len(t, args, 7)
	assert.Equal(t, accountID, args[0])
	assert.Equal(t, claimingFKID, args[1])
	assert.Equal(t, amount, args[2])
	assert.Equal(t, time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), args[3])
	assert.Equal(t, time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC), args[4])
	assert.Equal(t, "Coffee Shop", args[5])
	assert.Equal(t, txDate, args[6])
}
