package v1APIKey

import (
	"context"
	"errors"
	"time"

	"github.com/gofrs/uuid/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/carson-networks/budget-server/internal/auth"
	apikey "github.com/carson-networks/budget-server/internal/connecthandlers/gen/apikey/v1"
	"github.com/carson-networks/budget-server/internal/connecthandlers/v1"
	"github.com/carson-networks/budget-server/internal/storage"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

var (
	ErrNotFound       = errors.New("API key not found")
	ErrAlreadyRevoked = errors.New("API key is already revoked")
)

// Store is the persistence surface used by APIKeyService.
type Store interface {
	List(ctx context.Context) ([]*apikeystore.APIKey, error)
	Create(ctx context.Context, create *apikeystore.APIKeyCreate) (*apikeystore.APIKey, error)
	Revoke(ctx context.Context, id uuid.UUID, revokedAt time.Time) error
}

// Service implements apikey.v1.APIKeyService.
type Service struct {
	connecthandlers.Deps
	Store       Store
	Now         func() time.Time
	GenerateKey func() (string, []byte, error)
	apikey.UnimplementedAPIKeyServiceHandler
}

func (s *Service) store() Store {
	if s.Store != nil {
		return s.Store
	}
	return &storageStore{storage: s.Storage}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) generateKey() (string, []byte, error) {
	if s.GenerateKey != nil {
		return s.GenerateKey()
	}
	return auth.GenerateKey()
}

type storageStore struct {
	storage *storage.Storage
}

func (s *storageStore) List(ctx context.Context) ([]*apikeystore.APIKey, error) {
	return s.storage.Read().APIKeys.List(ctx)
}

func (s *storageStore) Create(ctx context.Context, create *apikeystore.APIKeyCreate) (*apikeystore.APIKey, error) {
	w, err := s.storage.Write(ctx)
	if err != nil {
		return nil, err
	}
	created, err := w.APIKeys.Create(ctx, create)
	if err != nil {
		_ = w.Rollback()
		return nil, err
	}
	if err := w.Commit(); err != nil {
		return nil, err
	}
	return created, nil
}

func (s *storageStore) Revoke(ctx context.Context, id uuid.UUID, revokedAt time.Time) error {
	w, err := s.storage.Write(ctx)
	if err != nil {
		return err
	}
	existing, err := w.APIKeys.FindByID(ctx, id)
	if err != nil {
		_ = w.Rollback()
		return err
	}
	if existing == nil {
		_ = w.Rollback()
		return ErrNotFound
	}
	if existing.RevokedAt != nil {
		_ = w.Rollback()
		return ErrAlreadyRevoked
	}
	if err := w.APIKeys.Revoke(ctx, id, revokedAt); err != nil {
		_ = w.Rollback()
		return err
	}
	return w.Commit()
}

func toProtoAPIKey(k *apikeystore.APIKey) *apikey.APIKey {
	out := &apikey.APIKey{
		Id:        k.ID.String(),
		Name:      k.Name,
		CreatedAt: timestamppb.New(k.CreatedAt),
	}
	if k.LastUsedAt != nil {
		out.LastUsedAt = timestamppb.New(*k.LastUsedAt)
	}
	if k.RevokedAt != nil {
		out.RevokedAt = timestamppb.New(*k.RevokedAt)
	}
	return out
}
