package actions

import (
	"context"
	"fmt"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/transaction"
)

// FinanceKitUpdateTransaction updates an existing FinanceKit-linked transaction when any synced field differs.
type FinanceKitUpdateTransaction struct {
	TransactionID           uuid.UUID
	FinanceKitTransactionID uuid.UUID
	Amount                  decimal.Decimal
	Name                    string
	MerchantName            *string
	Date                    time.Time
	Pending                 bool

	Updated bool

	IAction
}

func (a *FinanceKitUpdateTransaction) Perform(ctx context.Context, writer *storage.Writer) error {
	old, err := writer.Transaction.FindByID(ctx, a.TransactionID)
	if err != nil {
		return fmt.Errorf("finding transaction for update: %w", err)
	}
	if old == nil {
		return fmt.Errorf("transaction %s not found", a.TransactionID)
	}

	if old.Amount.Equal(a.Amount) &&
		old.TransactionName == a.Name &&
		stringPtrEqual(old.MerchantName, a.MerchantName) &&
		old.TransactionDate.Equal(a.Date) &&
		old.Pending == a.Pending {
		a.Updated = false
		return nil
	}

	if err := writer.Transaction.Update(ctx, a.TransactionID, &transaction.TransactionUpdate{
		Amount:          a.Amount,
		TransactionName: a.Name,
		MerchantName:    a.MerchantName,
		TransactionDate: a.Date,
		Pending:         a.Pending,
	}); err != nil {
		return fmt.Errorf("updating transaction: %w", err)
	}

	if err := writer.FinanceKit.TouchTransactionLink(ctx, a.FinanceKitTransactionID); err != nil {
		return fmt.Errorf("touching transaction link: %w", err)
	}

	a.Updated = true
	return nil
}

func stringPtrEqual(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}
