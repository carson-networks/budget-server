package actions

import (
	"context"

	"github.com/carson-networks/budget-server/internal/storage"
)

// SetInstanceSettings replaces one instance namespace's JSON document.
type SetInstanceSettings struct {
	Namespace string
	Value     []byte

	IAction
}

func (a *SetInstanceSettings) Perform(ctx context.Context, writer *storage.Writer) error {
	return writer.Settings.UpsertInstance(ctx, a.Namespace, a.Value)
}
