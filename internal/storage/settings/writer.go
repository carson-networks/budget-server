package settings

import (
	"context"
	"encoding/json"

	"github.com/aarondl/opt/omit"
	"github.com/gofrs/uuid/v5"
	"github.com/stephenafamo/bob"
	"github.com/stephenafamo/bob/dialect/psql/im"
	"github.com/stephenafamo/bob/types"

	"github.com/carson-networks/budget-server/internal/storage/sqlconfig/bobgen"
)

type Writer struct {
	tx bob.Tx
	Reader
}

func NewWriter(tx bob.Tx) *Writer {
	return &Writer{
		tx:     tx,
		Reader: Reader{exec: tx},
	}
}

// UpsertInstance inserts or replaces the namespace's document; updated_at is set by the database default.
func (w *Writer) UpsertInstance(ctx context.Context, namespace Namespace, value []byte) error {
	_, err := bobgen.InstanceSettings.Insert(
		&bobgen.InstanceSettingSetter{
			Namespace: omit.From(string(namespace)),
			Value:     omit.From(types.NewJSON(json.RawMessage(value))),
		},
		im.OnConflict("namespace").DoUpdate(im.SetExcluded("value", "updated_at")),
	).Exec(ctx, w.tx)
	return err
}

// UpsertUser inserts or replaces the user's document for the namespace; updated_at is set by the database default.
func (w *Writer) UpsertUser(ctx context.Context, userID uuid.UUID, namespace Namespace, value []byte) error {
	_, err := bobgen.UserSettings.Insert(
		&bobgen.UserSettingSetter{
			UserID:    omit.From(userID),
			Namespace: omit.From(string(namespace)),
			Value:     omit.From(types.NewJSON(json.RawMessage(value))),
		},
		im.OnConflict("user_id", "namespace").DoUpdate(im.SetExcluded("value", "updated_at")),
	).Exec(ctx, w.tx)
	return err
}
