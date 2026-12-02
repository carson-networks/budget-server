package actions

import (
	"context"

	"github.com/carson-networks/budget-server/internal/storage"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

// CreateAPIKey inserts a new API key record and populates Created on success.
type CreateAPIKey struct {
	Name    string
	KeyHash []byte
	Created *apikeystore.APIKey

	IAction
}

func (a *CreateAPIKey) Perform(ctx context.Context, writer *storage.Writer) error {
	created, err := writer.APIKeys.Create(ctx, &apikeystore.APIKeyCreate{
		Name:    a.Name,
		KeyHash: a.KeyHash,
	})
	if err != nil {
		return err
	}
	a.Created = created
	return nil
}
