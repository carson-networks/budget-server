package sync

import (
	"context"
	"database/sql"
	"errors"

	"github.com/carson-networks/budget-server/internal/storage/sqlconfig/bobgen"
	"github.com/gofrs/uuid/v5"
	"github.com/stephenafamo/bob"
)

// ISyncReader defines the sync read operations used by the orchestrator and handlers.
type ISyncReader interface {
	FindByAccountID(ctx context.Context, accountID uuid.UUID) (*Sync, error)
	ListAll(ctx context.Context) ([]*Sync, error)
	ListByAccountIDs(ctx context.Context, accountIDs []uuid.UUID) ([]*Sync, error)
	ListByType(ctx context.Context, syncType SyncType) ([]*Sync, error)
}

type Reader struct {
	exec bob.Executor
}

func NewReader(exec bob.Executor) *Reader {
	return &Reader{exec: exec}
}

// FindByAccountID returns the sync record for accountID, or nil if not found.
func (r *Reader) FindByAccountID(ctx context.Context, accountID uuid.UUID) (*Sync, error) {
	row, err := bobgen.FindSync(ctx, r.exec, accountID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return bobSyncToSync(row), nil
}

// ListAll returns all sync records.
func (r *Reader) ListAll(ctx context.Context) ([]*Sync, error) {
	rows, err := bobgen.Syncs.Query().All(ctx, r.exec)
	if err != nil {
		return nil, err
	}
	return convertSyncs(rows), nil
}

// ListByAccountIDs returns sync records for the given account IDs.
func (r *Reader) ListByAccountIDs(ctx context.Context, accountIDs []uuid.UUID) ([]*Sync, error) {
	if len(accountIDs) == 0 {
		return nil, nil
	}
	rows, err := bobgen.Syncs.Query(
		bobgen.SelectWhere.Syncs.AccountID.In(accountIDs...),
	).All(ctx, r.exec)
	if err != nil {
		return nil, err
	}
	return convertSyncs(rows), nil
}

// ListByType returns all sync records of the given type.
func (r *Reader) ListByType(ctx context.Context, syncType SyncType) ([]*Sync, error) {
	rows, err := bobgen.Syncs.Query(
		bobgen.SelectWhere.Syncs.SyncType.EQ(int16(syncType)),
	).All(ctx, r.exec)
	if err != nil {
		return nil, err
	}
	return convertSyncs(rows), nil
}

func convertSyncs(rows bobgen.SyncSlice) []*Sync {
	out := make([]*Sync, len(rows))
	for i, row := range rows {
		out[i] = bobSyncToSync(row)
	}
	return out
}
