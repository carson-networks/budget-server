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
	"github.com/carson-networks/budget-server/internal/sync/executor"
	"github.com/carson-networks/budget-server/internal/sync/planner"
)

var (
	ErrFinanceKitSyncVersionConflict      = errors.New("FinanceKit account sync version conflict")
	ErrFinanceKitCreditLimitOnCashAccount = errors.New("credit limit is not supported on cash accounts")
)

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

// FinanceKitSync idempotently syncs FinanceKit transactions, balance, and credit limit for one linked account.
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
	link, err := a.lockAndAuthorize(ctx, writer)
	if err != nil {
		return err
	}

	balance, err := a.normalizeAccountInputs(ctx, writer, link.AccountID)
	if err != nil {
		return err
	}

	txns, mccByID := normalizeFinanceKitTransactions(a.Transactions)
	existing, unclaimed, err := a.loadTransactions(ctx, writer, link, txns)
	if err != nil {
		return err
	}

	planInput := planner.PlanInput{
		Transactions:   txns,
		DeletedIDs:     uuidsToStrings(a.DeletedTransactionIDs),
		Reconcile:      a.Reconcile,
		PresentIDs:     uuidsToStrings(a.PresentTransactionIDs),
		SyncCutoffDate: link.SyncCutoffDate,
		Balance:        balance,
		CreditLimit:    a.CreditLimit,
		Existing:       existing,
		Unclaimed:      unclaimed,
	}

	linkStore := &financeKitLinkStore{
		writer:              writer,
		accountID:           link.AccountID,
		financeKitAccountID: a.FinanceKitAccountID,
		mccByExternalID:     mccByID,
	}
	plan, err := executor.New(writer, link.AccountID, linkStore).Run(ctx, planInput)
	if err != nil {
		return err
	}

	syncVersion, err := writer.FinanceKit.AdvanceAccountSyncState(ctx, a.FinanceKitAccountID, a.NextTransactionToken, a.Reconcile)
	if err != nil {
		return fmt.Errorf("advancing account sync state: %w", err)
	}

	a.Inserted = int32(plan.Counts.Inserted)
	a.Updated = int32(plan.Counts.Updated)
	a.Deleted = int32(plan.Counts.Deleted)
	a.Unchanged = int32(plan.Counts.Unchanged)
	a.SyncVersion = syncVersion
	return nil
}

func (a *FinanceKitSync) lockAndAuthorize(ctx context.Context, writer *storage.Writer) (*fkstore.AccountLink, error) {
	link, err := writer.FinanceKit.FindAccountLinkForUpdate(ctx, a.FinanceKitAccountID)
	if err != nil {
		return nil, err
	}
	if link == nil {
		return nil, ErrFinanceKitLinkNotFound
	}
	if link.APIKeyID != a.APIKeyID {
		ownerKey, err := writer.APIKeys.FindByID(ctx, link.APIKeyID)
		if err != nil {
			return nil, err
		}
		ownerName := ""
		if ownerKey != nil {
			ownerName = ownerKey.Name
		}
		return nil, &AccountOwnedByAnotherKeyError{OwnerKeyName: ownerName}
	}
	if a.ExpectedSyncVersion != nil && *a.ExpectedSyncVersion != link.SyncVersion {
		return nil, ErrFinanceKitSyncVersionConflict
	}
	return link, nil
}

func (a *FinanceKitSync) normalizeAccountInputs(ctx context.Context, writer *storage.Writer, accountID uuid.UUID) (*planner.Balance, error) {
	if a.BalanceSnapshot == nil && a.CreditLimit == nil {
		return nil, nil
	}
	acc, err := writer.Account.FindByIDForUpdate(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("finding account: %w", err)
	}
	if a.CreditLimit != nil && acc.Type == account.AccountTypeCash {
		return nil, ErrFinanceKitCreditLimitOnCashAccount
	}
	if a.BalanceSnapshot == nil {
		return nil, nil
	}
	return normalizeFinanceKitBalance(acc.Type, a.BalanceSnapshot), nil
}

func (a *FinanceKitSync) loadTransactions(
	ctx context.Context,
	writer *storage.Writer,
	link *fkstore.AccountLink,
	txns []planner.IncomingTransaction,
) (map[string]planner.LinkedTransaction, []planner.LinkedTransaction, error) {
	linksByID := make(map[uuid.UUID]*fkstore.TransactionLink)

	batchIDs := a.collectBatchIDs()
	if len(batchIDs) > 0 {
		found, err := writer.FinanceKit.FindTransactionLinksByIDs(ctx, batchIDs)
		if err != nil {
			return nil, nil, fmt.Errorf("finding existing transaction links: %w", err)
		}
		for id, txLink := range found {
			if txLink.AccountID != link.AccountID {
				return nil, nil, fmt.Errorf("transaction %s belongs to another account", id)
			}
			linksByID[id] = txLink
		}
	}

	if a.Reconcile {
		accountLinks, err := writer.FinanceKit.ListTransactionLinksByAccountID(ctx, link.AccountID)
		if err != nil {
			return nil, nil, fmt.Errorf("listing transaction links for reconcile: %w", err)
		}
		for _, txLink := range accountLinks {
			linksByID[txLink.FinanceKitTransactionID] = txLink
		}
	}

	var unclaimedLinks []*fkstore.TransactionLink
	if link.SyncCutoffDate != nil && hasRekeyCandidates(txns, linksByID, *link.SyncCutoffDate) {
		var err error
		unclaimedLinks, err = writer.FinanceKit.ListUnclaimedTransactionLinks(ctx, link.AccountID, link.FinanceKitAccountID, *link.SyncCutoffDate)
		if err != nil {
			return nil, nil, fmt.Errorf("listing unclaimed transaction links: %w", err)
		}
	}

	// Load full transaction rows for linked incoming items, cutoff-scoped reconcile links, and unclaimed re-key candidates.
	loadAllLinks := a.Reconcile && link.SyncCutoffDate != nil
	needsRow := make(map[uuid.UUID]struct{}, len(a.Transactions))
	for _, item := range a.Transactions {
		if !item.Rejected {
			needsRow[item.FinanceKitTransactionID] = struct{}{}
		}
	}

	txIDSet := make(map[uuid.UUID]struct{}, len(linksByID)+len(unclaimedLinks))
	txIDs := make([]uuid.UUID, 0, len(linksByID)+len(unclaimedLinks))
	addTxID := func(id uuid.UUID) {
		if _, seen := txIDSet[id]; !seen {
			txIDSet[id] = struct{}{}
			txIDs = append(txIDs, id)
		}
	}
	for id, txLink := range linksByID {
		if _, load := needsRow[id]; load || loadAllLinks {
			addTxID(txLink.TransactionID)
		}
	}
	for _, txLink := range unclaimedLinks {
		addTxID(txLink.TransactionID)
	}

	var rowsByID map[uuid.UUID]*transaction.Transaction
	if len(txIDs) > 0 {
		var err error
		rowsByID, err = writer.Transaction.FindByIDs(ctx, txIDs)
		if err != nil {
			return nil, nil, fmt.Errorf("finding transactions for update: %w", err)
		}
	}

	existing := make(map[string]planner.LinkedTransaction, len(linksByID))
	for id, txLink := range linksByID {
		entry := planner.LinkedTransaction{
			Transaction:   planner.Transaction{ExternalID: id.String()},
			TransactionID: txLink.TransactionID,
		}
		if _, load := needsRow[id]; load || loadAllLinks {
			row, ok := rowsByID[txLink.TransactionID]
			if !ok {
				return nil, nil, fmt.Errorf("transaction %s not found", txLink.TransactionID)
			}
			fillLinkedTransaction(&entry, row)
		}
		existing[entry.ExternalID] = entry
	}

	var unclaimed []planner.LinkedTransaction
	if len(unclaimedLinks) > 0 {
		unclaimed = make([]planner.LinkedTransaction, 0, len(unclaimedLinks))
		for _, txLink := range unclaimedLinks {
			row, ok := rowsByID[txLink.TransactionID]
			if !ok {
				return nil, nil, fmt.Errorf("transaction %s not found", txLink.TransactionID)
			}
			entry := planner.LinkedTransaction{
				Transaction:   planner.Transaction{ExternalID: txLink.FinanceKitTransactionID.String()},
				TransactionID: txLink.TransactionID,
			}
			fillLinkedTransaction(&entry, row)
			unclaimed = append(unclaimed, entry)
		}
	}
	return existing, unclaimed, nil
}

func hasRekeyCandidates(txns []planner.IncomingTransaction, linksByID map[uuid.UUID]*fkstore.TransactionLink, cutoff time.Time) bool {
	for _, tx := range txns {
		if tx.Rejected {
			continue
		}
		id, err := uuid.FromString(tx.ExternalID)
		if err != nil {
			continue
		}
		if _, linked := linksByID[id]; linked {
			continue
		}
		if tx.Pending || !tx.Date.Before(cutoff) {
			return true
		}
	}
	return false
}

func fillLinkedTransaction(entry *planner.LinkedTransaction, row *transaction.Transaction) {
	entry.Amount = row.Amount
	entry.Name = row.TransactionName
	entry.MerchantName = row.MerchantName
	entry.Date = row.TransactionDate
	entry.Pending = row.Pending
}

func (a *FinanceKitSync) collectBatchIDs() []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(a.Transactions)+len(a.DeletedTransactionIDs))
	seen := make(map[uuid.UUID]struct{}, len(a.Transactions)+len(a.DeletedTransactionIDs))
	for _, item := range a.Transactions {
		if _, ok := seen[item.FinanceKitTransactionID]; !ok {
			seen[item.FinanceKitTransactionID] = struct{}{}
			ids = append(ids, item.FinanceKitTransactionID)
		}
	}
	for _, delID := range a.DeletedTransactionIDs {
		if _, ok := seen[delID]; !ok {
			seen[delID] = struct{}{}
			ids = append(ids, delID)
		}
	}
	return ids
}

type financeKitLinkStore struct {
	writer              *storage.Writer
	accountID           uuid.UUID
	financeKitAccountID uuid.UUID
	mccByExternalID     map[string]*int32
}

func (s *financeKitLinkStore) CreateLink(ctx context.Context, externalID string, transactionID uuid.UUID) error {
	fkTxnID, err := uuid.FromString(externalID)
	if err != nil {
		return fmt.Errorf("parsing financekit transaction id %q: %w", externalID, err)
	}
	fkAccountID := s.financeKitAccountID
	return s.writer.FinanceKit.CreateTransactionLink(ctx, &fkstore.TransactionLink{
		FinanceKitTransactionID: fkTxnID,
		TransactionID:           transactionID,
		AccountID:               s.accountID,
		FinanceKitAccountID:     &fkAccountID,
		MerchantCategoryCode:    s.mccByExternalID[externalID],
	})
}

func (s *financeKitLinkStore) RekeyLink(ctx context.Context, oldExternalID, newExternalID string) error {
	oldID, err := uuid.FromString(oldExternalID)
	if err != nil {
		return fmt.Errorf("parsing old financekit transaction id %q: %w", oldExternalID, err)
	}
	newID, err := uuid.FromString(newExternalID)
	if err != nil {
		return fmt.Errorf("parsing new financekit transaction id %q: %w", newExternalID, err)
	}
	return s.writer.FinanceKit.RekeyTransactionLink(ctx, oldID, newID, s.financeKitAccountID, s.mccByExternalID[newExternalID])
}

func (s *financeKitLinkStore) TouchLink(ctx context.Context, externalID string) error {
	fkTxnID, err := uuid.FromString(externalID)
	if err != nil {
		return fmt.Errorf("parsing financekit transaction id %q: %w", externalID, err)
	}
	return s.writer.FinanceKit.TouchTransactionLink(ctx, fkTxnID)
}

func (s *financeKitLinkStore) DeleteLink(ctx context.Context, externalID string) error {
	fkTxnID, err := uuid.FromString(externalID)
	if err != nil {
		return fmt.Errorf("parsing financekit transaction id %q: %w", externalID, err)
	}
	return s.writer.FinanceKit.DeleteTransactionLink(ctx, fkTxnID)
}
