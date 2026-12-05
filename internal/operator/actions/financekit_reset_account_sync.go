package actions

import (
	"context"

	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/storage"
)

// FinanceKitResetAccountSync clears the caller's transaction token, marks the link for reconciliation, and bumps sync_version.
type FinanceKitResetAccountSync struct {
	FinanceKitAccountID uuid.UUID
	APIKeyID            uuid.UUID
	SyncVersion         int64

	IAction
}

func (a *FinanceKitResetAccountSync) Perform(ctx context.Context, writer *storage.Writer) error {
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
	syncVersion, err := writer.FinanceKit.ResetAccountSyncState(ctx, a.FinanceKitAccountID)
	if err != nil {
		return err
	}
	a.SyncVersion = syncVersion
	return nil
}
