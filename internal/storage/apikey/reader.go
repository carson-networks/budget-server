package apikey

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/stephenafamo/bob"
	"github.com/stephenafamo/bob/dialect/psql/sm"

	"github.com/carson-networks/budget-server/internal/storage/sqlconfig/bobgen"
)

type Reader struct {
	exec bob.Executor
}

func NewReader(exec bob.Executor) *Reader {
	return &Reader{exec: exec}
}

// FindByID returns the APIKey for the given ID, or nil if not found.
func (r *Reader) FindByID(ctx context.Context, id uuid.UUID) (*APIKey, error) {
	row, err := bobgen.FindAPIKey(ctx, r.exec, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return bobAPIKeyToModel(row), nil
}

// FindByHash returns the APIKey for the given SHA-256 hash, or nil if not found.
func (r *Reader) FindByHash(ctx context.Context, keyHash []byte) (*APIKey, error) {
	row, err := bobgen.APIKeys.Query(
		bobgen.SelectWhere.APIKeys.KeyHash.EQ(keyHash),
	).One(ctx, r.exec)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return bobAPIKeyToModel(row), nil
}

func (r *Reader) List(ctx context.Context) ([]*APIKey, error) {
	rows, err := bobgen.APIKeys.Query(
		sm.OrderBy(bobgen.APIKeys.Columns.CreatedAt).Asc(),
	).All(ctx, r.exec)
	if err != nil {
		return nil, err
	}
	return convertAPIKeys(rows), nil
}

func bobAPIKeyToModel(row *bobgen.APIKey) *APIKey {
	var lastUsedAt *time.Time
	if v, ok := row.LastUsedAt.Get(); ok {
		lastUsedAt = &v
	}
	var revokedAt *time.Time
	if v, ok := row.RevokedAt.Get(); ok {
		revokedAt = &v
	}
	return &APIKey{
		ID:         row.ID,
		Name:       row.Name,
		CreatedAt:  row.CreatedAt,
		LastUsedAt: lastUsedAt,
		RevokedAt:  revokedAt,
	}
}

func convertAPIKeys(rows bobgen.APIKeySlice) []*APIKey {
	out := make([]*APIKey, len(rows))
	for i, r := range rows {
		out[i] = bobAPIKeyToModel(r)
	}
	return out
}
