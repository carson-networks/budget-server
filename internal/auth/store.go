package auth

import (
	"context"
	"time"

	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/storage"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

// Store is the minimal API key persistence surface needed by the auth interceptor.
type Store interface {
	FindByHash(ctx context.Context, keyHash []byte) (*apikeystore.APIKey, error)
	TouchLastUsed(ctx context.Context, id uuid.UUID, usedAt time.Time, minInterval time.Duration) error
}

// StorageStore adapts *storage.Storage to Store.
type StorageStore struct {
	storage *storage.Storage
}

func NewStorageStore(s *storage.Storage) *StorageStore {
	return &StorageStore{storage: s}
}

func (s *StorageStore) FindByHash(ctx context.Context, keyHash []byte) (*apikeystore.APIKey, error) {
	return s.storage.Read().APIKeys.FindByHash(ctx, keyHash)
}

func (s *StorageStore) TouchLastUsed(ctx context.Context, id uuid.UUID, usedAt time.Time, minInterval time.Duration) error {
	w, err := s.storage.Write(ctx)
	if err != nil {
		return err
	}
	if err := w.APIKeys.TouchLastUsed(ctx, id, usedAt, minInterval); err != nil {
		_ = w.Rollback()
		return err
	}
	return w.Commit()
}
