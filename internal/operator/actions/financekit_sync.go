package actions

import (
	"context"
	"errors"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"

	"github.com/carson-networks/budget-server/internal/storage"
)

var ErrFinanceKitSyncVersionConflict = errors.New("FinanceKit account sync version conflict")

// FinanceKitTransactionInput is one parsed Wallet transaction for FinanceKitSync.
type FinanceKitTransactionInput struct {
	FinanceKitTransactionID uuid.UUID
	Amount                  decimal.Decimal
	IsCredit                bool
	Description             string
	MerchantName            *string
	MerchantCategoryCode    *int32
	TransactionDate         time.Time
	Pending                 bool
	Rejected                bool
}

// FinanceKitSync idempotently inserts, updates, and deletes FinanceKit transactions for one linked account and advances its sync state.
type FinanceKitSync struct {
	FinanceKitAccountID   uuid.UUID
	APIKeyID              uuid.UUID
	ExpectedSyncVersion   *int64
	NextTransactionToken  []byte
	Transactions          []FinanceKitTransactionInput
	DeletedTransactionIDs []uuid.UUID
	BalanceSnapshot       *FinanceKitBalanceSnapshot
	CreditLimit           *decimal.Decimal
	Reconcile             bool
	PresentTransactionIDs []uuid.UUID

	Inserted    int32
	Updated     int32
	Deleted     int32
	Unchanged   int32
	SyncVersion int64

	IAction
}

func (a *FinanceKitSync) Perform(ctx context.Context, writer *storage.Writer) error {
	link, err := lockAndAuthorizeFinanceKitLink(ctx, writer, a.FinanceKitAccountID, a.APIKeyID, a.ExpectedSyncVersion)
	if err != nil {
		return err
	}

	syncer := &financeKitSyncer{writer: writer, link: link}
	if err := syncer.loadExistingLinks(ctx, a.Transactions, a.DeletedTransactionIDs); err != nil {
		return err
	}
	if err := syncer.applyTransactions(ctx, a.Transactions); err != nil {
		return err
	}
	if err := syncer.applyDeletions(ctx, a.DeletedTransactionIDs); err != nil {
		return err
	}
	if a.Reconcile {
		if err := syncer.reconcileOrphans(ctx, a.PresentTransactionIDs); err != nil {
			return err
		}
	}
	if err := syncer.applyBalanceAndLimit(ctx, a.BalanceSnapshot, a.CreditLimit); err != nil {
		return err
	}
	isTrailingSyncBatch := (len(a.Transactions) == 0 && len(a.DeletedTransactionIDs) == 0 && a.NextTransactionToken == nil) ||
		a.BalanceSnapshot != nil || a.CreditLimit != nil || a.Reconcile
	syncVersion, err := syncer.commitSyncState(ctx, a.NextTransactionToken, a.Reconcile, isTrailingSyncBatch)
	if err != nil {
		return err
	}

	a.Inserted = syncer.inserted
	a.Updated = syncer.updated
	a.Deleted = syncer.deleted
	a.Unchanged = syncer.unchanged
	a.SyncVersion = syncVersion
	return nil
}
