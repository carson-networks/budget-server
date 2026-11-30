package actions

import (
	"context"

	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/storage"
)

// FinanceKitUnlinkAccount removes the caller's FinanceKit link row without deleting the budget account.
type FinanceKitUnlinkAccount struct {
	FinanceKitAccountID uuid.UUID
	APIKeyID            uuid.UUID

	IAction
}

func (a *FinanceKitUnlinkAccount) Perform(ctx context.Context, writer *storage.Writer) error {
	link, err := writer.FinanceKit.FindAccountLink(ctx, a.FinanceKitAccountID)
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
	return writer.FinanceKit.DeleteAccountLink(ctx, a.FinanceKitAccountID)
}
