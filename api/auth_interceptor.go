package api

import (
	"context"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/sirupsen/logrus"

	"github.com/carson-networks/budget-server/internal/auth"
)

const lastUsedMinInterval = time.Minute

// NewAuthInterceptor returns a Connect server interceptor that authenticates
// requests using an Authorization: Bearer <key> header.
func NewAuthInterceptor(store auth.Store, logger *logrus.Logger, now func() time.Time) connect.ServerInterceptor {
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

			key, err := store.FindByHash(ctx, auth.HashKey(token))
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

			ctx = auth.WithKeyInfo(ctx, auth.KeyInfo{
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
