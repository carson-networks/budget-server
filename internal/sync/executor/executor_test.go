package executor

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/account"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	"github.com/carson-networks/budget-server/internal/storage/transaction"
	"github.com/carson-networks/budget-server/internal/sync/planner"
)

type fakeLinkStore struct {
	created map[string]uuid.UUID
	touched []string
	deleted []string
}

func (f *fakeLinkStore) CreateLink(_ context.Context, externalID string, transactionID uuid.UUID) error {
	if f.created == nil {
		f.created = make(map[string]uuid.UUID)
	}
	f.created[externalID] = transactionID
	return nil
}

func (f *fakeLinkStore) TouchLink(_ context.Context, externalID string) error {
	f.touched = append(f.touched, externalID)
	return nil
}

func (f *fakeLinkStore) DeleteLink(_ context.Context, externalID string) error {
	f.deleted = append(f.deleted, externalID)
	return nil
}

func TestExecutorRun_PersistsAllOperations(t *testing.T) {
	ctx := context.Background()
	writer := storage.NewWriterForTest()
	mockTxn := writer.Transaction.(*storage.MockITransactionWriter)
	mockAcc := writer.Account.(*storage.MockIAccountWriter)
	mockSync := writer.Sync.(*storage.MockISyncWriter)

	accountID := uuid.Must(uuid.NewV4())
	insertedTxID := uuid.Must(uuid.NewV4())
	updatedTxID := uuid.Must(uuid.NewV4())
	deletedTxID := uuid.Must(uuid.NewV4())
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	older := now.Add(-time.Hour)
	limit := decimal.RequireFromString("5000.00")

	mockSync.On("FindByAccountID", ctx, accountID).Return(&syncstore.Sync{
		AccountID:   accountID,
		BalanceAsOf: &older,
	}, nil)
	mockTxn.On("Insert", ctx, mock.MatchedBy(func(c *transaction.TransactionCreate) bool {
		return c.AccountID == accountID &&
			c.Amount.Equal(decimal.RequireFromString("-12.00")) &&
			c.TransactionName == "New Coffee" &&
			c.NeedsReview &&
			c.Pending
	})).Return(insertedTxID, nil)
	mockTxn.On("Update", ctx, updatedTxID, mock.MatchedBy(func(u *transaction.TransactionUpdate) bool {
		return u.Amount.Equal(decimal.RequireFromString("-20.00")) &&
			u.TransactionName == "Booked Lunch" &&
			!u.Pending
	})).Return(nil)
	mockTxn.On("Delete", ctx, deletedTxID).Return(&transaction.Transaction{ID: deletedTxID}, nil)
	mockAcc.On("Update", ctx, accountID, mock.MatchedBy(func(u *account.AccountUpdate) bool {
		return u.Balance != nil && u.Balance.Equal(decimal.RequireFromString("320.50")) &&
			u.CreditLimit != nil && u.CreditLimit.Equal(limit)
	})).Return(nil)
	mockSync.On("SetBalanceAsOf", ctx, accountID, now).Return(nil)
	mockSync.On("TouchLastSyncedAt", ctx, accountID).Return(nil)

	links := &fakeLinkStore{}
	plan, err := New(writer, accountID, links).Run(ctx, planner.PlanInput{
		Existing: map[string]planner.LinkedTransaction{
			"ext-upd": {
				Transaction: planner.Transaction{
					ExternalID: "ext-upd",
					Amount:     decimal.RequireFromString("-20.00"),
					Name:       "Pending Lunch",
					Date:       now,
					Pending:    true,
				},
				TransactionID: updatedTxID,
			},
			"ext-del": {
				Transaction:   planner.Transaction{ExternalID: "ext-del", Date: now},
				TransactionID: deletedTxID,
			},
		},
		Transactions: []planner.IncomingTransaction{
			{ExternalID: "ext-new", Amount: decimal.RequireFromString("-12.00"), Name: "New Coffee", Date: now, Pending: true},
			{ExternalID: "ext-upd", Amount: decimal.RequireFromString("-20.00"), Name: "Booked Lunch", Date: now, Pending: false},
		},
		DeletedIDs:  []string{"ext-del"},
		Balance:     &planner.Balance{Amount: decimal.RequireFromString("320.50"), AsOf: now},
		CreditLimit: &limit,
	})

	require.NoError(t, err)
	assert.Equal(t, planner.Counts{Inserted: 1, Updated: 1, Deleted: 1}, plan.Counts)
	assert.Equal(t, map[string]uuid.UUID{"ext-new": insertedTxID}, links.created)
	assert.Equal(t, []string{"ext-upd"}, links.touched)
	assert.Equal(t, []string{"ext-del"}, links.deleted)
	mockTxn.AssertExpectations(t)
	mockAcc.AssertExpectations(t)
	mockSync.AssertExpectations(t)
}

func TestExecutorRun_StaleBalanceSkipsAccountUpdate(t *testing.T) {
	ctx := context.Background()
	writer := storage.NewWriterForTest()
	mockAcc := writer.Account.(*storage.MockIAccountWriter)
	mockSync := writer.Sync.(*storage.MockISyncWriter)

	accountID := uuid.Must(uuid.NewV4())
	existingAsOf := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	staleAsOf := existingAsOf.Add(-time.Hour)

	mockSync.On("FindByAccountID", ctx, accountID).Return(&syncstore.Sync{
		AccountID:   accountID,
		BalanceAsOf: &existingAsOf,
	}, nil)
	mockSync.On("TouchLastSyncedAt", ctx, accountID).Return(nil)

	plan, err := New(writer, accountID, &fakeLinkStore{}).Run(ctx, planner.PlanInput{
		Balance: &planner.Balance{Amount: decimal.RequireFromString("100.00"), AsOf: staleAsOf},
	})

	require.NoError(t, err)
	assert.Nil(t, plan.Balance)
	mockAcc.AssertNotCalled(t, "Update", mock.Anything, mock.Anything, mock.Anything)
	mockSync.AssertNotCalled(t, "SetBalanceAsOf", mock.Anything, mock.Anything, mock.Anything)
	mockSync.AssertExpectations(t)
}

type fakeRekeyLinkStore struct {
	fakeLinkStore
	events []string
}

func (f *fakeRekeyLinkStore) RekeyLink(_ context.Context, oldExternalID, newExternalID string) error {
	f.events = append(f.events, "rekey:"+oldExternalID+"->"+newExternalID)
	return nil
}

func (f *fakeRekeyLinkStore) TouchLink(ctx context.Context, externalID string) error {
	f.events = append(f.events, "touch:"+externalID)
	return f.fakeLinkStore.TouchLink(ctx, externalID)
}

func TestExecutorRun_RekeysBeforeUpdate(t *testing.T) {
	ctx := context.Background()
	writer := storage.NewWriterForTest()
	mockTxn := writer.Transaction.(*storage.MockITransactionWriter)
	mockSync := writer.Sync.(*storage.MockISyncWriter)

	accountID := uuid.Must(uuid.NewV4())
	txID := uuid.Must(uuid.NewV4())
	cutoff := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	day := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)

	mockTxn.On("Update", ctx, txID, mock.MatchedBy(func(u *transaction.TransactionUpdate) bool {
		return u.Amount.Equal(decimal.RequireFromString("-20.00")) && !u.Pending
	})).Return(nil)
	mockSync.On("TouchLastSyncedAt", ctx, accountID).Return(nil)

	links := &fakeRekeyLinkStore{}
	plan, err := New(writer, accountID, links).Run(ctx, planner.PlanInput{
		SyncCutoffDate: &cutoff,
		Unclaimed: []planner.LinkedTransaction{
			{
				Transaction:   planner.Transaction{ExternalID: "old-1", Amount: decimal.RequireFromString("-20.00"), Name: "Lunch", Date: day, Pending: true},
				TransactionID: txID,
			},
		},
		Transactions: []planner.IncomingTransaction{
			{Transaction: planner.Transaction{ExternalID: "new-1", Amount: decimal.RequireFromString("-20.00"), Name: "Lunch", Date: day, Pending: false}},
		},
	})

	require.NoError(t, err)
	assert.Equal(t, planner.Counts{Updated: 1}, plan.Counts)
	assert.Equal(t, []string{"rekey:old-1->new-1", "touch:new-1"}, links.events)
	mockTxn.AssertExpectations(t)
	mockSync.AssertExpectations(t)
}
