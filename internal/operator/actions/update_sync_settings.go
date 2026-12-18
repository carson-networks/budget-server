package actions

import (
	"context"

	"github.com/carson-networks/budget-server/internal/storage"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

// UpdateSyncSettings replaces the instance sync settings.
type UpdateSyncSettings struct {
	IAction
	Settings settingsstore.SyncSettings
}

func (a *UpdateSyncSettings) Perform(ctx context.Context, writer *storage.Writer) error {
	return writer.InstanceSettings.UpdateSync(ctx, a.Settings)
}
