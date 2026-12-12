package actions

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/account"
	plaidstore "github.com/carson-networks/budget-server/internal/storage/plaid"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	"github.com/carson-networks/budget-server/internal/storage/transaction"
	"github.com/carson-networks/budget-server/internal/sync/planner"
)

func TestPlaidSync_PersistsInsertUpdateDeleteAndBalance(t *testing.T) {
	ctx := context.Background()
	writer := storage.NewWriterForTest()
	mockPlaid := writer.Plaid.(*storage.MockIPlaidWriter)
	mockTxn := writer.Transaction.(*storage.MockITransactionWriter)
	mockAcc := writer.Account.(*storage.MockIAccountWriter)
	mockSync := writer.Sync.(*storage.MockISyncWriter)

	accountID := uuid.Must(uuid.NewV4())
	insertedTxID := uuid.Must(uuid.NewV4())
	updatedTxID := uuid.Must(uuid.NewV4())
	deletedTxID := uuid.Must(uuid.NewV4())
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	merchant := "Uber"

	mockPlaid.On("FindTransactionLink", ctx, "p-new").Return(nil, nil)
	mockPlaid.On("FindTransactionLink", ctx, "p-upd").Return(&plaidstore.TransactionLink{
		PlaidTransactionID: "p-upd",
		TransactionID:      updatedTxID,
		PlaidAccountID:     "p-acc-1",
	}, nil)
	mockPlaid.On("FindTransactionLink", ctx, "p-del").Return(&plaidstore.TransactionLink{
		PlaidTransactionID: "p-del",
		TransactionID:      deletedTxID,
		PlaidAccountID:     "p-acc-1",
	}, nil)
	mockTxn.On("FindByID", ctx, updatedTxID).Return(&transaction.Transaction{
		ID:              updatedTxID,
		AccountID:       accountID,
		Amount:          decimal.RequireFromString("-10.00"),
		TransactionName: "Old Name",
		TransactionDate: now,
	}, nil)
	mockSync.On("FindByAccountID", ctx, accountID).Return(&syncstore.Sync{AccountID: accountID}, nil)

	mockTxn.On("Insert", ctx, mock.MatchedBy(func(c *transaction.TransactionCreate) bool {
		return c.AccountID == accountID &&
			c.Amount.Equal(decimal.RequireFromString("-15.50")) &&
			c.TransactionName == "UBER TRIP" &&
			c.MerchantName != nil && *c.MerchantName == "Uber" &&
			c.NeedsReview
	})).Return(insertedTxID, nil)
	mockPlaid.On("CreateTransactionLink", ctx, &plaidstore.TransactionLink{
		PlaidTransactionID: "p-new",
		TransactionID:      insertedTxID,
		PlaidAccountID:     "p-acc-1",
	}).Return(nil)

	mockTxn.On("Update", ctx, updatedTxID, mock.MatchedBy(func(u *transaction.TransactionUpdate) bool {
		return u.Amount.Equal(decimal.RequireFromString("-12.00")) &&
			u.TransactionName == "Updated Name" &&
			u.MerchantName == nil
	})).Return(nil)

	mockTxn.On("Delete", ctx, deletedTxID).Return(&transaction.Transaction{ID: deletedTxID}, nil)
	mockPlaid.On("DeleteTransactionLink", ctx, "p-del").Return(nil)

	mockAcc.On("Update", ctx, accountID, mock.MatchedBy(func(u *account.AccountUpdate) bool {
		return u.Balance != nil && u.Balance.Equal(decimal.RequireFromString("250.00")) && u.CreditLimit == nil
	})).Return(nil)
	mockSync.On("SetBalanceAsOf", ctx, accountID, now).Return(nil)
	mockSync.On("TouchLastSyncedAt", ctx, accountID).Return(nil)

	action := &PlaidSync{
		AccountID:      accountID,
		PlaidAccountID: "p-acc-1",
		Transactions: []planner.IncomingTransaction{
			{
				Transaction: planner.Transaction{
					ExternalID:   "p-new",
					Amount:       decimal.RequireFromString("-15.50"),
					Name:         "UBER TRIP",
					MerchantName: &merchant,
					Date:         now,
				},
			},
			{
				Transaction: planner.Transaction{
					ExternalID: "p-upd",
					Amount:     decimal.RequireFromString("-12.00"),
					Name:       "Updated Name",
					Date:       now,
				},
			},
		},
		DeletedIDs: []string{"p-del"},
		Balance:    &planner.Balance{Amount: decimal.RequireFromString("250.00"), AsOf: now},
	}

	require.NoError(t, action.Perform(ctx, writer))
	mockPlaid.AssertExpectations(t)
	mockTxn.AssertExpectations(t)
	mockAcc.AssertExpectations(t)
	mockSync.AssertExpectations(t)
}
