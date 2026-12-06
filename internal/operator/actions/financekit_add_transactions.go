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
	Pending                 bool
	Rejected                bool
}

// FinanceKitAddTransactions idempotently inserts, updates, and deletes FinanceKit transactions for one linked account and advances its sync state.
type FinanceKitAddTransactions struct {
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

	txnIDs := make([]uuid.UUID, 0, len(a.Transactions)+len(a.DeletedTransactionIDs))
	seenIDs := make(map[uuid.UUID]struct{}, len(a.Transactions)+len(a.DeletedTransactionIDs))
	for _, item := range a.Transactions {
		if _, seen := seenIDs[item.FinanceKitTransactionID]; !seen {
			seenIDs[item.FinanceKitTransactionID] = struct{}{}
			txnIDs = append(txnIDs, item.FinanceKitTransactionID)
		}
	}
	for _, delID := range a.DeletedTransactionIDs {
		if _, seen := seenIDs[delID]; !seen {
			seenIDs[delID] = struct{}{}
			txnIDs = append(txnIDs, delID)
		}
	}

	existingLinks, err := writer.FinanceKit.FindTransactionLinksByIDs(ctx, txnIDs)
	if err != nil {
		return fmt.Errorf("finding existing transaction links: %w", err)
	}

	for _, item := range a.Transactions {
		existingLink, exists := existingLinks[item.FinanceKitTransactionID]
		if item.Rejected {
			if exists {
				if existingLink.AccountID != link.AccountID {
					return fmt.Errorf("transaction %s belongs to another account", item.FinanceKitTransactionID)
				}
				removeAction := &FinanceKitRemoveTransaction{
					TransactionID:           existingLink.TransactionID,
					FinanceKitTransactionID: item.FinanceKitTransactionID,
				}
				if err := removeAction.Perform(ctx, writer); err != nil {
					return err
				}
				delete(existingLinks, item.FinanceKitTransactionID)
				a.Deleted++
			}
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

		if exists {
			if existingLink.AccountID != link.AccountID {
				return fmt.Errorf("transaction %s belongs to another account", item.FinanceKitTransactionID)
			}
			updateAction := &FinanceKitUpdateTransaction{
				TransactionID:           existingLink.TransactionID,
				FinanceKitTransactionID: item.FinanceKitTransactionID,
				Amount:                  amount,
				Name:                    txName,
				MerchantName:            item.MerchantName,
				Date:                    item.TransactionDate,
				Pending:                 item.Pending,
			}
			if err := updateAction.Perform(ctx, writer); err != nil {
				return err
			}
			if updateAction.Updated {
				a.Updated++
			} else {
				a.Unchanged++
			}
			continue
		}

		txID, err := writer.Transaction.Insert(ctx, &transaction.TransactionCreate{
			AccountID:       link.AccountID,
			CategoryID:      nil,
			Amount:          amount,
			TransactionName: txName,
			MerchantName:    item.MerchantName,
			TransactionDate: item.TransactionDate,
			NeedsReview:     true,
			Pending:         item.Pending,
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

	for _, delID := range a.DeletedTransactionIDs {
		existingLink, exists := existingLinks[delID]
		if !exists {
			continue
		}
		if existingLink.AccountID != link.AccountID {
			return fmt.Errorf("transaction %s belongs to another account", delID)
		}
		removeAction := &FinanceKitRemoveTransaction{
			TransactionID:           existingLink.TransactionID,
			FinanceKitTransactionID: delID,
		}
		if err := removeAction.Perform(ctx, writer); err != nil {
			return err
		}
		delete(existingLinks, delID)
		a.Deleted++
	}

	if a.Reconcile {
		accountLinks, err := writer.FinanceKit.ListTransactionLinksByAccountID(ctx, link.AccountID)
		if err != nil {
			return fmt.Errorf("listing transaction links for reconcile: %w", err)
		}
		presentSet := make(map[uuid.UUID]struct{}, len(a.PresentTransactionIDs))
		for _, id := range a.PresentTransactionIDs {
			presentSet[id] = struct{}{}
		}
		for _, txLink := range accountLinks {
			if _, present := presentSet[txLink.FinanceKitTransactionID]; present {
				continue
			}
			removeAction := &FinanceKitRemoveTransaction{
				TransactionID:           txLink.TransactionID,
				FinanceKitTransactionID: txLink.FinanceKitTransactionID,
			}
			if err := removeAction.Perform(ctx, writer); err != nil {
				return err
			}
			a.Deleted++
		}
	}

	if a.BalanceSnapshot != nil || a.CreditLimit != nil {
		setBalanceAction := &FinanceKitSetAccountBalance{
			AccountID:       link.AccountID,
			BalanceSnapshot: a.BalanceSnapshot,
			CreditLimit:     a.CreditLimit,
		}
		if err := setBalanceAction.Perform(ctx, writer); err != nil {
			return err
		}
	}

	syncVersion, err := writer.FinanceKit.AdvanceAccountSyncState(ctx, a.FinanceKitAccountID, a.NextTransactionToken, a.Reconcile)
	if err != nil {
		return fmt.Errorf("advancing account sync state: %w", err)
	}
	if err := writer.Sync.TouchLastSyncedAt(ctx, link.AccountID); err != nil {
		return fmt.Errorf("updating last_synced_at: %w", err)
	}
	a.SyncVersion = syncVersion
	return nil
}
