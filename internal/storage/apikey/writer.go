package apikey

import (
	"context"
	"time"

	"github.com/aarondl/opt/omit"
	"github.com/aarondl/opt/omitnull"
	"github.com/gofrs/uuid/v5"
	"github.com/stephenafamo/bob"
	"github.com/stephenafamo/bob/dialect/psql"
	"github.com/stephenafamo/bob/dialect/psql/um"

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

func (w *Writer) Create(ctx context.Context, create *APIKeyCreate) (*APIKey, error) {
	id, err := uuid.NewV4()
	if err != nil {
		return nil, err
	}
	setter := &bobgen.APIKeySetter{
		ID:      omit.From(id),
		Name:    omit.From(create.Name),
		KeyHash: omit.From(create.KeyHash),
	}
	row, err := bobgen.APIKeys.Insert(setter).One(ctx, w.tx)
	if err != nil {
		return nil, err
	}
	return bobAPIKeyToModel(row), nil
}

func (w *Writer) Revoke(ctx context.Context, id uuid.UUID, revokedAt time.Time) error {
	setter := bobgen.APIKeySetter{
		RevokedAt: omitnull.From(revokedAt),
	}
	_, err := bobgen.APIKeys.Update(
		setter.UpdateMod(),
		um.Where(bobgen.APIKeys.Columns.ID.EQ(psql.Arg(id))),
		um.Where(bobgen.APIKeys.Columns.RevokedAt.IsNull()),
	).Exec(ctx, w.tx)
	return err
}

// TouchLastUsed updates last_used_at when it is unset or older than minInterval before usedAt.
func (w *Writer) TouchLastUsed(ctx context.Context, id uuid.UUID, usedAt time.Time, minInterval time.Duration) error {
	setter := bobgen.APIKeySetter{
		LastUsedAt: omitnull.From(usedAt),
	}
	cutoff := usedAt.Add(-minInterval)
	_, err := bobgen.APIKeys.Update(
		setter.UpdateMod(),
		um.Where(bobgen.APIKeys.Columns.ID.EQ(psql.Arg(id))),
		um.Where(psql.Group(
			bobgen.APIKeys.Columns.LastUsedAt.IsNull().Or(
				bobgen.APIKeys.Columns.LastUsedAt.LTE(psql.Arg(cutoff)),
			),
		)),
	).Exec(ctx, w.tx)
	return err
}
