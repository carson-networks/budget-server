package sync

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync/atomic"

	"github.com/carson-networks/budget-server/internal/operator/actions"
	"github.com/carson-networks/budget-server/internal/storage"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	"github.com/gofrs/uuid/v5"
)

var ErrSyncInProgress = errors.New("sync already in progress")

type IOrchestrator interface {
	Sync(ctx context.Context, accountIDs []uuid.UUID) error
}

type IStorage interface {
	Read() *storage.Reader
	Write(ctx context.Context) (*storage.Writer, error)
}

type Orchestrator struct {
	registry *Registry
	storage  IStorage
	running  atomic.Bool
}

func NewOrchestrator(registry *Registry, storage IStorage) *Orchestrator {
	return &Orchestrator{
		registry: registry,
		storage:  storage,
	}
}

func (o *Orchestrator) Sync(ctx context.Context, accountIDs []uuid.UUID) error {
	if !o.running.CompareAndSwap(false, true) {
		return ErrSyncInProgress
	}
	defer o.running.Store(false)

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

	var errs []error
	for syncType, ids := range byType {
		provider, ok := o.registry.Get(syncType)
		if !ok {
			return fmt.Errorf("no provider registered for sync type %d", syncType)
		}

		syncResult, providerErr := provider.Sync(ctx, reader, ids)
		if syncResult != nil && (len(syncResult.ByAccount) > 0 || len(syncResult.OnSuccess) > 0) {
			accountIDs := sortedAccountIDs(syncResult.ByAccount)
			for _, accountID := range accountIDs {
				if err := o.executeActions(ctx, syncResult.ByAccount[accountID]); err != nil {
					return fmt.Errorf("applying sync for account %s: %w", accountID, err)
				}
			}

			if len(syncResult.OnSuccess) > 0 {
				if err := o.executeActions(ctx, syncResult.OnSuccess); err != nil {
					return fmt.Errorf("post-sync actions (type %d): %w", syncType, err)
				}
			}
		}
		if providerErr != nil {
			errs = append(errs, fmt.Errorf("provider sync (type %d): %w", syncType, providerErr))
		}
	}

	return errors.Join(errs...)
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
