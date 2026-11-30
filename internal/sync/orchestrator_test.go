package sync_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/stephenafamo/scan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/storage"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	budgetsync "github.com/carson-networks/budget-server/internal/sync"
	"github.com/carson-networks/budget-server/internal/sync/providers"
)

type stubSyncProvider struct {
	syncType   syncstore.SyncType
	calledWith []uuid.UUID
}

func (p *stubSyncProvider) Type() syncstore.SyncType {
	return p.syncType
}

func (p *stubSyncProvider) Sync(_ context.Context, _ *storage.Reader, accountIDs []uuid.UUID) (*budgetsync.SyncResult, error) {
	p.calledWith = append(p.calledWith, accountIDs...)
	return &budgetsync.SyncResult{}, nil
}

type fakeSyncRows struct {
	rows []syncRow
	idx  int
}

type syncRow struct {
	accountID uuid.UUID
	syncType  int16
	createdAt time.Time
	updatedAt time.Time
}

func (r *fakeSyncRows) Close() error { return nil }
func (r *fakeSyncRows) Err() error   { return nil }
func (r *fakeSyncRows) Columns() ([]string, error) {
	return []string{"account_id", "sync_type", "created_at", "updated_at"}, nil
}
func (r *fakeSyncRows) Next() bool {
	if r.idx >= len(r.rows) {
		return false
	}
	r.idx++
	return true
}
func (r *fakeSyncRows) Scan(dest ...any) error {
	row := r.rows[r.idx-1]
	*(dest[0].(*uuid.UUID)) = row.accountID
	*(dest[1].(*int16)) = row.syncType
	*(dest[2].(*time.Time)) = row.createdAt
	*(dest[3].(*time.Time)) = row.updatedAt
	return nil
}

type fakeSyncExecutor struct {
	rows []syncRow
}

func (e *fakeSyncExecutor) QueryContext(_ context.Context, _ string, _ ...any) (scan.Rows, error) {
	return &fakeSyncRows{rows: e.rows}, nil
}

func (e *fakeSyncExecutor) ExecContext(_ context.Context, _ string, _ ...any) (sql.Result, error) {
	return nil, nil
}

type fakeSyncStorage struct {
	reader *storage.Reader
}

func (s *fakeSyncStorage) Read() *storage.Reader {
	return s.reader
}

func (s *fakeSyncStorage) Write(_ context.Context) (*storage.Writer, error) {
	return storage.NewWriterForTest(), nil
}

func TestOrchestrator_SyncAll_PlaidAndFinanceKitSucceeds(t *testing.T) {
	plaidAccID := uuid.Must(uuid.NewV4())
	fkAccID := uuid.Must(uuid.NewV4())
	now := time.Now().UTC()

	exec := &fakeSyncExecutor{
		rows: []syncRow{
			{accountID: plaidAccID, syncType: int16(syncstore.SyncType_Plaid), createdAt: now, updatedAt: now},
			{accountID: fkAccID, syncType: int16(syncstore.SyncType_FinanceKit), createdAt: now, updatedAt: now},
		},
	}
	store := &fakeSyncStorage{reader: storage.NewReader(exec)}

	plaidStub := &stubSyncProvider{syncType: syncstore.SyncType_Plaid}
	registry := budgetsync.NewRegistry()
	registry.Register(plaidStub)
	registry.Register(providers.NewFinanceKitProvider())

	orchestrator := budgetsync.NewOrchestrator(registry, store)
	err := orchestrator.Sync(context.Background(), nil)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{plaidAccID}, plaidStub.calledWith)
}
