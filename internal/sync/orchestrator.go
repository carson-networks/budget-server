package sync

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/carson-networks/budget-server/internal/operator/actions"
	"github.com/carson-networks/budget-server/internal/storage"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	"github.com/gofrs/uuid/v5"
)

var ErrSyncInProgress = errors.New("sync already in progress")

type IOrchestrator interface {
	Sync(ctx context.Context, accountIDs []uuid.UUID) error
	SyncProvider(ctx context.Context, syncType syncstore.SyncType) error
}

type IStorage interface {
	Read() *storage.Reader
	Write(ctx context.Context) (*storage.Writer, error)
}

type Orchestrator struct {
	registry *Registry
	storage  IStorage
	mu       sync.Mutex
	inFlight map[syncstore.SyncType]struct{}
}

func NewOrchestrator(registry *Registry, storage IStorage) *Orchestrator {
	return &Orchestrator{
		registry: registry,
		storage:  storage,
		inFlight: make(map[syncstore.SyncType]struct{}),
	}
}

func (o *Orchestrator) tryLockProviders(types []syncstore.SyncType) (func(), bool) {
	if len(types) == 0 {
		return func() {}, true
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	for _, t := range types {
		if _, busy := o.inFlight[t]; busy {
			return nil, false
		}
	}

	locked := make([]syncstore.SyncType, 0, len(types))
	for _, t := range types {
		if _, already := o.inFlight[t]; !already {
			o.inFlight[t] = struct{}{}
			locked = append(locked, t)
		}
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			o.mu.Lock()
			for _, t := range locked {
				delete(o.inFlight, t)
			}
			o.mu.Unlock()
		})
	}, true
}

func (o *Orchestrator) SyncProvider(ctx context.Context, syncType syncstore.SyncType) error {
	unlock, ok := o.tryLockProviders([]syncstore.SyncType{syncType})
	if !ok {
		return ErrSyncInProgress
	}
	defer unlock()

	reader := o.storage.Read()
	syncs, err := reader.Sync.ListByType(ctx, syncType)
	if err != nil {
		return fmt.Errorf("reading sync records for type %d: %w", syncType, err)
	}
	if len(syncs) == 0 {
		return nil
	}

	provider, ok := o.registry.Get(syncType)
	if !ok || provider == nil {
		return nil
	}

	ids := make([]uuid.UUID, len(syncs))
	for i, s := range syncs {
		ids[i] = s.AccountID
	}

	syncResult, providerErr := provider.Sync(ctx, reader, ids)
	if err := o.commitResult(ctx, syncType, syncResult); err != nil {
		return err
	}
	if providerErr != nil {
		return fmt.Errorf("provider sync (type %d): %w", syncType, providerErr)
	}
	return nil
}

func (o *Orchestrator) Sync(ctx context.Context, accountIDs []uuid.UUID) error {
	reader := o.storage.Read()

	var syncs []*syncstore.Sync
	var err error
	if len(accountIDs) == 0 {
		syncs, err = reader.Sync.ListAll(ctx)
	} else {
		syncs, err = reader.Sync.ListByAccountIDs(ctx, accountIDs)
	}
	if err != nil {
		return fmt.Errorf("reading sync records: %w", err)
	}
	if len(syncs) == 0 {
		return nil
	}

	byType := make(map[syncstore.SyncType][]uuid.UUID)
	for _, s := range syncs {
		byType[s.SyncType] = append(byType[s.SyncType], s.AccountID)
	}

	types := make([]syncstore.SyncType, 0, len(byType))
	for syncType := range byType {
		types = append(types, syncType)
	}
	sort.Slice(types, func(i, j int) bool {
		return types[i] < types[j]
	})

	unlock, ok := o.tryLockProviders(types)
	if !ok {
		return ErrSyncInProgress
	}
	defer unlock()

	var errs []error
	for _, syncType := range types {
		provider, ok := o.registry.Get(syncType)
		if !ok {
			return fmt.Errorf("no provider registered for sync type %d", syncType)
		}
		if provider == nil {
			continue
		}

		syncResult, providerErr := provider.Sync(ctx, reader, byType[syncType])
		if err := o.commitResult(ctx, syncType, syncResult); err != nil {
			return err
		}
		if providerErr != nil {
			errs = append(errs, fmt.Errorf("provider sync (type %d): %w", syncType, providerErr))
		}
	}

	return errors.Join(errs...)
}

func (o *Orchestrator) commitResult(ctx context.Context, syncType syncstore.SyncType, syncResult *SyncResult) error {
	if syncResult == nil || (len(syncResult.ByAccount) == 0 && len(syncResult.OnSuccess) == 0) {
		return nil
	}
	for _, accountID := range sortedAccountIDs(syncResult.ByAccount) {
		if err := o.executeActions(ctx, syncResult.ByAccount[accountID]); err != nil {
			return fmt.Errorf("applying sync for account %s: %w", accountID, err)
		}
	}
	if len(syncResult.OnSuccess) > 0 {
		if err := o.executeActions(ctx, syncResult.OnSuccess); err != nil {
			return fmt.Errorf("post-sync actions (type %d): %w", syncType, err)
		}
	}
	return nil
}

func (o *Orchestrator) executeActions(ctx context.Context, actions []actions.IAction) error {
	writer, err := o.storage.Write(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}

	for _, action := range actions {
		if err := action.Perform(ctx, writer); err != nil {
			_ = writer.Rollback()
			return err
		}
	}

	return writer.Commit()
}

func sortedAccountIDs(byAccount map[uuid.UUID][]actions.IAction) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(byAccount))
	for id := range byAccount {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		return ids[i].String() < ids[j].String()
	})
	return ids
}
