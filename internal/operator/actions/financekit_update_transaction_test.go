package actions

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

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/transaction"
)

func TestFinanceKitUpdateTransaction_Perform_PendingToBookedWithAmountChange(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())
	fkTxnID := uuid.Must(uuid.NewV4())
	catID := uuid.Must(uuid.NewV4())
	merchant := "Coffee Shop"
	date := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)

	wt := storage.NewWriterForTest()
	mockTxn := wt.Transaction.(*storage.MockITransactionWriter)
	mockFK := wt.FinanceKit.(*storage.MockIFinanceKitWriter)

	mockTxn.EXPECT().
		FindByID(mock.Anything, txID).
		Return(&transaction.Transaction{
			ID:              txID,
			CategoryID:      &catID,
			Amount:          decimal.RequireFromString("-5.00"),
			TransactionName: merchant,
			MerchantName:    &merchant,
			TransactionDate: date,
			NeedsReview:     false,
			Pending:         true,
		}, nil)
	mockTxn.EXPECT().
		Update(mock.Anything, txID, &transaction.TransactionUpdate{
			Amount:          decimal.RequireFromString("-6.25"),
			TransactionName: merchant,
			MerchantName:    &merchant,
			TransactionDate: date,
			Pending:         false,
		}).
		Return(nil)
	mockFK.EXPECT().
		TouchTransactionLink(mock.Anything, fkTxnID).
		Return(nil)

	action := &FinanceKitUpdateTransaction{
		TransactionID:           txID,
		FinanceKitTransactionID: fkTxnID,
		Amount:                  decimal.RequireFromString("-6.25"),
		Name:                    merchant,
		MerchantName:            &merchant,
		Date:                    date,
		Pending:                 false,
	}

	require.NoError(t, action.Perform(context.Background(), wt))
	assert.True(t, action.Updated)
	mockTxn.AssertExpectations(t)
	mockFK.AssertExpectations(t)
}

func TestFinanceKitUpdateTransaction_Perform_NoOpWhenUnchanged(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())
	fkTxnID := uuid.Must(uuid.NewV4())
	merchant := "Coffee Shop"
	date := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)

	wt := storage.NewWriterForTest()
	mockTxn := wt.Transaction.(*storage.MockITransactionWriter)
	mockFK := wt.FinanceKit.(*storage.MockIFinanceKitWriter)

	mockTxn.EXPECT().
		FindByID(mock.Anything, txID).
		Return(&transaction.Transaction{
			ID:              txID,
			Amount:          decimal.RequireFromString("-5.00"),
			TransactionName: merchant,
			MerchantName:    &merchant,
			TransactionDate: date,
			Pending:         true,
		}, nil)

	action := &FinanceKitUpdateTransaction{
		TransactionID:           txID,
		FinanceKitTransactionID: fkTxnID,
		Amount:                  decimal.RequireFromString("-5.0"),
		Name:                    merchant,
		MerchantName:            &merchant,
		Date:                    date.In(time.FixedZone("CDT", -5*3600)),
		Pending:                 true,
	}

	require.NoError(t, action.Perform(context.Background(), wt))
	assert.False(t, action.Updated)
	mockTxn.AssertNotCalled(t, "Update")
	mockFK.AssertNotCalled(t, "TouchTransactionLink")
}

func TestFinanceKitUpdateTransaction_Perform_NotFound(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())

	wt := storage.NewWriterForTest()
	mockTxn := wt.Transaction.(*storage.MockITransactionWriter)
	mockTxn.EXPECT().FindByID(mock.Anything, txID).Return(nil, nil)

	action := &FinanceKitUpdateTransaction{
		TransactionID:           txID,
		FinanceKitTransactionID: uuid.Must(uuid.NewV4()),
	}

	assert.Error(t, action.Perform(context.Background(), wt))
	mockTxn.AssertNotCalled(t, "Update")
}

func TestFinanceKitUpdateTransaction_Perform_Errors(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())
	fkTxnID := uuid.Must(uuid.NewV4())
	findErr := errors.New("find failed")
	updateErr := errors.New("update failed")
	touchErr := errors.New("touch failed")

	wt1 := storage.NewWriterForTest()
	wt1.Transaction.(*storage.MockITransactionWriter).EXPECT().FindByID(mock.Anything, txID).Return(nil, findErr)
	assert.ErrorIs(t, (&FinanceKitUpdateTransaction{TransactionID: txID}).Perform(context.Background(), wt1), findErr)

	wt2 := storage.NewWriterForTest()
	mockTxn2 := wt2.Transaction.(*storage.MockITransactionWriter)
	mockTxn2.EXPECT().FindByID(mock.Anything, txID).Return(&transaction.Transaction{ID: txID, Pending: true}, nil)
	mockTxn2.EXPECT().Update(mock.Anything, txID, mock.Anything).Return(updateErr)
	assert.ErrorIs(t, (&FinanceKitUpdateTransaction{TransactionID: txID, Pending: false}).Perform(context.Background(), wt2), updateErr)

	wt3 := storage.NewWriterForTest()
	mockTxn3 := wt3.Transaction.(*storage.MockITransactionWriter)
	mockFK3 := wt3.FinanceKit.(*storage.MockIFinanceKitWriter)
	mockTxn3.EXPECT().FindByID(mock.Anything, txID).Return(&transaction.Transaction{ID: txID, Pending: true}, nil)
	mockTxn3.EXPECT().Update(mock.Anything, txID, mock.Anything).Return(nil)
	mockFK3.EXPECT().TouchTransactionLink(mock.Anything, fkTxnID).Return(touchErr)
	assert.ErrorIs(t, (&FinanceKitUpdateTransaction{TransactionID: txID, FinanceKitTransactionID: fkTxnID, Pending: false}).Perform(context.Background(), wt3), touchErr)
}
