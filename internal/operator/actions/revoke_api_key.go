package actions

import (
	"context"
	"errors"
	"time"

	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/storage"
)

var (
	ErrAPIKeyNotFound       = errors.New("API key not found")
	ErrAPIKeyAlreadyRevoked = errors.New("API key is already revoked")
)

// RevokeAPIKey marks an active API key as revoked at RevokedAt.
type RevokeAPIKey struct {
	ID        uuid.UUID
	RevokedAt time.Time

	IAction
}

func (a *RevokeAPIKey) Perform(ctx context.Context, writer *storage.Writer) error {
	existing, err := writer.APIKeys.FindByID(ctx, a.ID)
	if err != nil {
		return err
	}
	if existing == nil {
		return ErrAPIKeyNotFound
	}
	if existing.RevokedAt != nil {
		return ErrAPIKeyAlreadyRevoked
	}
	return writer.APIKeys.Revoke(ctx, a.ID, a.RevokedAt)
}
