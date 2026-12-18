package actions

import (
	"context"

	"github.com/carson-networks/budget-server/internal/storage"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

// SetInstanceSettings replaces one instance namespace's JSON document.
type SetInstanceSettings struct {
	Namespace settingsstore.InstanceNamespace
	Value     []byte

	IAction
}

func (a *SetInstanceSettings) Perform(ctx context.Context, writer *storage.Writer) error {
	return writer.Settings.UpsertInstance(ctx, a.Namespace, a.Value)
}
