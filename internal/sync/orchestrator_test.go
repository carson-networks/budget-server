package sync_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/operator/actions"
	"github.com/carson-networks/budget-server/internal/storage"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	budgetsync "github.com/carson-networks/budget-server/internal/sync"
	"github.com/carson-networks/budget-server/internal/sync/providers"
)

type stubSyncProvider struct {
	syncType   syncstore.SyncType
	mu         sync.Mutex
	calledWith []uuid.UUID
	syncFn     func(ctx context.Context, reader *storage.Reader, accountIDs []uuid.UUID) (*budgetsync.SyncResult, error)
}

func (p *stubSyncProvider) Type() syncstore.SyncType {
	return p.syncType
}

func (p *stubSyncProvider) Sync(ctx context.Context, reader *storage.Reader, accountIDs []uuid.UUID) (*budgetsync.SyncResult, error) {
	p.mu.Lock()
	p.calledWith = append(p.calledWith, accountIDs...)
	fn := p.syncFn
	p.mu.Unlock()
	if fn != nil {
		return fn(ctx, reader, accountIDs)
	}
	return &budgetsync.SyncResult{}, nil
}

func (p *stubSyncProvider) calls() []uuid.UUID {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]uuid.UUID, len(p.calledWith))
	copy(out, p.calledWith)
	return out
}

type fakeTx struct {
	commits   atomic.Int32
	rollbacks atomic.Int32
}

func (t *fakeTx) Commit(_ context.Context) error {
	t.commits.Add(1)
	return nil
}

func (t *fakeTx) Rollback(_ context.Context) error {
	t.rollbacks.Add(1)
	return nil
}

type fakeSyncStorage struct {
	reader     *storage.Reader
	tx         *fakeTx
	readCalls  atomic.Int32
	writeCalls atomic.Int32
}

func (s *fakeSyncStorage) Read() *storage.Reader {
	s.readCalls.Add(1)
	return s.reader
}

func (s *fakeSyncStorage) Write(_ context.Context) (*storage.Writer, error) {
	s.writeCalls.Add(1)
	if s.tx != nil {
		return storage.NewWriterForTestWithTx(s.tx), nil
	}
	return storage.NewWriterForTest(), nil
}

func TestOrchestrator_SyncAll_PlaidAndFinanceKitSucceeds(t *testing.T) {
	t.Parallel()
	plaidAccID := uuid.Must(uuid.NewV4())
	fkAccID := uuid.Must(uuid.NewV4())

	mockSync := syncstore.NewMockISyncReader(t)
	mockSync.EXPECT().ListAll(mock.Anything).Return([]*syncstore.Sync{
		{AccountID: plaidAccID, SyncType: syncstore.SyncType_Plaid},
		{AccountID: fkAccID, SyncType: syncstore.SyncType_FinanceKit},
	}, nil)

	store := &fakeSyncStorage{reader: &storage.Reader{Sync: mockSync}}

	plaidStub := &stubSyncProvider{syncType: syncstore.SyncType_Plaid}
	registry := budgetsync.NewRegistry()
	registry.Register(plaidStub)
	registry.Register(providers.NewFinanceKitProvider())

	orchestrator := budgetsync.NewOrchestrator(registry, store)
	err := orchestrator.Sync(t.Context(), nil)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{plaidAccID}, plaidStub.calls())
	assert.Equal(t, int32(0), store.writeCalls.Load())
}

func TestOrchestrator_Sync_FinanceKitOnlyIsNoOp(t *testing.T) {
	t.Parallel()
	fkAccID := uuid.Must(uuid.NewV4())

	mockSync := syncstore.NewMockISyncReader(t)
	mockSync.EXPECT().ListByAccountIDs(mock.Anything, []uuid.UUID{fkAccID}).Return([]*syncstore.Sync{
		{AccountID: fkAccID, SyncType: syncstore.SyncType_FinanceKit},
	}, nil)

	store := &fakeSyncStorage{reader: &storage.Reader{Sync: mockSync}}

	plaidStub := &stubSyncProvider{syncType: syncstore.SyncType_Plaid}
	registry := budgetsync.NewRegistry()
	registry.Register(plaidStub)
	registry.Register(providers.NewFinanceKitProvider())

	orchestrator := budgetsync.NewOrchestrator(registry, store)
	err := orchestrator.Sync(t.Context(), []uuid.UUID{fkAccID})
	require.NoError(t, err)
	assert.Empty(t, plaidStub.calls())
	assert.Equal(t, int32(0), store.writeCalls.Load())
}

func TestOrchestrator_Sync_ConcurrentReturnsErrSyncInProgress(t *testing.T) {
	t.Parallel()
	plaidAccID := uuid.Must(uuid.NewV4())

	mockSync := syncstore.NewMockISyncReader(t)
	mockSync.EXPECT().ListAll(mock.Anything).Return([]*syncstore.Sync{
		{AccountID: plaidAccID, SyncType: syncstore.SyncType_Plaid},
	}, nil).Times(3)

	store := &fakeSyncStorage{reader: &storage.Reader{Sync: mockSync}}

	started := make(chan struct{})
	release := make(chan struct{})
	var blockOnce sync.Once
	plaidStub := &stubSyncProvider{
		syncType: syncstore.SyncType_Plaid,
		syncFn: func(_ context.Context, _ *storage.Reader, _ []uuid.UUID) (*budgetsync.SyncResult, error) {
			blockOnce.Do(func() {
				close(started)
				<-release
			})
			return &budgetsync.SyncResult{}, nil
		},
	}

	registry := budgetsync.NewRegistry()
	registry.Register(plaidStub)

	orchestrator := budgetsync.NewOrchestrator(registry, store)

	firstErrCh := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Go(func() {
		firstErrCh <- orchestrator.Sync(t.Context(), nil)
	})

	<-started

	err := orchestrator.Sync(t.Context(), nil)
	require.ErrorIs(t, err, budgetsync.ErrSyncInProgress)
	assert.Len(t, plaidStub.calls(), 1)

	close(release)
	wg.Wait()
	require.NoError(t, <-firstErrCh)

	err = orchestrator.Sync(t.Context(), nil)
	require.NoError(t, err)
	assert.Equal(t, int32(3), store.readCalls.Load())
	assert.Len(t, plaidStub.calls(), 2)
}

func TestOrchestrator_Sync_AppliesPartialResultBeforeReturningProviderError(t *testing.T) {
	t.Parallel()
	goodAccID := uuid.Must(uuid.NewV4())

	mockSync := syncstore.NewMockISyncReader(t)
	mockSync.EXPECT().ListAll(mock.Anything).Return([]*syncstore.Sync{
		{AccountID: goodAccID, SyncType: syncstore.SyncType_Plaid},
	}, nil)

	tx := &fakeTx{}
	store := &fakeSyncStorage{reader: &storage.Reader{Sync: mockSync}, tx: tx}

	accountAction := actions.NewMockIAction(t)
	accountAction.EXPECT().Perform(mock.Anything, mock.Anything).Return(nil).Once()
	cursorAction := actions.NewMockIAction(t)
	cursorAction.EXPECT().Perform(mock.Anything, mock.Anything).Return(nil).Once()
	providerErr := errors.New("one plaid item failed")

	plaidStub := &stubSyncProvider{
		syncType: syncstore.SyncType_Plaid,
		syncFn: func(_ context.Context, _ *storage.Reader, _ []uuid.UUID) (*budgetsync.SyncResult, error) {
			return &budgetsync.SyncResult{
				ByAccount: map[uuid.UUID][]actions.IAction{
					goodAccID: {accountAction},
				},
				OnSuccess: []actions.IAction{cursorAction},
			}, providerErr
		},
	}

	registry := budgetsync.NewRegistry()
	registry.Register(plaidStub)

	orchestrator := budgetsync.NewOrchestrator(registry, store)
	err := orchestrator.Sync(t.Context(), nil)
	require.ErrorIs(t, err, providerErr)
	assert.Equal(t, int32(2), tx.commits.Load())
	assert.Equal(t, int32(0), tx.rollbacks.Load())
}

func TestOrchestrator_Sync_ConcurrentDifferentProvidersSucceed(t *testing.T) {
	t.Parallel()
	plaidAccID := uuid.Must(uuid.NewV4())
	otherType := syncstore.SyncType(99)
	otherAccID := uuid.Must(uuid.NewV4())

	mockSync := syncstore.NewMockISyncReader(t)
	mockSync.EXPECT().ListByAccountIDs(mock.Anything, []uuid.UUID{plaidAccID}).Return([]*syncstore.Sync{
		{AccountID: plaidAccID, SyncType: syncstore.SyncType_Plaid},
	}, nil).Once()
	mockSync.EXPECT().ListByAccountIDs(mock.Anything, []uuid.UUID{otherAccID}).Return([]*syncstore.Sync{
		{AccountID: otherAccID, SyncType: otherType},
	}, nil).Once()

	store := &fakeSyncStorage{reader: &storage.Reader{Sync: mockSync}}

	plaidEntered := make(chan struct{})
	otherEntered := make(chan struct{})
	release := make(chan struct{})

	plaidStub := &stubSyncProvider{
		syncType: syncstore.SyncType_Plaid,
		syncFn: func(_ context.Context, _ *storage.Reader, _ []uuid.UUID) (*budgetsync.SyncResult, error) {
			close(plaidEntered)
			<-release
			return &budgetsync.SyncResult{}, nil
		},
	}
	otherStub := &stubSyncProvider{
		syncType: otherType,
		syncFn: func(_ context.Context, _ *storage.Reader, _ []uuid.UUID) (*budgetsync.SyncResult, error) {
			close(otherEntered)
			<-release
			return &budgetsync.SyncResult{}, nil
		},
	}

	registry := budgetsync.NewRegistry()
	registry.Register(plaidStub)
	registry.Register(otherStub)

	orchestrator := budgetsync.NewOrchestrator(registry, store)

	plaidErrCh := make(chan error, 1)
	otherErrCh := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Go(func() {
		plaidErrCh <- orchestrator.Sync(t.Context(), []uuid.UUID{plaidAccID})
	})
	wg.Go(func() {
		otherErrCh <- orchestrator.Sync(t.Context(), []uuid.UUID{otherAccID})
	})

	<-plaidEntered
	<-otherEntered
	close(release)
	wg.Wait()

	require.NoError(t, <-plaidErrCh)
	require.NoError(t, <-otherErrCh)
	assert.Equal(t, []uuid.UUID{plaidAccID}, plaidStub.calls())
	assert.Equal(t, []uuid.UUID{otherAccID}, otherStub.calls())
}

