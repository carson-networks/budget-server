package actions

import (
	"context"

	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/storage"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

// SetUserSettings replaces one user's JSON document for a namespace.
type SetUserSettings struct {
	UserID    uuid.UUID
	Namespace settingsstore.UserNamespace
	Value     []byte

	IAction
}

func (a *SetUserSettings) Perform(ctx context.Context, writer *storage.Writer) error {
	return writer.Settings.UpsertUser(ctx, a.UserID, a.Namespace, a.Value)
}
