package actions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/account"
	fkstore "github.com/carson-networks/budget-server/internal/storage/financekit"
	"github.com/carson-networks/budget-server/internal/storage/transaction"
)

var ErrFinanceKitCreditLimitOnCashAccount = errors.New("credit limit is not supported on cash accounts")

// FinanceKitBalanceEntry is one parsed Wallet balance entry (available or booked).
type FinanceKitBalanceEntry struct {
	Amount   decimal.Decimal
	IsCredit bool
	AsOf     time.Time
}

// FinanceKitBalanceSnapshot holds the optional available and booked entries from Wallet.
type FinanceKitBalanceSnapshot struct {
	Available *FinanceKitBalanceEntry
	Booked    *FinanceKitBalanceEntry
}

// financeKitSyncer coordinates idempotent transaction, balance, and sync-state updates for one FinanceKit link.
type financeKitSyncer struct {
	writer        *storage.Writer
	link          *fkstore.AccountLink
	existingLinks map[uuid.UUID]*fkstore.TransactionLink

	inserted  int32
	updated   int32
	deleted   int32
	unchanged int32
}

func lockAndAuthorizeFinanceKitLink(
	ctx context.Context,
	writer *storage.Writer,
	fkAccountID uuid.UUID,
	apiKeyID uuid.UUID,
	expectedSyncVersion *int64,
) (*fkstore.AccountLink, error) {
	link, err := writer.FinanceKit.FindAccountLinkForUpdate(ctx, fkAccountID)
	if err != nil {
		return nil, err
	}
	if link == nil {
		return nil, ErrFinanceKitLinkNotFound
	}
	if err := authorizeActiveFinanceKitLink(ctx, writer, link, apiKeyID); err != nil {
		return nil, err
	}
	if expectedSyncVersion != nil && *expectedSyncVersion != link.SyncVersion {
		return nil, ErrFinanceKitSyncVersionConflict
	}
	return link, nil
}

func authorizeActiveFinanceKitLink(
	ctx context.Context,
	writer *storage.Writer,
	link *fkstore.AccountLink,
	callerKeyID uuid.UUID,
) error {
	if !link.Inactive && link.APIKeyID == callerKeyID {
		return nil
	}

	ownerKeyID := link.APIKeyID
	if link.Inactive {
		accountLinks, err := writer.FinanceKit.ListAccountLinksByAccountID(ctx, link.AccountID)
		if err != nil {
			return err
		}
		ownerKeyID = uuid.Nil
		for _, candidate := range accountLinks {
			if !candidate.Inactive {
				ownerKeyID = candidate.APIKeyID
				break
			}
		}
	}

	ownerName := ""
	if ownerKeyID != uuid.Nil {
		ownerKey, err := writer.APIKeys.FindByID(ctx, ownerKeyID)
		if err != nil {
			return err
		}
		if ownerKey != nil && ownerKey.RevokedAt == nil {
			ownerName = ownerKey.Name
		}
	}
	return &AccountOwnedByAnotherKeyError{OwnerKeyName: ownerName}
}

func (s *financeKitSyncer) loadExistingLinks(
	ctx context.Context,
	txns []FinanceKitTransactionInput,
	deletedIDs []uuid.UUID,
) error {
	txnIDs := make([]uuid.UUID, 0, len(txns)+len(deletedIDs))
	seenIDs := make(map[uuid.UUID]struct{}, len(txns)+len(deletedIDs))
	for _, item := range txns {
		if _, seen := seenIDs[item.FinanceKitTransactionID]; !seen {
			seenIDs[item.FinanceKitTransactionID] = struct{}{}
			txnIDs = append(txnIDs, item.FinanceKitTransactionID)
		}
	}
	for _, delID := range deletedIDs {
		if _, seen := seenIDs[delID]; !seen {
			seenIDs[delID] = struct{}{}
			txnIDs = append(txnIDs, delID)
		}
	}

	existingLinks, err := s.writer.FinanceKit.FindTransactionLinksByIDs(ctx, txnIDs)
	if err != nil {
		return fmt.Errorf("finding existing transaction links: %w", err)
	}
	s.existingLinks = existingLinks
	return nil
}

func (s *financeKitSyncer) applyTransactions(ctx context.Context, txns []FinanceKitTransactionInput) error {
	for _, item := range txns {
		if err := s.applyTransaction(ctx, item); err != nil {
			return err
		}
	}
	return nil
}

func (s *financeKitSyncer) applyTransaction(ctx context.Context, item FinanceKitTransactionInput) error {
	existingLink, exists := s.existingLinks[item.FinanceKitTransactionID]
	if item.Rejected {
		if !exists {
			return nil
		}
		return s.removeLinkedTransaction(ctx, existingLink, item.FinanceKitTransactionID)
	}

	amount, txName := normalizeTransactionFields(item)

	if exists {
		if existingLink.AccountID != s.link.AccountID {
			return fmt.Errorf("transaction %s belongs to another account", item.FinanceKitTransactionID)
		}
		return s.applyTransactionUpdate(ctx, existingLink.TransactionID, item, amount, txName)
	}

	if s.link.SyncCutoffDate != nil {
		if !item.Pending && item.TransactionDate.Before(*s.link.SyncCutoffDate) {
			s.unchanged++
			return nil
		}
		rekeyed, err := s.tryOverlapRekey(ctx, item, amount, txName)
		if err != nil {
			return err
		}
		if rekeyed {
			return nil
		}
	}

	return s.insertNew(ctx, item, amount, txName)
}

func (s *financeKitSyncer) tryOverlapRekey(
	ctx context.Context,
	item FinanceKitTransactionInput,
	amount decimal.Decimal,
	txName string,
) (bool, error) {
	rekeyTarget, err := s.writer.FinanceKit.FindUnclaimedTransactionLink(
		ctx,
		s.link.AccountID,
		s.link.FinanceKitAccountID,
		amount,
		item.TransactionDate,
		txName,
	)
	if err != nil {
		return false, fmt.Errorf("finding unclaimed transaction link: %w", err)
	}
	if rekeyTarget == nil {
		return false, nil
	}

	if err := s.writer.FinanceKit.RekeyTransactionLink(
		ctx,
		rekeyTarget.FinanceKitTransactionID,
		item.FinanceKitTransactionID,
		s.link.FinanceKitAccountID,
		item.MerchantCategoryCode,
	); err != nil {
		return false, fmt.Errorf("rekeying transaction link: %w", err)
	}

	if err := s.applyTransactionUpdate(ctx, rekeyTarget.TransactionID, item, amount, txName); err != nil {
		return false, err
	}

	delete(s.existingLinks, rekeyTarget.FinanceKitTransactionID)
	fkAccID := s.link.FinanceKitAccountID
	s.existingLinks[item.FinanceKitTransactionID] = &fkstore.TransactionLink{
		FinanceKitTransactionID: item.FinanceKitTransactionID,
		TransactionID:           rekeyTarget.TransactionID,
		AccountID:               s.link.AccountID,
		FinanceKitAccountID:     &fkAccID,
		MerchantCategoryCode:    item.MerchantCategoryCode,
	}
	return true, nil
}

func (s *financeKitSyncer) applyTransactionUpdate(
	ctx context.Context,
	transactionID uuid.UUID,
	item FinanceKitTransactionInput,
	amount decimal.Decimal,
	txName string,
) error {
	updated, err := s.updateTransactionIfChanged(
		ctx,
		transactionID,
		item.FinanceKitTransactionID,
		amount,
		txName,
		item.MerchantName,
		item.TransactionDate,
		item.Pending,
	)
	if err != nil {
		return err
	}
	if updated {
		s.updated++
	} else {
		s.unchanged++
	}
	return nil
}

func (s *financeKitSyncer) updateTransactionIfChanged(
	ctx context.Context,
	transactionID uuid.UUID,
	fkTxnID uuid.UUID,
	amount decimal.Decimal,
	name string,
	merchantName *string,
	date time.Time,
	pending bool,
) (bool, error) {
	old, err := s.writer.Transaction.FindByID(ctx, transactionID)
	if err != nil {
		return false, fmt.Errorf("finding transaction for update: %w", err)
	}
	if old == nil {
		return false, fmt.Errorf("transaction %s not found", transactionID)
	}

	if old.Amount.Equal(amount) &&
		old.TransactionName == name &&
		stringPtrEqual(old.MerchantName, merchantName) &&
		old.TransactionDate.Equal(date) &&
		old.Pending == pending {
		return false, nil
	}

	if err := s.writer.Transaction.Update(ctx, transactionID, &transaction.TransactionUpdate{
		Amount:          amount,
		TransactionName: name,
		MerchantName:    merchantName,
		TransactionDate: date,
		Pending:         pending,
	}); err != nil {
		return false, fmt.Errorf("updating transaction: %w", err)
	}

	if err := s.writer.FinanceKit.TouchTransactionLink(ctx, fkTxnID); err != nil {
		return false, fmt.Errorf("touching transaction link: %w", err)
	}

	return true, nil
}

func (s *financeKitSyncer) insertNew(
	ctx context.Context,
	item FinanceKitTransactionInput,
	amount decimal.Decimal,
	txName string,
) error {
	txID, err := s.writer.Transaction.Insert(ctx, &transaction.TransactionCreate{
		AccountID:       s.link.AccountID,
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

	fkAccID := s.link.FinanceKitAccountID
	newLink := &fkstore.TransactionLink{
		FinanceKitTransactionID: item.FinanceKitTransactionID,
		TransactionID:           txID,
		AccountID:               s.link.AccountID,
		FinanceKitAccountID:     &fkAccID,
		MerchantCategoryCode:    item.MerchantCategoryCode,
	}
	if err := s.writer.FinanceKit.CreateTransactionLink(ctx, newLink); err != nil {
		return fmt.Errorf("creating transaction link: %w", err)
	}

	s.existingLinks[item.FinanceKitTransactionID] = newLink
	s.inserted++
	return nil
}

func (s *financeKitSyncer) applyDeletions(ctx context.Context, deletedIDs []uuid.UUID) error {
	for _, delID := range deletedIDs {
		existingLink, exists := s.existingLinks[delID]
		if !exists {
			continue
		}
		if err := s.removeLinkedTransaction(ctx, existingLink, delID); err != nil {
			return err
		}
	}
	return nil
}

func (s *financeKitSyncer) removeLinkedTransaction(
	ctx context.Context,
	existingLink *fkstore.TransactionLink,
	fkTxnID uuid.UUID,
) error {
	if existingLink.AccountID != s.link.AccountID {
		return fmt.Errorf("transaction %s belongs to another account", fkTxnID)
	}
	if err := s.removeTransaction(ctx, existingLink.TransactionID, fkTxnID); err != nil {
		return err
	}
	delete(s.existingLinks, fkTxnID)
	s.deleted++
	return nil
}

func (s *financeKitSyncer) removeTransaction(ctx context.Context, txID uuid.UUID, fkTxnID uuid.UUID) error {
	if _, err := s.writer.Transaction.Delete(ctx, txID); err != nil {
		return fmt.Errorf("deleting transaction: %w", err)
	}
	if err := s.writer.FinanceKit.DeleteTransactionLink(ctx, fkTxnID); err != nil {
		return fmt.Errorf("deleting transaction link: %w", err)
	}
	return nil
}

func (s *financeKitSyncer) reconcileOrphans(ctx context.Context, presentIDs []uuid.UUID) error {
	presentSet := make(map[uuid.UUID]struct{}, len(presentIDs))
	for _, id := range presentIDs {
		presentSet[id] = struct{}{}
	}

	if s.link.SyncCutoffDate != nil {
		accountLinks, err := s.writer.FinanceKit.ListTransactionLinksWithDatesByAccountID(ctx, s.link.AccountID)
		if err != nil {
			return fmt.Errorf("listing transaction links for reconcile: %w", err)
		}
		for _, txLink := range accountLinks {
			if _, present := presentSet[txLink.FinanceKitTransactionID]; present {
				continue
			}
			if txLink.TransactionDate.Before(*s.link.SyncCutoffDate) {
				continue
			}
			if err := s.deleteOrphan(ctx, txLink.TransactionID, txLink.FinanceKitTransactionID); err != nil {
				return err
			}
		}
		return nil
	}

	accountLinks, err := s.writer.FinanceKit.ListTransactionLinksByAccountID(ctx, s.link.AccountID)
	if err != nil {
		return fmt.Errorf("listing transaction links for reconcile: %w", err)
	}
	for _, txLink := range accountLinks {
		if _, present := presentSet[txLink.FinanceKitTransactionID]; present {
			continue
		}
		if err := s.deleteOrphan(ctx, txLink.TransactionID, txLink.FinanceKitTransactionID); err != nil {
			return err
		}
	}
	return nil
}

func (s *financeKitSyncer) deleteOrphan(ctx context.Context, txID uuid.UUID, fkTxnID uuid.UUID) error {
	if err := s.removeTransaction(ctx, txID, fkTxnID); err != nil {
		return err
	}
	s.deleted++
	return nil
}

func (s *financeKitSyncer) applyBalanceAndLimit(
	ctx context.Context,
	snapshot *FinanceKitBalanceSnapshot,
	creditLimit *decimal.Decimal,
) error {
	if snapshot == nil && creditLimit == nil {
		return nil
	}

	acc, err := s.writer.Account.FindByIDForUpdate(ctx, s.link.AccountID)
	if err != nil {
		return fmt.Errorf("finding account: %w", err)
	}

	update := &account.AccountUpdate{}

	if creditLimit != nil {
		if acc.Type == account.AccountTypeCash {
			return ErrFinanceKitCreditLimitOnCashAccount
		}
		update.CreditLimit = creditLimit
	}

	var balanceAsOf *time.Time
	if snapshot != nil {
		entry := selectBalanceEntry(acc.Type, snapshot)
		if entry != nil {
			syncRow, err := s.writer.Sync.FindByAccountID(ctx, s.link.AccountID)
			if err != nil {
				return fmt.Errorf("finding sync record: %w", err)
			}
			if syncRow == nil || syncRow.BalanceAsOf == nil || !entry.AsOf.Before(*syncRow.BalanceAsOf) {
				bal := mapBalanceSign(acc.Type, entry)
				asOf := entry.AsOf
				update.Balance = &bal
				balanceAsOf = &asOf
			}
		}
	}

	if update.Balance == nil && update.CreditLimit == nil {
		return nil
	}

	if err := s.writer.Account.Update(ctx, s.link.AccountID, update); err != nil {
		return fmt.Errorf("updating account balance: %w", err)
	}
	if balanceAsOf != nil {
		if err := s.writer.Sync.SetBalanceAsOf(ctx, s.link.AccountID, *balanceAsOf); err != nil {
			return fmt.Errorf("updating sync balance_as_of: %w", err)
		}
	}
	return nil
}

func selectBalanceEntry(accountType account.AccountType, snapshot *FinanceKitBalanceSnapshot) *FinanceKitBalanceEntry {
	if accountType == account.AccountTypeCreditCards {
		return snapshot.Booked
	}
	if snapshot.Booked != nil {
		return snapshot.Booked
	}
	return snapshot.Available
}

func mapBalanceSign(accountType account.AccountType, entry *FinanceKitBalanceEntry) decimal.Decimal {
	if accountType == account.AccountTypeCreditCards {
		// Liability: debit (!is_credit) is positive amount owed; credit is negative.
		if entry.IsCredit {
			return entry.Amount.Neg()
		}
		return entry.Amount
	}
	// Asset: credit is positive; debit (!is_credit) is negative.
	if !entry.IsCredit {
		return entry.Amount.Neg()
	}
	return entry.Amount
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

func (s *financeKitSyncer) commitSyncState(
	ctx context.Context,
	nextToken []byte,
	clearNeedsReconcile bool,
	isTrailingSyncBatch bool,
) (int64, error) {
	clearPendingInitialSync := s.link.PendingInitialSync && isTrailingSyncBatch
	syncVersion, err := s.writer.FinanceKit.AdvanceAccountSyncState(
		ctx,
		s.link.FinanceKitAccountID,
		nextToken,
		clearNeedsReconcile,
		clearPendingInitialSync,
	)
	if err != nil {
		return 0, fmt.Errorf("advancing account sync state: %w", err)
	}
	if !s.link.PendingInitialSync || isTrailingSyncBatch {
		if err := s.writer.Sync.TouchLastSyncedAt(ctx, s.link.AccountID); err != nil {
			return 0, fmt.Errorf("updating last_synced_at: %w", err)
		}
	}
	return syncVersion, nil
}

func normalizeTransactionFields(item FinanceKitTransactionInput) (decimal.Decimal, string) {
	amount := item.Amount
	if !item.IsCredit {
		amount = amount.Neg()
	}
	txName := item.Description
	if item.MerchantName != nil && *item.MerchantName != "" {
		txName = *item.MerchantName
	}
	return amount, txName
}
