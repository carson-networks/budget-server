package settings

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aarondl/opt/omit"
	"github.com/stephenafamo/bob"
	"github.com/stephenafamo/bob/dialect/psql/im"
	"github.com/stephenafamo/bob/types"

	"github.com/carson-networks/budget-server/internal/storage/sqlconfig/bobgen"
)

type InstanceWriter struct {
	tx bob.Tx
	InstanceReader
}

func NewInstanceWriter(tx bob.Tx) *InstanceWriter {
	return &InstanceWriter{
		tx:             tx,
		InstanceReader: InstanceReader{exec: tx},
	}
}

// UpdateSync inserts or replaces the sync settings document; updated_at is set by the database default.
func (w *InstanceWriter) UpdateSync(ctx context.Context, cfg SyncSettings) error {
	return upsertInstance(ctx, w.tx, instanceNamespaceSync, cfg)
}

func upsertInstance(ctx context.Context, tx bob.Tx, namespace string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode instance setting %q: %w", namespace, err)
	}
	_, err = bobgen.InstanceSettings.Insert(
		&bobgen.InstanceSettingSetter{
			Namespace: omit.From(namespace),
			Value:     omit.From(types.NewJSON(json.RawMessage(raw))),
		},
		im.OnConflict("namespace").DoUpdate(im.SetExcluded("value", "updated_at")),
	).Exec(ctx, tx)
	return err
}
