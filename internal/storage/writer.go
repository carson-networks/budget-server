package storage

import (
	"context"
	"time"

	"github.com/carson-networks/budget-server/internal/storage/account"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
	"github.com/carson-networks/budget-server/internal/storage/budget"
	"github.com/carson-networks/budget-server/internal/storage/category"
	fkstore "github.com/carson-networks/budget-server/internal/storage/financekit"
	plaidstore "github.com/carson-networks/budget-server/internal/storage/plaid"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	"github.com/carson-networks/budget-server/internal/storage/transaction"
	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
	"github.com/stephenafamo/bob"
)

// IAccountWriter defines the account write operations used by actions.
type IAccountWriter interface {
	FindByIDForUpdate(ctx context.Context, id uuid.UUID) (*account.Account, error)
	Create(ctx context.Context, name string, accountType account.AccountType, accountSubType string, startingBalance decimal.Decimal) (uuid.UUID, error)
	UpdateBalance(ctx context.Context, id uuid.UUID, balance decimal.Decimal) error
	AdjustBalance(ctx context.Context, id uuid.UUID, delta decimal.Decimal) error
	Update(ctx context.Context, id uuid.UUID, update *account.AccountUpdate) error
	Delete(ctx context.Context, id uuid.UUID) error
}

// ITransactionWriter defines the transaction write operations used by actions.
type ITransactionWriter interface {
	FindByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]*transaction.Transaction, error)
	FindByIDForUpdate(ctx context.Context, id uuid.UUID) (*transaction.Transaction, error)
	Insert(ctx context.Context, create *transaction.TransactionCreate) (uuid.UUID, error)
	Update(ctx context.Context, id uuid.UUID, update *transaction.TransactionUpdate) error
	Patch(ctx context.Context, id uuid.UUID, patch *transaction.TransactionPatch) error
	Delete(ctx context.Context, id uuid.UUID) (*transaction.Transaction, error)
}

// ICategoryWriter defines the category write operations used by actions.
type ICategoryWriter interface {
	GetByID(ctx context.Context, id uuid.UUID) (*category.Category, error)
	Create(ctx context.Context, create *category.CategoryCreate) error
	Update(ctx context.Context, id uuid.UUID, update *category.CategoryUpdate) error
}

// IBudgetWriter defines the budget write operations used by actions.
type IBudgetWriter interface {
	Set(ctx context.Context, set *budget.BudgetSet) error
}

// ISyncWriter defines the sync write operations used by actions.
type ISyncWriter interface {
	FindByAccountID(ctx context.Context, accountID uuid.UUID) (*syncstore.Sync, error)
	Create(ctx context.Context, accountID uuid.UUID, syncType syncstore.SyncType) error
	TouchLastSyncedAt(ctx context.Context, accountID uuid.UUID) error
	SetBalanceAsOf(ctx context.Context, accountID uuid.UUID, asOf time.Time) error
	Delete(ctx context.Context, accountID uuid.UUID) error
}

// IFinanceKitWriter defines the FinanceKit write operations used by actions.
type IFinanceKitWriter interface {
	FindAccountLink(ctx context.Context, financeKitAccountID uuid.UUID) (*fkstore.AccountLink, error)
	FindAccountLinkForUpdate(ctx context.Context, financeKitAccountID uuid.UUID) (*fkstore.AccountLink, error)
	ListAccountLinksByAccountID(ctx context.Context, accountID uuid.UUID) ([]*fkstore.AccountLink, error)
	CreateAccountLink(ctx context.Context, link *fkstore.AccountLink) error
	ReassignAccountOwner(ctx context.Context, accountID uuid.UUID, newAPIKeyID uuid.UUID) error
	ResetAccountSyncState(ctx context.Context, financeKitAccountID uuid.UUID) (int64, error)
	AdvanceAccountSyncState(ctx context.Context, financeKitAccountID uuid.UUID, nextToken []byte, clearNeedsReconcile bool) (int64, error)
	DeleteAccountLink(ctx context.Context, financeKitAccountID uuid.UUID) error
	FindTransactionLinksByIDs(ctx context.Context, financeKitTxnIDs []uuid.UUID) (map[uuid.UUID]*fkstore.TransactionLink, error)
	ListTransactionLinksByAccountID(ctx context.Context, accountID uuid.UUID) ([]*fkstore.TransactionLink, error)
	ListUnclaimedTransactionLinks(ctx context.Context, accountID, ownerFinanceKitAccountID uuid.UUID, cutoff time.Time) ([]*fkstore.TransactionLink, error)
	CreateTransactionLink(ctx context.Context, link *fkstore.TransactionLink) error
	RekeyTransactionLink(ctx context.Context, oldFinanceKitTxnID, newFinanceKitTxnID, financeKitAccountID uuid.UUID, mcc *int32) error
	TouchTransactionLink(ctx context.Context, financeKitTxnID uuid.UUID) error
	DeleteTransactionLink(ctx context.Context, financeKitTxnID uuid.UUID) error
}

// IPlaidWriter defines the plaid write operations used by actions.
type IPlaidWriter interface {
	CreateItem(ctx context.Context, create *plaidstore.PlaidItemCreate) (uuid.UUID, error)
	UpdateCursor(ctx context.Context, itemID uuid.UUID, cursor string) error
	CreateAccountLink(ctx context.Context, link *plaidstore.AccountLink) error
	CreateTransactionLink(ctx context.Context, link *plaidstore.TransactionLink) error
	DeleteTransactionLink(ctx context.Context, plaidTxnID string) error
	FindTransactionLinksByIDs(ctx context.Context, plaidTxnIDs []string) (map[string]*plaidstore.TransactionLink, error)
	ListAccountLinksByItemID(ctx context.Context, itemID uuid.UUID) ([]*plaidstore.AccountLink, error)
}

// IAPIKeyWriter defines the API key write operations.
type IAPIKeyWriter interface {
	FindByID(ctx context.Context, id uuid.UUID) (*apikeystore.APIKey, error)
	FindByHash(ctx context.Context, keyHash []byte) (*apikeystore.APIKey, error)
	List(ctx context.Context) ([]*apikeystore.APIKey, error)
	Create(ctx context.Context, create *apikeystore.APIKeyCreate) (*apikeystore.APIKey, error)
	Revoke(ctx context.Context, id uuid.UUID, revokedAt time.Time) error
	TouchLastUsed(ctx context.Context, id uuid.UUID, usedAt time.Time, minInterval time.Duration) error
}

// ISettingsWriter defines the settings read and write operations used by actions.
type ISettingsWriter interface {
	GetInstance(ctx context.Context, namespace settingsstore.InstanceNamespace) (*settingsstore.InstanceSetting, error)
	GetUser(ctx context.Context, userID uuid.UUID, namespace settingsstore.UserNamespace) (*settingsstore.UserSetting, error)
	UpsertInstance(ctx context.Context, namespace settingsstore.InstanceNamespace, value []byte) error
	UpsertUser(ctx context.Context, userID uuid.UUID, namespace settingsstore.UserNamespace, value []byte) error
}

// txRunner is the minimal interface for transaction commit/rollback.
// bob.Tx satisfies this interface. Used to allow mocking in tests.
type txRunner interface {
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
}

type Writer struct {
	tx          txRunner
	Account     IAccountWriter
	Transaction ITransactionWriter
	Category    ICategoryWriter
	Budget      IBudgetWriter
	Plaid       IPlaidWriter
	FinanceKit  IFinanceKitWriter
	Sync        ISyncWriter
	APIKeys     IAPIKeyWriter
	Settings    ISettingsWriter
}

func NewWriter(tx bob.Tx) Writer {
	return Writer{
		tx:          tx,
		Account:     account.NewWriter(tx),
		Transaction: transaction.NewWriter(tx),
		Category:    category.NewWriter(tx),
		Budget:      budget.NewWriter(tx),
		Plaid:       plaidstore.NewWriter(tx),
		FinanceKit:  fkstore.NewWriter(tx),
		Sync:        syncstore.NewWriter(tx),
		APIKeys:     apikeystore.NewWriter(tx),
		Settings:    settingsstore.NewWriter(tx),
	}
}

func NewWriterForTest() *Writer {
	mockAccount := &MockIAccountWriter{}
	mockTxn := &MockITransactionWriter{}
	mockCat := &MockICategoryWriter{}
	mockBudget := &MockIBudgetWriter{}
	mockPlaid := &MockIPlaidWriter{}
	mockFinanceKit := &MockIFinanceKitWriter{}
	mockSync := &MockISyncWriter{}
	mockAPIKeys := &MockIAPIKeyWriter{}
	mockSettings := &MockISettingsWriter{}
	return &Writer{
		Account:     mockAccount,
		Transaction: mockTxn,
		Category:    mockCat,
		Budget:      mockBudget,
		Plaid:       mockPlaid,
		FinanceKit:  mockFinanceKit,
		Sync:        mockSync,
		APIKeys:     mockAPIKeys,
		Settings:    mockSettings,
	}
}

// NewWriterForTestWithTx returns a test Writer with the given tx (e.g. for operator tests that assert Commit/Rollback).
func NewWriterForTestWithTx(tx txRunner) *Writer {
	w := NewWriterForTest()
	w.tx = tx
	return w
}

func (w *Writer) Commit() error {
	return w.tx.Commit(context.Background())
}

func (w *Writer) Rollback() error {
	return w.tx.Rollback(context.Background())
}
