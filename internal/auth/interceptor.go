package auth

import (
	"context"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/gofrs/uuid/v5"
	"github.com/sirupsen/logrus"

	"github.com/carson-networks/budget-server/internal/storage"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

const lastUsedMinInterval = time.Minute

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

// NewAuthInterceptor returns a Connect server interceptor that authenticates
// requests using an Authorization: Bearer <key> header.
func NewAuthInterceptor(store Store, logger *logrus.Logger, now func() time.Time) connect.ServerInterceptor {
	if now == nil {
		now = time.Now
	}
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			callInfo, ok := connect.CallInfoForServerContext(ctx)
			if !ok {
				return connect.NewError(connect.CodeUnauthenticated, "missing authorization")
			}

			token, ok := parseBearerToken(callInfo.RequestHeader().Get("Authorization"))
			if !ok {
				return connect.NewError(connect.CodeUnauthenticated, "invalid or missing bearer token")
			}

			key, err := store.FindByHash(ctx, HashKey(token))
			if err != nil {
				if logger != nil {
					logger.WithError(err).Error("auth.FindByHash")
				}
				return connect.NewError(connect.CodeInternal, "failed to verify API key")
			}
			if key == nil || key.RevokedAt != nil {
				return connect.NewError(connect.CodeUnauthenticated, "invalid or revoked API key")
			}

			currentTime := now().UTC()
			if key.LastUsedAt == nil || currentTime.Sub(*key.LastUsedAt) >= lastUsedMinInterval {
				if err := store.TouchLastUsed(ctx, key.ID, currentTime, lastUsedMinInterval); err != nil && logger != nil {
					logger.WithError(err).WithField("key_id", key.ID).Warn("auth.TouchLastUsed")
				}
			}

			ctx = WithKeyInfo(ctx, KeyInfo{
				ID:   key.ID,
				Name: key.Name,
			})
			return next(ctx, spec, stream)
		}
	}
}

func parseBearerToken(header string) (string, bool) {
	scheme, rest, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token := strings.TrimSpace(rest)
	if token == "" {
		return "", false
	}
	return token, true
}
