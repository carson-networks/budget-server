package actions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"

	"github.com/carson-networks/budget-server/internal/storage"
	fkstore "github.com/carson-networks/budget-server/internal/storage/financekit"
	"github.com/carson-networks/budget-server/internal/storage/transaction"
)

var ErrFinanceKitSyncVersionConflict = errors.New("FinanceKit account sync version conflict")

// FinanceKitTransactionInput is one parsed Wallet transaction for FinanceKitAddTransactions.
type FinanceKitTransactionInput struct {
	FinanceKitTransactionID uuid.UUID
	Amount                  decimal.Decimal
	IsCredit                bool
	Description             string
	MerchantName            *string
	MerchantCategoryCode    *int32
	TransactionDate         time.Time
	Rejected                bool
}

// FinanceKitAddTransactions idempotently inserts FinanceKit transactions for one linked account and advances its sync state.
type FinanceKitAddTransactions struct {
	FinanceKitAccountID  uuid.UUID
	APIKeyID             uuid.UUID
	ExpectedSyncVersion  *int64
	NextTransactionToken []byte
	Transactions         []FinanceKitTransactionInput

	Inserted    int32
	Unchanged   int32
	SyncVersion int64

	IAction
}

func (a *FinanceKitAddTransactions) Perform(ctx context.Context, writer *storage.Writer) error {
	link, err := writer.FinanceKit.FindAccountLinkForUpdate(ctx, a.FinanceKitAccountID)
	if err != nil {
		return err
	}
	if link == nil {
		return ErrFinanceKitLinkNotFound
	}
	if link.APIKeyID != a.APIKeyID {
		ownerKey, err := writer.APIKeys.FindByID(ctx, link.APIKeyID)
		if err != nil {
			return err
		}
		ownerName := ""
		if ownerKey != nil {
			ownerName = ownerKey.Name
		}
		return &AccountOwnedByAnotherKeyError{OwnerKeyName: ownerName}
	}
	if a.ExpectedSyncVersion != nil && *a.ExpectedSyncVersion != link.SyncVersion {
		return ErrFinanceKitSyncVersionConflict
	}

	txnIDs := make([]uuid.UUID, 0, len(a.Transactions))
	for _, item := range a.Transactions {
		if item.Rejected {
			continue
		}
		txnIDs = append(txnIDs, item.FinanceKitTransactionID)
	}

	existingLinks, err := writer.FinanceKit.FindTransactionLinksByIDs(ctx, txnIDs)
	if err != nil {
		return fmt.Errorf("finding existing transaction links: %w", err)
	}

	for _, item := range a.Transactions {
		if item.Rejected {
			continue
		}
		if _, exists := existingLinks[item.FinanceKitTransactionID]; exists {
			a.Unchanged++
			continue
		}

		amount := item.Amount
		if !item.IsCredit {
			amount = amount.Neg()
		}
		txName := item.Description
		if item.MerchantName != nil && *item.MerchantName != "" {
			txName = *item.MerchantName
		}

		txID, err := writer.Transaction.Insert(ctx, &transaction.TransactionCreate{
			AccountID:       link.AccountID,
			CategoryID:      nil,
			Amount:          amount,
			TransactionName: txName,
			MerchantName:    item.MerchantName,
			TransactionDate: item.TransactionDate,
			NeedsReview:     true,
		})
		if err != nil {
			return fmt.Errorf("inserting transaction: %w", err)
		}

		newLink := &fkstore.TransactionLink{
			FinanceKitTransactionID: item.FinanceKitTransactionID,
			TransactionID:           txID,
			AccountID:               link.AccountID,
			MerchantCategoryCode:    item.MerchantCategoryCode,
		}
		if err := writer.FinanceKit.CreateTransactionLink(ctx, newLink); err != nil {
			return fmt.Errorf("creating transaction link: %w", err)
		}

		existingLinks[item.FinanceKitTransactionID] = newLink
		a.Inserted++
	}

	syncVersion, err := writer.FinanceKit.AdvanceAccountSyncState(ctx, a.FinanceKitAccountID, a.NextTransactionToken, false)
	if err != nil {
		return fmt.Errorf("advancing account sync state: %w", err)
	}
	a.SyncVersion = syncVersion
	return nil
}
