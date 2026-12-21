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

func TestOrchestrator_Sync_NoOpCases(t *testing.T) {
	t.Parallel()
	fkAccID := uuid.Must(uuid.NewV4())
	unregisteredType := syncstore.SyncType(98)

	cases := []struct {
		name  string
		setup func(mockSync *syncstore.MockISyncReader)
		run   func(ctx context.Context, o *budgetsync.Orchestrator) error
	}{
		{
			name: "Sync FinanceKit only",
			setup: func(mockSync *syncstore.MockISyncReader) {
				mockSync.EXPECT().ListByAccountIDs(mock.Anything, []uuid.UUID{fkAccID}).Return([]*syncstore.Sync{
					{AccountID: fkAccID, SyncType: syncstore.SyncType_FinanceKit},
				}, nil).Once()
			},
			run: func(ctx context.Context, o *budgetsync.Orchestrator) error {
				return o.Sync(ctx, []uuid.UUID{fkAccID})
			},
		},
		{
			name: "SyncProvider no accounts",
			setup: func(mockSync *syncstore.MockISyncReader) {
				mockSync.EXPECT().ListByType(mock.Anything, syncstore.SyncType_Plaid).Return(nil, nil).Once()
			},
			run: func(ctx context.Context, o *budgetsync.Orchestrator) error {
				return o.SyncProvider(ctx, syncstore.SyncType_Plaid)
			},
		},
		{
			name: "SyncProvider unregistered type",
			setup: func(mockSync *syncstore.MockISyncReader) {
				mockSync.EXPECT().ListByType(mock.Anything, unregisteredType).Return([]*syncstore.Sync{
					{AccountID: uuid.Must(uuid.NewV4()), SyncType: unregisteredType},
				}, nil).Once()
			},
			run: func(ctx context.Context, o *budgetsync.Orchestrator) error {
				return o.SyncProvider(ctx, unregisteredType)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mockSync := syncstore.NewMockISyncReader(t)
			tc.setup(mockSync)

			store := &fakeSyncStorage{reader: &storage.Reader{Sync: mockSync}}
			plaidStub := &stubSyncProvider{syncType: syncstore.SyncType_Plaid}
			registry := budgetsync.NewRegistry()
			registry.Register(plaidStub)
			registry.Register(providers.NewFinanceKitProvider())

			orchestrator := budgetsync.NewOrchestrator(registry, store)
			require.NoError(t, tc.run(t.Context(), orchestrator))
			assert.Empty(t, plaidStub.calls())
			assert.Equal(t, int32(0), store.writeCalls.Load())
		})
	}
}

func TestOrchestrator_Sync_ConcurrentReturnsErrSyncInProgress(t *testing.T) {
	t.Parallel()
	plaidAccID := uuid.Must(uuid.NewV4())
	fkAccID := uuid.Must(uuid.NewV4())

	syncAll := func(ctx context.Context, o *budgetsync.Orchestrator) error {
		return o.Sync(ctx, nil)
	}
	syncPlaid := func(ctx context.Context, o *budgetsync.Orchestrator) error {
		return o.SyncProvider(ctx, syncstore.SyncType_Plaid)
	}

	cases := []struct {
		name            string
		first           func(ctx context.Context, o *budgetsync.Orchestrator) error
		second          func(ctx context.Context, o *budgetsync.Orchestrator) error
		setup           func(mockSync *syncstore.MockISyncReader)
		checkWhileHeld  func(t *testing.T, o *budgetsync.Orchestrator, store *fakeSyncStorage)
		expectedReadsAt int32
	}{
		{
			name:   "Sync blocks Sync",
			first:  syncAll,
			second: syncAll,
			setup: func(mockSync *syncstore.MockISyncReader) {
				mockSync.EXPECT().ListAll(mock.Anything).Return([]*syncstore.Sync{
					{AccountID: plaidAccID, SyncType: syncstore.SyncType_Plaid},
				}, nil).Times(3)
			},
			expectedReadsAt: 3,
		},
		{
			name:   "Sync blocks SyncProvider",
			first:  syncAll,
			second: syncPlaid,
			setup: func(mockSync *syncstore.MockISyncReader) {
				mockSync.EXPECT().ListAll(mock.Anything).Return([]*syncstore.Sync{
					{AccountID: plaidAccID, SyncType: syncstore.SyncType_Plaid},
				}, nil).Once()
				mockSync.EXPECT().ListByType(mock.Anything, syncstore.SyncType_Plaid).Return([]*syncstore.Sync{
					{AccountID: plaidAccID, SyncType: syncstore.SyncType_Plaid},
				}, nil).Once()
			},
		},
		{
			name:   "SyncProvider blocks same SyncProvider",
			first:  syncPlaid,
			second: syncPlaid,
			setup: func(mockSync *syncstore.MockISyncReader) {
				mockSync.EXPECT().ListByType(mock.Anything, syncstore.SyncType_Plaid).Return([]*syncstore.Sync{
					{AccountID: plaidAccID, SyncType: syncstore.SyncType_Plaid},
				}, nil).Times(2)
			},
			checkWhileHeld: func(t *testing.T, _ *budgetsync.Orchestrator, store *fakeSyncStorage) {
				assert.Equal(t, int32(1), store.readCalls.Load())
			},
		},
		{
			name:   "SyncProvider blocks Sync and leaves FinanceKit untouched",
			first:  syncPlaid,
			second: syncAll,
			setup: func(mockSync *syncstore.MockISyncReader) {
				mockSync.EXPECT().ListByType(mock.Anything, syncstore.SyncType_Plaid).Return([]*syncstore.Sync{
					{AccountID: plaidAccID, SyncType: syncstore.SyncType_Plaid},
				}, nil).Once()
				mockSync.EXPECT().ListByType(mock.Anything, syncstore.SyncType_FinanceKit).Return([]*syncstore.Sync{
					{AccountID: fkAccID, SyncType: syncstore.SyncType_FinanceKit},
				}, nil).Once()
				mockSync.EXPECT().ListAll(mock.Anything).Return([]*syncstore.Sync{
					{AccountID: plaidAccID, SyncType: syncstore.SyncType_Plaid},
					{AccountID: fkAccID, SyncType: syncstore.SyncType_FinanceKit},
				}, nil).Times(2)
			},
			checkWhileHeld: func(t *testing.T, o *budgetsync.Orchestrator, store *fakeSyncStorage) {
				require.NoError(t, o.SyncProvider(t.Context(), syncstore.SyncType_FinanceKit))
				assert.Equal(t, int32(0), store.writeCalls.Load())
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mockSync := syncstore.NewMockISyncReader(t)
			tc.setup(mockSync)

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
			registry.Register(providers.NewFinanceKitProvider())

			orchestrator := budgetsync.NewOrchestrator(registry, store)

			firstErrCh := make(chan error, 1)
			var wg sync.WaitGroup
			wg.Go(func() {
				firstErrCh <- tc.first(t.Context(), orchestrator)
			})

			<-started

			err := tc.second(t.Context(), orchestrator)
			require.ErrorIs(t, err, budgetsync.ErrSyncInProgress)
			assert.Len(t, plaidStub.calls(), 1)
			if tc.checkWhileHeld != nil {
				tc.checkWhileHeld(t, orchestrator, store)
			}

			close(release)
			wg.Wait()
			require.NoError(t, <-firstErrCh)

			require.NoError(t, tc.second(t.Context(), orchestrator))
			assert.Len(t, plaidStub.calls(), 2)
			if tc.expectedReadsAt > 0 {
				assert.Equal(t, tc.expectedReadsAt, store.readCalls.Load())
			}
		})
	}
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

func TestOrchestrator_SyncProvider_ConcurrentDifferentProvidersSucceed(t *testing.T) {
	t.Parallel()
	plaidAccID := uuid.Must(uuid.NewV4())
	otherType := syncstore.SyncType(99)
	otherAccID := uuid.Must(uuid.NewV4())

	mockSync := syncstore.NewMockISyncReader(t)
	mockSync.EXPECT().ListByType(mock.Anything, syncstore.SyncType_Plaid).Return([]*syncstore.Sync{
		{AccountID: plaidAccID, SyncType: syncstore.SyncType_Plaid},
	}, nil).Once()
	mockSync.EXPECT().ListByType(mock.Anything, otherType).Return([]*syncstore.Sync{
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
		plaidErrCh <- orchestrator.SyncProvider(t.Context(), syncstore.SyncType_Plaid)
	})
	wg.Go(func() {
		otherErrCh <- orchestrator.SyncProvider(t.Context(), otherType)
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

