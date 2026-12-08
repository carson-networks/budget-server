package actions

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/account"
	fkstore "github.com/carson-networks/budget-server/internal/storage/financekit"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
)

var (
	ErrNotFinanceKitAccount           = errors.New("account is not a FinanceKit account")
	ErrFinanceKitAccountAlreadyLinked = errors.New("FinanceKit account is already linked to another budget account")
	ErrFinanceKitLinkNotFound         = errors.New("FinanceKit account link not found")
)

const takeOverCutoffWindow = 14 * 24 * time.Hour

// AccountOwnedByAnotherKeyError is returned when another active API key owns the target account and take_over is false.
type AccountOwnedByAnotherKeyError struct {
	OwnerKeyName string
}

func (e *AccountOwnedByAnotherKeyError) Error() string {
	if e.OwnerKeyName == "" {
		return "account is synced by another device"
	}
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
		if existingLink.Inactive {
			acc, syncRow, err := lockFinanceKitTargetAccount(ctx, writer, existingLink.AccountID)
			if err != nil {
				return err
			}
			_ = acc
			return a.reactivateExistingLink(ctx, writer, existingLink.AccountID, syncRow)
		}
		if existingLink.APIKeyID == a.APIKeyID {
			a.AccountID = existingLink.AccountID
			return nil
		}
		if err := a.ensureCanClaim(ctx, writer, existingLink.APIKeyID); err != nil {
			return err
		}
		if err := writer.FinanceKit.UpdateAccountLinkOwner(ctx, existingLink.FinanceKitAccountID, a.APIKeyID); err != nil {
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
		PendingInitialSync:  true,
	}); err != nil {
		return err
	}
	a.AccountID = accountID
	return nil
}

func (a *FinanceKitLinkAccount) linkExisting(ctx context.Context, writer *storage.Writer) error {
	acc, syncRow, err := lockFinanceKitTargetAccount(ctx, writer, a.ExistingAccountID)
	if err != nil {
		return err
	}

	existingLink, err := writer.FinanceKit.FindAccountLink(ctx, a.FinanceKitAccountID)
	if err != nil {
		return err
	}
	if existingLink != nil {
		if existingLink.AccountID != a.ExistingAccountID {
			return ErrFinanceKitAccountAlreadyLinked
		}
		if existingLink.Inactive {
			return a.reactivateExistingLink(ctx, writer, a.ExistingAccountID, syncRow)
		}
		if existingLink.APIKeyID == a.APIKeyID {
			a.AccountID = existingLink.AccountID
			return nil
		}
		if err := a.ensureCanClaim(ctx, writer, existingLink.APIKeyID); err != nil {
			return err
		}
		if err := writer.FinanceKit.UpdateAccountLinkOwner(ctx, existingLink.FinanceKitAccountID, a.APIKeyID); err != nil {
			return err
		}
		a.AccountID = a.ExistingAccountID
		return nil
	}

	accountLinks, err := writer.FinanceKit.ListAccountLinksByAccountID(ctx, a.ExistingAccountID)
	if err != nil {
		return err
	}
	hasActiveOwner, err := a.authorizeAndCheckActiveLinks(ctx, writer, accountLinks)
	if err != nil {
		return err
	}
	if hasActiveOwner {
		if err := writer.FinanceKit.DeactivateAccountLinks(ctx, a.ExistingAccountID); err != nil {
			return err
		}
	}

	syncCutoffDate := computeSyncCutoffDate(syncRow)
	if err := writer.FinanceKit.CreateAccountLink(ctx, &fkstore.AccountLink{
		FinanceKitAccountID: a.FinanceKitAccountID,
		AccountID:           a.ExistingAccountID,
		APIKeyID:            a.APIKeyID,
		InstitutionName:     resolveInstitutionName(accountLinks, acc.SubType),
		NeedsReconcile:      len(accountLinks) > 0,
		SyncCutoffDate:      syncCutoffDate,
		PendingInitialSync:  syncCutoffDate == nil,
	}); err != nil {
		return err
	}
	a.AccountID = a.ExistingAccountID
	return nil
}

func (a *FinanceKitLinkAccount) reactivateExistingLink(
	ctx context.Context,
	writer *storage.Writer,
	accountID uuid.UUID,
	syncRow *syncstore.Sync,
) error {
	accountLinks, err := writer.FinanceKit.ListAccountLinksByAccountID(ctx, accountID)
	if err != nil {
		return err
	}
	hasActiveOwner, err := a.authorizeAndCheckActiveLinks(ctx, writer, accountLinks)
	if err != nil {
		return err
	}
	if hasActiveOwner {
		if err := writer.FinanceKit.DeactivateAccountLinks(ctx, accountID); err != nil {
			return err
		}
	}

	syncCutoffDate := computeSyncCutoffDate(syncRow)
	if err := writer.FinanceKit.ReactivateAccountLink(
		ctx,
		a.FinanceKitAccountID,
		a.APIKeyID,
		syncCutoffDate,
		true,
	); err != nil {
		return err
	}
	a.AccountID = accountID
	return nil
}

func lockFinanceKitTargetAccount(
	ctx context.Context,
	writer *storage.Writer,
	accountID uuid.UUID,
) (*account.Account, *syncstore.Sync, error) {
	acc, err := writer.Account.FindByIDForUpdate(ctx, accountID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrAccountNotFound
		}
		return nil, nil, err
	}
	if acc == nil {
		return nil, nil, ErrAccountNotFound
	}

	syncRow, err := writer.Sync.FindByAccountID(ctx, accountID)
	if err != nil {
		return nil, nil, err
	}
	if syncRow == nil || syncRow.SyncType != syncstore.SyncType_FinanceKit {
		return nil, nil, ErrNotFinanceKitAccount
	}
	return acc, syncRow, nil
}

func (a *FinanceKitLinkAccount) authorizeAndCheckActiveLinks(
	ctx context.Context,
	writer *storage.Writer,
	accountLinks []*fkstore.AccountLink,
) (bool, error) {
	hasActiveOwner := false
	for _, link := range accountLinks {
		if link.Inactive {
			continue
		}
		hasActiveOwner = true
		if link.APIKeyID != a.APIKeyID {
			if err := a.ensureCanClaim(ctx, writer, link.APIKeyID); err != nil {
				return false, err
			}
		}
	}
	return hasActiveOwner, nil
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

func computeSyncCutoffDate(syncRow *syncstore.Sync) *time.Time {
	if syncRow == nil || syncRow.LastSyncedAt == nil {
		return nil
	}
	cutoff := syncRow.LastSyncedAt.Add(-takeOverCutoffWindow)
	return &cutoff
}

func resolveInstitutionName(accountLinks []*fkstore.AccountLink, subType string) string {
	for _, link := range accountLinks {
		if !link.Inactive && link.InstitutionName != "" {
			return link.InstitutionName
		}
	}
	for _, link := range accountLinks {
		if link.InstitutionName != "" {
			return link.InstitutionName
		}
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(subType)), "apple_") {
		return "Apple"
	}
	return ""
}
