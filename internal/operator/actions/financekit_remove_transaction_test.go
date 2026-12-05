package actions

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/transaction"
)

func TestFinanceKitRemoveTransaction_Perform_Success(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())
	fkTxnID := uuid.Must(uuid.NewV4())

	wt := storage.NewWriterForTest()
	mockTxn := wt.Transaction.(*storage.MockITransactionWriter)
	mockFK := wt.FinanceKit.(*storage.MockIFinanceKitWriter)

	mockTxn.EXPECT().Delete(mock.Anything, txID).Return(&transaction.Transaction{ID: txID}, nil)
	mockFK.EXPECT().DeleteTransactionLink(mock.Anything, fkTxnID).Return(nil)

	action := &FinanceKitRemoveTransaction{
		TransactionID:           txID,
		FinanceKitTransactionID: fkTxnID,
	}

	require.NoError(t, action.Perform(context.Background(), wt))
	mockTxn.AssertExpectations(t)
	mockFK.AssertExpectations(t)
}

func TestFinanceKitRemoveTransaction_Perform_DeleteError(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())
	fkTxnID := uuid.Must(uuid.NewV4())
	deleteErr := errors.New("delete failed")

	wt := storage.NewWriterForTest()
	mockTxn := wt.Transaction.(*storage.MockITransactionWriter)
	mockFK := wt.FinanceKit.(*storage.MockIFinanceKitWriter)

	mockTxn.EXPECT().Delete(mock.Anything, txID).Return(nil, deleteErr)

	action := &FinanceKitRemoveTransaction{
		TransactionID:           txID,
		FinanceKitTransactionID: fkTxnID,
	}

	assert.ErrorIs(t, action.Perform(context.Background(), wt), deleteErr)
	mockFK.AssertNotCalled(t, "DeleteTransactionLink")
}

func TestFinanceKitRemoveTransaction_Perform_DeleteLinkError(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())
	fkTxnID := uuid.Must(uuid.NewV4())
	linkErr := errors.New("link delete failed")

	wt := storage.NewWriterForTest()
	mockTxn := wt.Transaction.(*storage.MockITransactionWriter)
	mockFK := wt.FinanceKit.(*storage.MockIFinanceKitWriter)

	mockTxn.EXPECT().Delete(mock.Anything, txID).Return(&transaction.Transaction{ID: txID}, nil)
	mockFK.EXPECT().DeleteTransactionLink(mock.Anything, fkTxnID).Return(linkErr)

	action := &FinanceKitRemoveTransaction{
		TransactionID:           txID,
		FinanceKitTransactionID: fkTxnID,
	}

	assert.ErrorIs(t, action.Perform(context.Background(), wt), linkErr)
}
