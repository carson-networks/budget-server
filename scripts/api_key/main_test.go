package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/auth"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

type memoryKeyManager struct {
	keys   []*apikeystore.APIKey
	hashes map[uuid.UUID][]byte
	now    time.Time
}

func newMemoryKeyManager(now time.Time) *memoryKeyManager {
	return &memoryKeyManager{
		hashes: make(map[uuid.UUID][]byte),
		now:    now,
	}
}

func (m *memoryKeyManager) Create(_ context.Context, create *apikeystore.APIKeyCreate) (*apikeystore.APIKey, error) {
	id := uuid.Must(uuid.NewV4())
	k := &apikeystore.APIKey{
		ID:        id,
		Name:      create.Name,
		CreatedAt: m.now,
	}
	m.keys = append(m.keys, k)
	m.hashes[id] = append([]byte(nil), create.KeyHash...)
	return k, nil
}

func (m *memoryKeyManager) List(_ context.Context) ([]*apikeystore.APIKey, error) {
	return m.keys, nil
}

func (m *memoryKeyManager) FindByID(_ context.Context, id uuid.UUID) (*apikeystore.APIKey, error) {
	for _, k := range m.keys {
		if k.ID == id {
			return k, nil
		}
	}
	return nil, nil
}

func (m *memoryKeyManager) Revoke(_ context.Context, id uuid.UUID, revokedAt time.Time) error {
	for _, k := range m.keys {
		if k.ID == id && k.RevokedAt == nil {
			t := revokedAt
			k.RevokedAt = &t
		}
	}
	return nil
}

func TestKeyLifecycle(t *testing.T) {
	createdAt := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	revokedAt := createdAt.Add(2 * time.Hour)
	mgr := newMemoryKeyManager(createdAt)
	ctx := context.Background()

	var stdout, stderr bytes.Buffer
	err := run(ctx, []string{"create", "Carson's iPhone"}, mgr, &stdout, &stderr, func() time.Time { return createdAt })
	require.NoError(t, err)

	token := strings.TrimSpace(stdout.String())
	raw, err := base64.RawURLEncoding.DecodeString(token)
	require.NoError(t, err)
	assert.Len(t, raw, 32)
	require.Len(t, mgr.keys, 1)
	createdKey := mgr.keys[0]
	assert.Equal(t, "Carson's iPhone", createdKey.Name)
	assert.Equal(t, auth.HashKey(token), mgr.hashes[createdKey.ID])
	assert.NotContains(t, stderr.String(), token)

	stdout.Reset()
	stderr.Reset()
	err = run(ctx, []string{"list"}, mgr, &stdout, &stderr, func() time.Time { return createdAt })
	require.NoError(t, err)
	listOut := stdout.String()
	assert.Contains(t, listOut, createdKey.ID.String())
	assert.Contains(t, listOut, "Carson's iPhone")
	assert.Contains(t, listOut, "2026-11-29T18:00:00Z")
	assert.NotContains(t, listOut, token)

	stdout.Reset()
	stderr.Reset()
	err = run(ctx, []string{"revoke", createdKey.ID.String()}, mgr, &stdout, &stderr, func() time.Time { return revokedAt })
	require.NoError(t, err)
	require.NotNil(t, createdKey.RevokedAt)
	assert.Equal(t, revokedAt, *createdKey.RevokedAt)

	stdout.Reset()
	stderr.Reset()
	err = run(ctx, []string{"list"}, mgr, &stdout, &stderr, func() time.Time { return revokedAt })
	require.NoError(t, err)
	assert.Contains(t, stdout.String(), "2026-11-29T20:00:00Z")

	// Revoking an already-revoked key returns an error.
	stdout.Reset()
	stderr.Reset()
	err = run(ctx, []string{"revoke", createdKey.ID.String()}, mgr, &stdout, &stderr, func() time.Time { return revokedAt })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already revoked")
}

func TestRun_ValidationErrors(t *testing.T) {
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	mgr := newMemoryKeyManager(now)
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "no args", args: nil},
		{name: "unknown command", args: []string{"delete"}},
		{name: "create missing name", args: []string{"create"}},
		{name: "create empty name", args: []string{"create", "   "}},
		{name: "revoke missing id", args: []string{"revoke"}},
		{name: "revoke invalid uuid", args: []string{"revoke", "not-a-uuid"}},
		{name: "revoke unknown uuid", args: []string{"revoke", uuid.Must(uuid.NewV4()).String()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := run(ctx, tc.args, mgr, &stdout, &stderr, func() time.Time { return now })
			require.Error(t, err)
		})
	}
}
