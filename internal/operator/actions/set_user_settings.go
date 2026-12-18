package actions

import (
	"context"

	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/storage"
)

// SetUserSettings replaces one user's JSON document for a namespace.
type SetUserSettings struct {
	UserID    uuid.UUID
	Namespace string
	Value     []byte

	IAction
}

func (a *SetUserSettings) Perform(ctx context.Context, writer *storage.Writer) error {
	return writer.Settings.UpsertUser(ctx, a.UserID, a.Namespace, a.Value)
}
