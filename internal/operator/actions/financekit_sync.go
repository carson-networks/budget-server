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

	existing, err := a.loadExisting(ctx, writer, link.AccountID)
	if err != nil {
		return err
	}

	txns, mccByID := normalizeFinanceKitTransactions(a.Transactions)
	planInput := planner.PlanInput{
		Transactions: txns,
		DeletedIDs:   uuidsToStrings(a.DeletedTransactionIDs),
		Reconcile:    a.Reconcile,
		PresentIDs:   uuidsToStrings(a.PresentTransactionIDs),
		Balance:      balance,
		CreditLimit:  a.CreditLimit,
		Existing:     existing,
	}

	linkStore := &financeKitLinkStore{
		writer:          writer,
		accountID:       link.AccountID,
		mccByExternalID: mccByID,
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

func (a *FinanceKitSync) loadExisting(ctx context.Context, writer *storage.Writer, accountID uuid.UUID) (map[string]planner.LinkedTransaction, error) {
	linksByID := make(map[uuid.UUID]*fkstore.TransactionLink)

	batchIDs := a.collectBatchIDs()
	if len(batchIDs) > 0 {
		found, err := writer.FinanceKit.FindTransactionLinksByIDs(ctx, batchIDs)
		if err != nil {
			return nil, fmt.Errorf("finding existing transaction links: %w", err)
		}
		for id, txLink := range found {
			if txLink.AccountID != accountID {
				return nil, fmt.Errorf("transaction %s belongs to another account", id)
			}
			linksByID[id] = txLink
		}
	}

	if a.Reconcile {
		accountLinks, err := writer.FinanceKit.ListTransactionLinksByAccountID(ctx, accountID)
		if err != nil {
			return nil, fmt.Errorf("listing transaction links for reconcile: %w", err)
		}
		for _, txLink := range accountLinks {
			linksByID[txLink.FinanceKitTransactionID] = txLink
		}
	}

	// Only load full transaction rows for linked non-rejected incoming items that need field diffing.
	needsRow := make(map[uuid.UUID]struct{}, len(a.Transactions))
	for _, item := range a.Transactions {
		if !item.Rejected {
			needsRow[item.FinanceKitTransactionID] = struct{}{}
		}
	}

	txIDs := make([]uuid.UUID, 0, len(linksByID))
	for id, txLink := range linksByID {
		if _, load := needsRow[id]; load {
			txIDs = append(txIDs, txLink.TransactionID)
		}
	}
	var rowsByID map[uuid.UUID]*transaction.Transaction
	if len(txIDs) > 0 {
		var err error
		rowsByID, err = writer.Transaction.FindByIDs(ctx, txIDs)
		if err != nil {
			return nil, fmt.Errorf("finding transactions for update: %w", err)
		}
	}

	existing := make(map[string]planner.LinkedTransaction, len(linksByID))
	for id, txLink := range linksByID {
		extID := id.String()
		entry := planner.LinkedTransaction{
			ExternalID:    extID,
			TransactionID: txLink.TransactionID,
		}
		if _, load := needsRow[id]; load {
			row, ok := rowsByID[txLink.TransactionID]
			if !ok {
				return nil, fmt.Errorf("transaction %s not found", txLink.TransactionID)
			}
			entry.Amount = row.Amount
			entry.Name = row.TransactionName
			entry.MerchantName = row.MerchantName
			entry.Date = row.TransactionDate
			entry.Pending = row.Pending
		}
		existing[extID] = entry
	}
	return existing, nil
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
	writer          *storage.Writer
	accountID       uuid.UUID
	mccByExternalID map[string]*int32
}

func (s *financeKitLinkStore) CreateLink(ctx context.Context, externalID string, transactionID uuid.UUID) error {
	fkTxnID, err := uuid.FromString(externalID)
	if err != nil {
		return fmt.Errorf("parsing financekit transaction id %q: %w", externalID, err)
	}
	return s.writer.FinanceKit.CreateTransactionLink(ctx, &fkstore.TransactionLink{
		FinanceKitTransactionID: fkTxnID,
		TransactionID:           transactionID,
		AccountID:               s.accountID,
		MerchantCategoryCode:    s.mccByExternalID[externalID],
	})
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
