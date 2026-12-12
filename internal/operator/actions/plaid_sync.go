package actions

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/storage"
	plaidstore "github.com/carson-networks/budget-server/internal/storage/plaid"
	"github.com/carson-networks/budget-server/internal/sync/executor"
	"github.com/carson-networks/budget-server/internal/sync/planner"
)

// PlaidSync idempotently syncs Plaid transactions and balance for one linked account.
type PlaidSync struct {
	AccountID      uuid.UUID
	PlaidAccountID string
	Transactions   []planner.IncomingTransaction
	DeletedIDs     []string
	Balance        *planner.Balance

	IAction
}

func (a *PlaidSync) Perform(ctx context.Context, writer *storage.Writer) error {
	existing, err := a.loadExisting(ctx, writer)
	if err != nil {
		return err
	}

	planInput := planner.PlanInput{
		Transactions: a.Transactions,
		DeletedIDs:   a.DeletedIDs,
		Balance:      a.Balance,
		Existing:     existing,
	}
	links := &plaidLinkStore{
		writer:         writer,
		plaidAccountID: a.PlaidAccountID,
	}
	if _, err := executor.New(writer, a.AccountID, links).Run(ctx, planInput); err != nil {
		return err
	}
	return nil
}

func (a *PlaidSync) loadExisting(ctx context.Context, writer *storage.Writer) (map[string]planner.LinkedTransaction, error) {
	needsRow := make(map[string]struct{}, len(a.Transactions))
	seen := make(map[string]struct{}, len(a.Transactions)+len(a.DeletedIDs))
	ids := make([]string, 0, len(a.Transactions)+len(a.DeletedIDs))

	for _, tx := range a.Transactions {
		if !tx.Rejected {
			needsRow[tx.ExternalID] = struct{}{}
		}
		if _, ok := seen[tx.ExternalID]; !ok {
			seen[tx.ExternalID] = struct{}{}
			ids = append(ids, tx.ExternalID)
		}
	}
	for _, id := range a.DeletedIDs {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}

	existing := make(map[string]planner.LinkedTransaction, len(ids))
	for _, id := range ids {
		link, err := writer.Plaid.FindTransactionLink(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("finding plaid transaction link %s: %w", id, err)
		}
		if link == nil {
			continue
		}
		entry := planner.LinkedTransaction{
			Transaction:   planner.Transaction{ExternalID: id},
			TransactionID: link.TransactionID,
		}
		if _, load := needsRow[id]; load {
			row, err := writer.Transaction.FindByID(ctx, link.TransactionID)
			if err != nil {
				return nil, fmt.Errorf("finding transaction for update: %w", err)
			}
			if row == nil {
				return nil, fmt.Errorf("transaction %s not found", link.TransactionID)
			}
			entry.Amount = row.Amount
			entry.Name = row.TransactionName
			entry.MerchantName = row.MerchantName
			entry.Date = row.TransactionDate
			entry.Pending = row.Pending
		}
		existing[id] = entry
	}
	return existing, nil
}

type plaidLinkStore struct {
	writer         *storage.Writer
	plaidAccountID string
}

func (s *plaidLinkStore) CreateLink(ctx context.Context, externalID string, transactionID uuid.UUID) error {
	return s.writer.Plaid.CreateTransactionLink(ctx, &plaidstore.TransactionLink{
		PlaidTransactionID: externalID,
		TransactionID:      transactionID,
		PlaidAccountID:     s.plaidAccountID,
	})
}

func (s *plaidLinkStore) TouchLink(_ context.Context, _ string) error {
	return nil
}

func (s *plaidLinkStore) DeleteLink(ctx context.Context, externalID string) error {
	return s.writer.Plaid.DeleteTransactionLink(ctx, externalID)
}
