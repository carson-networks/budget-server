package executor

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/account"
	"github.com/carson-networks/budget-server/internal/storage/transaction"
	"github.com/carson-networks/budget-server/internal/sync/planner"
)

// LinkStore persists provider-specific external-ID links inside the active transaction.
type LinkStore interface {
	CreateLink(ctx context.Context, externalID string, transactionID uuid.UUID) error
	TouchLink(ctx context.Context, externalID string) error
	DeleteLink(ctx context.Context, externalID string) error
}

// LinkRekeyer is optionally implemented by LinkStores that support re-keying links on take-over.
type LinkRekeyer interface {
	RekeyLink(ctx context.Context, oldExternalID, newExternalID string) error
}

// Executor plans and persists a single account sync batch inside an open storage.Writer transaction.
type Executor struct {
	writer    *storage.Writer
	accountID uuid.UUID
	links     LinkStore
}

func New(writer *storage.Writer, accountID uuid.UUID, links LinkStore) *Executor {
	return &Executor{
		writer:    writer,
		accountID: accountID,
		links:     links,
	}
}

func (e *Executor) Run(ctx context.Context, input planner.PlanInput) (planner.SyncPlan, error) {
	if input.Balance != nil && input.ExistingBalanceAsOf == nil {
		syncRow, err := e.writer.Sync.FindByAccountID(ctx, e.accountID)
		if err != nil {
			return planner.SyncPlan{}, fmt.Errorf("finding sync record: %w", err)
		}
		if syncRow != nil {
			input.ExistingBalanceAsOf = syncRow.BalanceAsOf
		}
	}

	plan := planner.New(input).Plan()

	if err := e.applyInserts(ctx, plan.Inserts); err != nil {
		return planner.SyncPlan{}, err
	}
	if err := e.applyRekeys(ctx, plan.Rekeys); err != nil {
		return planner.SyncPlan{}, err
	}
	if err := e.applyUpdates(ctx, plan.Updates); err != nil {
		return planner.SyncPlan{}, err
	}
	if err := e.applyDeletes(ctx, plan.Deletes); err != nil {
		return planner.SyncPlan{}, err
	}
	if err := e.applyAccount(ctx, plan.Balance, plan.CreditLimit); err != nil {
		return planner.SyncPlan{}, err
	}
	if err := e.writer.Sync.TouchLastSyncedAt(ctx, e.accountID); err != nil {
		return planner.SyncPlan{}, fmt.Errorf("updating last_synced_at: %w", err)
	}

	return plan, nil
}

func (e *Executor) applyInserts(ctx context.Context, inserts []planner.Transaction) error {
	for _, tx := range inserts {
		txID, err := e.writer.Transaction.Insert(ctx, &transaction.TransactionCreate{
			AccountID:       e.accountID,
			CategoryID:      nil,
			Amount:          tx.Amount,
			TransactionName: tx.Name,
			MerchantName:    tx.MerchantName,
			TransactionDate: tx.Date,
			NeedsReview:     true,
			Pending:         tx.Pending,
		})
		if err != nil {
			return fmt.Errorf("inserting transaction: %w", err)
		}
		if err := e.links.CreateLink(ctx, tx.ExternalID, txID); err != nil {
			return fmt.Errorf("creating transaction link: %w", err)
		}
	}
	return nil
}

func (e *Executor) applyRekeys(ctx context.Context, rekeys []planner.RekeyOp) error {
	if len(rekeys) == 0 {
		return nil
	}
	rekeyer, ok := e.links.(LinkRekeyer)
	if !ok {
		return fmt.Errorf("link store does not support re-keying")
	}
	for _, op := range rekeys {
		if err := rekeyer.RekeyLink(ctx, op.OldExternalID, op.NewExternalID); err != nil {
			return fmt.Errorf("re-keying transaction link: %w", err)
		}
	}
	return nil
}

func (e *Executor) applyUpdates(ctx context.Context, updates []planner.LinkedTransaction) error {
	for _, tx := range updates {
		if err := e.writer.Transaction.Update(ctx, tx.TransactionID, &transaction.TransactionUpdate{
			Amount:          tx.Amount,
			TransactionName: tx.Name,
			MerchantName:    tx.MerchantName,
			TransactionDate: tx.Date,
			Pending:         tx.Pending,
		}); err != nil {
			return fmt.Errorf("updating transaction: %w", err)
		}
		if err := e.links.TouchLink(ctx, tx.ExternalID); err != nil {
			return fmt.Errorf("touching transaction link: %w", err)
		}
	}
	return nil
}

func (e *Executor) applyDeletes(ctx context.Context, deletes []planner.DeleteOp) error {
	for _, del := range deletes {
		if _, err := e.writer.Transaction.Delete(ctx, del.TransactionID); err != nil {
			return fmt.Errorf("deleting transaction: %w", err)
		}
		if err := e.links.DeleteLink(ctx, del.ExternalID); err != nil {
			return fmt.Errorf("deleting transaction link: %w", err)
		}
	}
	return nil
}

func (e *Executor) applyAccount(ctx context.Context, bal *planner.Balance, creditLimit *decimal.Decimal) error {
	if bal == nil && creditLimit == nil {
		return nil
	}
	update := &account.AccountUpdate{
		CreditLimit: creditLimit,
	}
	if bal != nil {
		amount := bal.Amount
		update.Balance = &amount
	}
	if err := e.writer.Account.Update(ctx, e.accountID, update); err != nil {
		return fmt.Errorf("updating account balance: %w", err)
	}
	if bal != nil {
		if err := e.writer.Sync.SetBalanceAsOf(ctx, e.accountID, bal.AsOf); err != nil {
			return fmt.Errorf("updating sync balance_as_of: %w", err)
		}
	}
	return nil
}
