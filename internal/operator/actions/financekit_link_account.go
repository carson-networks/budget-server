package actions

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/account"
	fkstore "github.com/carson-networks/budget-server/internal/storage/financekit"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
)

const takeOverOverlapWindow = 14 * 24 * time.Hour

var (
	ErrNotFinanceKitAccount           = errors.New("account is not a FinanceKit account")
	ErrFinanceKitAccountAlreadyLinked = errors.New("FinanceKit account is already linked to another budget account")
	ErrFinanceKitLinkNotFound         = errors.New("FinanceKit account link not found")
)

// AccountOwnedByAnotherKeyError is returned when another active API key owns the target account and take_over is false.
type AccountOwnedByAnotherKeyError struct {
	OwnerKeyName string
}

func (e *AccountOwnedByAnotherKeyError) Error() string {
	return fmt.Sprintf("account is synced by %s", e.OwnerKeyName)
}

type FinanceKitNewAccount struct {
	Name            string
	Type            account.AccountType
	SubType         string
	InstitutionName string
}

// FinanceKitLinkAccount creates a FinanceKit budget account or attaches/takes over an existing FinanceKit account.
type FinanceKitLinkAccount struct {
	FinanceKitAccountID uuid.UUID
	APIKeyID            uuid.UUID
	NewAccount          *FinanceKitNewAccount
	ExistingAccountID   uuid.UUID
	TakeOver            bool

	AccountID uuid.UUID
	IAction
}

func (a *FinanceKitLinkAccount) Perform(ctx context.Context, writer *storage.Writer) error {
	if a.ExistingAccountID != uuid.Nil {
		return a.linkExisting(ctx, writer)
	}
	return a.linkNew(ctx, writer)
}

func (a *FinanceKitLinkAccount) linkNew(ctx context.Context, writer *storage.Writer) error {
	existingLink, err := writer.FinanceKit.FindAccountLink(ctx, a.FinanceKitAccountID)
	if err != nil {
		return err
	}
	if existingLink != nil {
		if existingLink.APIKeyID == a.APIKeyID {
			a.AccountID = existingLink.AccountID
			return nil
		}
		if err := a.ensureCanClaim(ctx, writer, existingLink.APIKeyID); err != nil {
			return err
		}
		if err := writer.FinanceKit.ReassignAccountOwner(ctx, existingLink.AccountID, a.APIKeyID); err != nil {
			return err
		}
		a.AccountID = existingLink.AccountID
		return nil
	}

	accountID, err := writer.Account.Create(ctx, a.NewAccount.Name, a.NewAccount.Type, a.NewAccount.SubType, decimal.Zero)
	if err != nil {
		return err
	}
	if err := writer.Sync.Create(ctx, accountID, syncstore.SyncType_FinanceKit); err != nil {
		return err
	}
	if err := writer.FinanceKit.CreateAccountLink(ctx, &fkstore.AccountLink{
		FinanceKitAccountID: a.FinanceKitAccountID,
		AccountID:           accountID,
		APIKeyID:            a.APIKeyID,
		InstitutionName:     a.NewAccount.InstitutionName,
	}); err != nil {
		return err
	}
	a.AccountID = accountID
	return nil
}

func (a *FinanceKitLinkAccount) linkExisting(ctx context.Context, writer *storage.Writer) error {
	acc, err := writer.Account.FindByIDForUpdate(ctx, a.ExistingAccountID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAccountNotFound
		}
		return err
	}
	if acc == nil {
		return ErrAccountNotFound
	}

	syncRow, err := writer.Sync.FindByAccountID(ctx, a.ExistingAccountID)
	if err != nil {
		return err
	}
	if syncRow == nil || syncRow.SyncType != syncstore.SyncType_FinanceKit {
		return ErrNotFinanceKitAccount
	}

	existingLink, err := writer.FinanceKit.FindAccountLink(ctx, a.FinanceKitAccountID)
	if err != nil {
		return err
	}
	if existingLink != nil {
		if existingLink.AccountID != a.ExistingAccountID {
			return ErrFinanceKitAccountAlreadyLinked
		}
		if existingLink.APIKeyID == a.APIKeyID {
			a.AccountID = existingLink.AccountID
			return nil
		}
		if err := a.ensureCanClaim(ctx, writer, existingLink.APIKeyID); err != nil {
			return err
		}
		if err := writer.FinanceKit.ReassignAccountOwner(ctx, a.ExistingAccountID, a.APIKeyID); err != nil {
			return err
		}
		a.AccountID = a.ExistingAccountID
		return nil
	}

	accountLinks, err := writer.FinanceKit.ListAccountLinksByAccountID(ctx, a.ExistingAccountID)
	if err != nil {
		return err
	}
	institutionName := ""
	if len(accountLinks) > 0 {
		institutionName = accountLinks[0].InstitutionName
	}
	for _, link := range accountLinks {
		if link.APIKeyID != a.APIKeyID {
			if err := a.ensureCanClaim(ctx, writer, link.APIKeyID); err != nil {
				return err
			}
		}
	}
	if len(accountLinks) > 0 {
		if err := writer.FinanceKit.ReassignAccountOwner(ctx, a.ExistingAccountID, a.APIKeyID); err != nil {
			return err
		}
	}
	var syncCutoffDate *time.Time
	if syncRow.LastSyncedAt != nil {
		cutoff := syncRow.LastSyncedAt.Add(-takeOverOverlapWindow)
		syncCutoffDate = &cutoff
	}
	if err := writer.FinanceKit.CreateAccountLink(ctx, &fkstore.AccountLink{
		FinanceKitAccountID: a.FinanceKitAccountID,
		AccountID:           a.ExistingAccountID,
		APIKeyID:            a.APIKeyID,
		InstitutionName:     institutionName,
		SyncCutoffDate:      syncCutoffDate,
	}); err != nil {
		return err
	}
	a.AccountID = a.ExistingAccountID
	return nil
}

func (a *FinanceKitLinkAccount) ensureCanClaim(ctx context.Context, writer *storage.Writer, ownerKeyID uuid.UUID) error {
	ownerKey, err := writer.APIKeys.FindByID(ctx, ownerKeyID)
	if err != nil {
		return err
	}
	if ownerKey != nil && ownerKey.RevokedAt == nil && !a.TakeOver {
		return &AccountOwnedByAnotherKeyError{OwnerKeyName: ownerKey.Name}
	}
	return nil
}
