package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/gofrs/uuid/v5"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

type fakeStore struct {
	keysByHash  map[string]*apikeystore.APIKey
	findErr     error
	touchErr    error
	touchCalls  int
	lastTouched time.Time
}

func (f *fakeStore) FindByHash(_ context.Context, keyHash []byte) (*apikeystore.APIKey, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	return f.keysByHash[string(keyHash)], nil
}

func (f *fakeStore) TouchLastUsed(_ context.Context, _ uuid.UUID, usedAt time.Time, _ time.Duration) error {
	f.touchCalls++
	f.lastTouched = usedAt
	return f.touchErr
}

func callWithAuthHeader(t *testing.T, interceptor connect.ServerInterceptor, header string, handler func(ctx context.Context) error) error {
	t.Helper()
	srv := connect.NewServer(interceptor)
	srv.Register(connect.Method{
		Spec: connect.Spec{
			Procedure:  "/financekit.v1.FinanceKitService/GetStatus",
			StreamType: connect.StreamTypeUnary,
		},
		Handler: func(ctx context.Context, _ connect.Spec, _ connect.ServerStream) error {
			return handler(ctx)
		},
	})
	info := &connect.CallInfo{}
	if header != "" {
		info.RequestHeader().Set("Authorization", header)
	}
	return srv.Call(context.Background(), "/financekit.v1.FinanceKitService/GetStatus", info, nil)
}

func TestGenerateAndHashKey(t *testing.T) {
	token1, hash1, err := GenerateKey()
	require.NoError(t, err)
	token2, hash2, err := GenerateKey()
	require.NoError(t, err)

	raw1, err := base64.RawURLEncoding.DecodeString(token1)
	require.NoError(t, err)
	assert.Len(t, raw1, 32)
	assert.Len(t, hash1, 32)
	assert.Equal(t, HashKey(token1), hash1)
	assert.NotEqual(t, token1, token2)
	assert.NotEqual(t, hash1, hash2)
}

func TestAuthInterceptor_Outcomes(t *testing.T) {
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	activeToken, activeHash, err := GenerateKey()
	require.NoError(t, err)
	revokedToken, revokedHash, err := GenerateKey()
	require.NoError(t, err)
	unknownToken, _, err := GenerateKey()
	require.NoError(t, err)

	activeID := uuid.Must(uuid.NewV4())
	revokedID := uuid.Must(uuid.NewV4())
	revokedAt := now.Add(-time.Hour)

	makeStore := func(lastUsed *time.Time) *fakeStore {
		return &fakeStore{
			keysByHash: map[string]*apikeystore.APIKey{
				string(activeHash): {
					ID:         activeID,
					Name:       "Carson's iPhone",
					CreatedAt:  now.Add(-24 * time.Hour),
					LastUsedAt: lastUsed,
				},
				string(revokedHash): {
					ID:        revokedID,
					Name:      "Old iPhone",
					CreatedAt: now.Add(-48 * time.Hour),
					RevokedAt: &revokedAt,
				},
			},
		}
	}

	t.Run("missing header", func(t *testing.T) {
		store := makeStore(nil)
		called := false
		err := callWithAuthHeader(t, NewAuthInterceptor(store, nil, func() time.Time { return now }), "", func(context.Context) error {
			called = true
			return nil
		})
		require.Error(t, err)
		assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
		assert.False(t, called)
	})

	for _, header := range []string{"Basic abc", "Bearer", "Bearer ", "Token " + activeToken} {
		t.Run("malformed header "+header, func(t *testing.T) {
			store := makeStore(nil)
			err := callWithAuthHeader(t, NewAuthInterceptor(store, nil, func() time.Time { return now }), header, func(context.Context) error {
				return nil
			})
			require.Error(t, err)
			assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
		})
	}

	t.Run("unknown key", func(t *testing.T) {
		store := makeStore(nil)
		err := callWithAuthHeader(t, NewAuthInterceptor(store, nil, func() time.Time { return now }), "Bearer "+unknownToken, func(context.Context) error {
			return nil
		})
		require.Error(t, err)
		assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	})

	t.Run("revoked key", func(t *testing.T) {
		store := makeStore(nil)
		err := callWithAuthHeader(t, NewAuthInterceptor(store, nil, func() time.Time { return now }), "Bearer "+revokedToken, func(context.Context) error {
			return nil
		})
		require.Error(t, err)
		assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	})

	t.Run("store error returns internal", func(t *testing.T) {
		store := makeStore(nil)
		store.findErr = errors.New("db down")
		err := callWithAuthHeader(t, NewAuthInterceptor(store, nil, func() time.Time { return now }), "Bearer "+activeToken, func(context.Context) error {
			return nil
		})
		require.Error(t, err)
		assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	})

	t.Run("valid key never used touches last_used_at and sets context", func(t *testing.T) {
		store := makeStore(nil)
		var gotInfo KeyInfo
		var gotOK bool
		err := callWithAuthHeader(t, NewAuthInterceptor(store, nil, func() time.Time { return now }), "Bearer "+activeToken, func(ctx context.Context) error {
			gotInfo, gotOK = KeyInfoFromContext(ctx)
			return nil
		})
		require.NoError(t, err)
		assert.True(t, gotOK)
		assert.Equal(t, activeID, gotInfo.ID)
		assert.Equal(t, "Carson's iPhone", gotInfo.Name)
		assert.Equal(t, 1, store.touchCalls)
		assert.Equal(t, now, store.lastTouched)
	})

	t.Run("valid key used 30s ago does not touch last_used_at", func(t *testing.T) {
		recent := now.Add(-30 * time.Second)
		store := makeStore(&recent)
		err := callWithAuthHeader(t, NewAuthInterceptor(store, nil, func() time.Time { return now }), "bearer "+activeToken, func(context.Context) error {
			return nil
		})
		require.NoError(t, err)
		assert.Equal(t, 0, store.touchCalls)
	})

	t.Run("valid key used 60s ago touches last_used_at", func(t *testing.T) {
		stale := now.Add(-time.Minute)
		store := makeStore(&stale)
		err := callWithAuthHeader(t, NewAuthInterceptor(store, nil, func() time.Time { return now }), "Bearer "+activeToken, func(context.Context) error {
			return nil
		})
		require.NoError(t, err)
		assert.Equal(t, 1, store.touchCalls)
	})

	t.Run("touch error does not fail request", func(t *testing.T) {
		store := makeStore(nil)
		store.touchErr = errors.New("write timeout")
		err := callWithAuthHeader(t, NewAuthInterceptor(store, nil, func() time.Time { return now }), "Bearer "+activeToken, func(context.Context) error {
			return nil
		})
		require.NoError(t, err)
		assert.Equal(t, 1, store.touchCalls)
	})
}

func TestAuthInterceptor_NeverLogsKeyMaterial(t *testing.T) {
	var logBuf bytes.Buffer
	logger := logrus.New()
	logger.SetOutput(&logBuf)
	logger.SetLevel(logrus.TraceLevel)

	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	activeToken, activeHash, err := GenerateKey()
	require.NoError(t, err)
	revokedToken, revokedHash, err := GenerateKey()
	require.NoError(t, err)
	unknownToken, unknownHash, err := GenerateKey()
	require.NoError(t, err)

	revokedAt := now.Add(-time.Hour)
	store := &fakeStore{
		keysByHash: map[string]*apikeystore.APIKey{
			string(activeHash): {
				ID:        uuid.Must(uuid.NewV4()),
				Name:      "Active Phone",
				CreatedAt: now,
			},
			string(revokedHash): {
				ID:        uuid.Must(uuid.NewV4()),
				Name:      "Revoked Phone",
				CreatedAt: now,
				RevokedAt: &revokedAt,
			},
		},
		touchErr: errors.New("simulated touch failure"),
	}

	interceptor := NewAuthInterceptor(store, logger, func() time.Time { return now })
	_ = callWithAuthHeader(t, interceptor, "Bearer "+activeToken, func(context.Context) error { return nil })
	_ = callWithAuthHeader(t, interceptor, "Bearer "+revokedToken, func(context.Context) error { return nil })
	_ = callWithAuthHeader(t, interceptor, "Bearer "+unknownToken, func(context.Context) error { return nil })
	store.findErr = errors.New("simulated lookup failure")
	_ = callWithAuthHeader(t, interceptor, "Bearer "+activeToken, func(context.Context) error { return nil })

	logs := logBuf.String()
	for _, secret := range []string{
		activeToken,
		revokedToken,
		unknownToken,
		hex.EncodeToString(activeHash),
		hex.EncodeToString(revokedHash),
		hex.EncodeToString(unknownHash),
		base64.StdEncoding.EncodeToString(activeHash),
		base64.RawURLEncoding.EncodeToString(activeHash),
	} {
		assert.NotContains(t, logs, secret)
	}
}
