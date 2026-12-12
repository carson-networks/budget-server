package actions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/account"
	fkstore "github.com/carson-networks/budget-server/internal/storage/financekit"
	"github.com/carson-networks/budget-server/internal/storage/transaction"
)

var ErrFinanceKitCreditLimitOnCashAccount = errors.New("credit limit is not supported on cash accounts")

const pendingSettlementDateWindow = 3 * 24 * time.Hour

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
	writer           *storage.Writer
	link             *fkstore.AccountLink
	existingLinks    map[uuid.UUID]*fkstore.TransactionLink
	unclaimedPending []*fkstore.UnclaimedPendingLink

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

	if s.link.SyncCutoffDate != nil && len(txns) > 0 {
		pendingLinks, err := s.writer.FinanceKit.ListUnclaimedPendingTransactionLinks(
			ctx,
			s.link.AccountID,
			s.link.FinanceKitAccountID,
		)
		if err != nil {
			return fmt.Errorf("listing unclaimed pending transaction links: %w", err)
		}
		s.unclaimedPending = pendingLinks
	}
	return nil
}

func (s *financeKitSyncer) applyTransactions(ctx context.Context, txns []FinanceKitTransactionInput) error {
	if s.link.SyncCutoffDate == nil {
		for _, item := range txns {
			if err := s.applyTransactionNoCutoff(ctx, item); err != nil {
				return err
			}
		}
		return nil
	}

	// Process earlier purchases first so older synced charges claim their matching rows before newer same-day charges.
	ordered := slices.Clone(txns)
	slices.SortStableFunc(ordered, func(a, b FinanceKitTransactionInput) int {
		return a.TransactionDate.Compare(b.TransactionDate)
	})

	deferred := make([]FinanceKitTransactionInput, 0)
	for _, item := range ordered {
		existingLink, exists := s.existingLinks[item.FinanceKitTransactionID]
		if item.Rejected {
			if exists {
				if err := s.removeLinkedTransaction(ctx, existingLink, item.FinanceKitTransactionID); err != nil {
					return err
				}
				continue
			}
			if len(s.unclaimedPending) > 0 {
				deferred = append(deferred, item)
			}
			continue
		}

		amount, txName := normalizeTransactionFields(item)
		if exists {
			if existingLink.AccountID != s.link.AccountID {
				return fmt.Errorf("transaction %s belongs to another account", item.FinanceKitTransactionID)
			}
			if err := s.applyTransactionUpdate(ctx, existingLink.TransactionID, item, amount, txName); err != nil {
				return err
			}
			continue
		}

		if !item.Pending && item.TransactionDate.Before(*s.link.SyncCutoffDate) {
			if len(s.unclaimedPending) > 0 {
				deferred = append(deferred, item)
			} else {
				s.unchanged++
			}
			continue
		}

		rekeyed, err := s.tryExactOverlapRekey(ctx, item, amount, txName)
		if err != nil {
			return err
		}
		if !rekeyed {
			deferred = append(deferred, item)
		}
	}

	for _, item := range deferred {
		if err := s.applyDeferredCutoffTransaction(ctx, item); err != nil {
			return err
		}
	}
	return nil
}

func (s *financeKitSyncer) applyTransactionNoCutoff(ctx context.Context, item FinanceKitTransactionInput) error {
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
	return s.insertNew(ctx, item, amount, txName)
}

func (s *financeKitSyncer) applyDeferredCutoffTransaction(ctx context.Context, item FinanceKitTransactionInput) error {
	amount, txName := normalizeTransactionFields(item)
	pendingMatch := s.claimMatchingPendingLink(item, amount, txName)

	if item.Rejected {
		if pendingMatch == nil {
			return nil
		}
		return s.removeLinkedTransaction(ctx, &pendingMatch.TransactionLink, pendingMatch.FinanceKitTransactionID)
	}

	if pendingMatch != nil {
		return s.rekeyTransactionLink(ctx, &pendingMatch.TransactionLink, item, amount, txName)
	}

	if !item.Pending && item.TransactionDate.Before(*s.link.SyncCutoffDate) {
		s.unchanged++
		return nil
	}
	return s.insertNew(ctx, item, amount, txName)
}

func (s *financeKitSyncer) tryExactOverlapRekey(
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

	s.dropUnclaimedPending(rekeyTarget.FinanceKitTransactionID)
	if err := s.rekeyTransactionLink(ctx, rekeyTarget, item, amount, txName); err != nil {
		return false, err
	}
	return true, nil
}

func (s *financeKitSyncer) rekeyTransactionLink(
	ctx context.Context,
	rekeyTarget *fkstore.TransactionLink,
	item FinanceKitTransactionInput,
	amount decimal.Decimal,
	txName string,
) error {
	newLink := s.buildTransactionLink(rekeyTarget.TransactionID, item, amount, txName)
	if err := s.writer.FinanceKit.RekeyTransactionLink(ctx, rekeyTarget.FinanceKitTransactionID, newLink); err != nil {
		return fmt.Errorf("rekeying transaction link: %w", err)
	}

	if err := s.applyRekeyedTransactionUpdate(ctx, rekeyTarget, item, amount, txName); err != nil {
		return err
	}

	delete(s.existingLinks, rekeyTarget.FinanceKitTransactionID)
	s.existingLinks[item.FinanceKitTransactionID] = newLink
	return nil
}

func (s *financeKitSyncer) applyRekeyedTransactionUpdate(
	ctx context.Context,
	rekeyTarget *fkstore.TransactionLink,
	item FinanceKitTransactionInput,
	amount decimal.Decimal,
	txName string,
) error {
	old, err := s.writer.Transaction.FindByID(ctx, rekeyTarget.TransactionID)
	if err != nil {
		return fmt.Errorf("finding transaction for update: %w", err)
	}
	if old == nil {
		return fmt.Errorf("transaction %s not found", rekeyTarget.TransactionID)
	}

	// Preserve manual web UI edits when the underlying Wallet facts and pending state did not change across devices.
	if rekeyTarget.WalletAmount != nil &&
		rekeyTarget.WalletTransactionName != nil &&
		rekeyTarget.WalletTransactionDate != nil &&
		rekeyTarget.WalletAmount.Equal(amount) &&
		*rekeyTarget.WalletTransactionName == txName &&
		rekeyTarget.WalletTransactionDate.Equal(item.TransactionDate) &&
		old.Pending == item.Pending {
		s.unchanged++
		return nil
	}

	if old.Amount.Equal(amount) &&
		old.TransactionName == txName &&
		stringPtrEqual(old.MerchantName, item.MerchantName) &&
		old.TransactionDate.Equal(item.TransactionDate) &&
		old.Pending == item.Pending {
		s.unchanged++
		return nil
	}

	if err := s.writer.Transaction.Update(ctx, rekeyTarget.TransactionID, &transaction.TransactionUpdate{
		Amount:          amount,
		TransactionName: txName,
		MerchantName:    item.MerchantName,
		TransactionDate: item.TransactionDate,
		Pending:         item.Pending,
	}); err != nil {
		return fmt.Errorf("updating transaction: %w", err)
	}
	s.updated++
	return nil
}

func (s *financeKitSyncer) dropUnclaimedPending(fkTxnID uuid.UUID) {
	s.unclaimedPending = slices.DeleteFunc(s.unclaimedPending, func(p *fkstore.UnclaimedPendingLink) bool {
		return p.FinanceKitTransactionID == fkTxnID
	})
}

func (s *financeKitSyncer) claimMatchingPendingLink(
	item FinanceKitTransactionInput,
	amount decimal.Decimal,
	txName string,
) *fkstore.UnclaimedPendingLink {
	bestIdx := -1
	bestExactMerchant := false
	var bestTimeDiff time.Duration
	var bestAmountDiff decimal.Decimal

	for i, candidate := range s.unclaimedPending {
		if candidate.Amount.IsNegative() != amount.IsNegative() {
			continue
		}
		timeDiff := absDuration(item.TransactionDate.Sub(candidate.TransactionDate))
		if timeDiff > pendingSettlementDateWindow {
			continue
		}

		exactMerchant, matched := pendingMerchantAndAmountMatch(candidate, item, amount, txName)
		if !matched {
			continue
		}
		amountDiff := candidate.Amount.Sub(amount).Abs()

		if bestIdx == -1 ||
			(exactMerchant && !bestExactMerchant) ||
			(exactMerchant == bestExactMerchant && timeDiff < bestTimeDiff) ||
			(exactMerchant == bestExactMerchant && timeDiff == bestTimeDiff && amountDiff.LessThan(bestAmountDiff)) {
			bestIdx = i
			bestExactMerchant = exactMerchant
			bestTimeDiff = timeDiff
			bestAmountDiff = amountDiff
		}
	}

	if bestIdx == -1 {
		return nil
	}
	chosen := s.unclaimedPending[bestIdx]
	s.unclaimedPending = slices.Delete(s.unclaimedPending, bestIdx, bestIdx+1)
	return chosen
}

func pendingMerchantAndAmountMatch(
	candidate *fkstore.UnclaimedPendingLink,
	item FinanceKitTransactionInput,
	amount decimal.Decimal,
	txName string,
) (exactMerchant bool, matched bool) {
	candDesc := ""
	if candidate.WalletDescription != nil {
		candDesc = strings.TrimSpace(*candidate.WalletDescription)
	}
	itemDesc := strings.TrimSpace(item.Description)
	candName := strings.TrimSpace(candidate.TransactionName)
	normName := strings.TrimSpace(txName)

	if (candDesc != "" && itemDesc != "" && strings.EqualFold(candDesc, itemDesc)) ||
		(candName != "" && normName != "" && strings.EqualFold(candName, normName)) {
		return true, true
	}

	nameRelated := namesContainEachOther(candName, normName) ||
		namesContainEachOther(candDesc, normName) ||
		namesContainEachOther(candName, itemDesc)
	if !nameRelated {
		return false, false
	}

	if candidate.Amount.Equal(amount) {
		return false, true
	}
	candAbs := candidate.Amount.Abs()
	if candAbs.IsZero() {
		return false, false
	}
	// Allow reasonable authorization-to-settlement tip/hold adjustment when raw description and enriched merchant align.
	diffRatio := candidate.Amount.Sub(amount).Abs().Div(candAbs)
	return false, diffRatio.LessThanOrEqual(decimal.RequireFromString("0.50"))
}

func namesContainEachOther(a, b string) bool {
	la := strings.ToLower(strings.TrimSpace(a))
	lb := strings.ToLower(strings.TrimSpace(b))
	if len(la) < 3 || len(lb) < 3 {
		return false
	}
	return strings.Contains(la, lb) || strings.Contains(lb, la)
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func (s *financeKitSyncer) applyTransactionUpdate(
	ctx context.Context,
	transactionID uuid.UUID,
	item FinanceKitTransactionInput,
	amount decimal.Decimal,
	txName string,
) error {
	linkMeta := s.buildTransactionLink(transactionID, item, amount, txName)
	updated, err := s.updateTransactionIfChanged(
		ctx,
		transactionID,
		linkMeta,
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
	linkMeta *fkstore.TransactionLink,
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

	if err := s.writer.FinanceKit.UpdateTransactionLink(ctx, linkMeta); err != nil {
		return false, fmt.Errorf("updating transaction link: %w", err)
	}

	return true, nil
}

func (s *financeKitSyncer) buildTransactionLink(
	txID uuid.UUID,
	item FinanceKitTransactionInput,
	amount decimal.Decimal,
	txName string,
) *fkstore.TransactionLink {
	var fkAccID *uuid.UUID
	if s.link != nil && s.link.FinanceKitAccountID != uuid.Nil {
		id := s.link.FinanceKitAccountID
		fkAccID = &id
	}
	var accountID uuid.UUID
	if s.link != nil {
		accountID = s.link.AccountID
	}
	desc := item.Description
	txDate := item.TransactionDate
	amt := amount
	name := txName
	return &fkstore.TransactionLink{
		FinanceKitTransactionID: item.FinanceKitTransactionID,
		TransactionID:           txID,
		AccountID:               accountID,
		FinanceKitAccountID:     fkAccID,
		MerchantCategoryCode:    item.MerchantCategoryCode,
		WalletAmount:            &amt,
		WalletTransactionName:   &name,
		WalletDescription:       &desc,
		WalletTransactionDate:   &txDate,
	}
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

	newLink := s.buildTransactionLink(txID, item, amount, txName)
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
			if !txLink.Pending && txLink.TransactionDate.Before(*s.link.SyncCutoffDate) {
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
