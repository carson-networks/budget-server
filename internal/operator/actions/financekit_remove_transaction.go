package actions

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/storage"
)

// FinanceKitRemoveTransaction deletes a FinanceKit-linked transaction and its link row.
type FinanceKitRemoveTransaction struct {
	TransactionID           uuid.UUID
	FinanceKitTransactionID uuid.UUID

	IAction
}

func (a *FinanceKitRemoveTransaction) Perform(ctx context.Context, writer *storage.Writer) error {
	if _, err := writer.Transaction.Delete(ctx, a.TransactionID); err != nil {
		return fmt.Errorf("deleting transaction: %w", err)
	}

	if err := writer.FinanceKit.DeleteTransactionLink(ctx, a.FinanceKitTransactionID); err != nil {
		return fmt.Errorf("deleting transaction link: %w", err)
	}

	return nil
}
