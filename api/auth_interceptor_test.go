package api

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

	"github.com/carson-networks/budget-server/internal/auth"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

type fakeAuthStore struct {
	keysByHash  map[string]*apikeystore.APIKey
	findErr     error
	touchErr    error
	touchCalls  int
	lastTouched time.Time
}

func (f *fakeAuthStore) FindByHash(_ context.Context, keyHash []byte) (*apikeystore.APIKey, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	return f.keysByHash[string(keyHash)], nil
}

func (f *fakeAuthStore) TouchLastUsed(_ context.Context, _ uuid.UUID, usedAt time.Time, _ time.Duration) error {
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

func TestAuthInterceptor_RejectsInvalidAuth(t *testing.T) {
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	activeToken, activeHash, err := auth.GenerateKey()
	require.NoError(t, err)
	revokedToken, revokedHash, err := auth.GenerateKey()
	require.NoError(t, err)
	unknownToken, _, err := auth.GenerateKey()
	require.NoError(t, err)

	revokedAt := now.Add(-time.Hour)
	for _, tc := range []struct {
		name   string
		header string
	}{
		{name: "missing header", header: ""},
		{name: "basic scheme", header: "Basic abc"},
		{name: "bearer without token", header: "Bearer"},
		{name: "bearer with blank token", header: "Bearer "},
		{name: "wrong scheme", header: "Token " + activeToken},
		{name: "unknown key", header: "Bearer " + unknownToken},
		{name: "revoked key", header: "Bearer " + revokedToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeAuthStore{
				keysByHash: map[string]*apikeystore.APIKey{
					string(activeHash): {
						ID:        uuid.Must(uuid.NewV4()),
						Name:      "Carson's iPhone",
						CreatedAt: now.Add(-24 * time.Hour),
					},
					string(revokedHash): {
						ID:        uuid.Must(uuid.NewV4()),
						Name:      "Old iPhone",
						CreatedAt: now.Add(-48 * time.Hour),
						RevokedAt: &revokedAt,
					},
				},
			}
			called := false
			err := callWithAuthHeader(t, NewAuthInterceptor(store, nil, func() time.Time { return now }), tc.header, func(context.Context) error {
				called = true
				return nil
			})
			require.Error(t, err)
			assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
			assert.False(t, called)
		})
	}
}

func TestAuthInterceptor_StoreErrorReturnsInternal(t *testing.T) {
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	activeToken, _, err := auth.GenerateKey()
	require.NoError(t, err)

	store := &fakeAuthStore{findErr: errors.New("db down")}
	err = callWithAuthHeader(t, NewAuthInterceptor(store, nil, func() time.Time { return now }), "Bearer "+activeToken, func(context.Context) error {
		return nil
	})
	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestAuthInterceptor_ValidKeyAndLastUsedThrottling(t *testing.T) {
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	activeToken, activeHash, err := auth.GenerateKey()
	require.NoError(t, err)
	activeID := uuid.Must(uuid.NewV4())

	recent := now.Add(-30 * time.Second)
	stale := now.Add(-time.Minute)

	for _, tc := range []struct {
		name            string
		header          string
		lastUsed        *time.Time
		wantTouchCalls  int
		wantLastTouched time.Time
	}{
		{
			name:            "never used touches last_used_at",
			header:          "Bearer " + activeToken,
			lastUsed:        nil,
			wantTouchCalls:  1,
			wantLastTouched: now,
		},
		{
			name:            "used 30s ago with lowercase bearer skips touch",
			header:          "bearer " + activeToken,
			lastUsed:        &recent,
			wantTouchCalls:  0,
			wantLastTouched: time.Time{},
		},
		{
			name:            "used 60s ago touches last_used_at",
			header:          "Bearer " + activeToken,
			lastUsed:        &stale,
			wantTouchCalls:  1,
			wantLastTouched: now,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeAuthStore{
				keysByHash: map[string]*apikeystore.APIKey{
					string(activeHash): {
						ID:         activeID,
						Name:       "Carson's iPhone",
						CreatedAt:  now.Add(-24 * time.Hour),
						LastUsedAt: tc.lastUsed,
					},
				},
			}
			var gotInfo auth.KeyInfo
			var gotOK bool
			err := callWithAuthHeader(t, NewAuthInterceptor(store, nil, func() time.Time { return now }), tc.header, func(ctx context.Context) error {
				gotInfo, gotOK = auth.KeyInfoFromContext(ctx)
				return nil
			})
			require.NoError(t, err)
			assert.True(t, gotOK)
			assert.Equal(t, activeID, gotInfo.ID)
			assert.Equal(t, "Carson's iPhone", gotInfo.Name)
			assert.Equal(t, tc.wantTouchCalls, store.touchCalls)
			assert.Equal(t, tc.wantLastTouched, store.lastTouched)
		})
	}
}

func TestAuthInterceptor_TouchErrorDoesNotFailRequest(t *testing.T) {
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	activeToken, activeHash, err := auth.GenerateKey()
	require.NoError(t, err)

	store := &fakeAuthStore{
		keysByHash: map[string]*apikeystore.APIKey{
			string(activeHash): {
				ID:        uuid.Must(uuid.NewV4()),
				Name:      "Carson's iPhone",
				CreatedAt: now.Add(-24 * time.Hour),
			},
		},
		touchErr: errors.New("write timeout"),
	}

	err = callWithAuthHeader(t, NewAuthInterceptor(store, nil, func() time.Time { return now }), "Bearer "+activeToken, func(context.Context) error {
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, store.touchCalls)
}

func TestAuthInterceptor_NeverLogsKeyMaterial(t *testing.T) {
	var logBuf bytes.Buffer
	logger := logrus.New()
	logger.SetOutput(&logBuf)
	logger.SetLevel(logrus.TraceLevel)

	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	activeToken, activeHash, err := auth.GenerateKey()
	require.NoError(t, err)
	revokedToken, revokedHash, err := auth.GenerateKey()
	require.NoError(t, err)
	unknownToken, unknownHash, err := auth.GenerateKey()
	require.NoError(t, err)

	revokedAt := now.Add(-time.Hour)
	store := &fakeAuthStore{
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
