package v1APIKey

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/auth"
	apikey "github.com/carson-networks/budget-server/internal/connecthandlers/gen/apikey/v1"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

type fakeStore struct {
	keys        []*apikeystore.APIKey
	hashes      map[uuid.UUID][]byte
	listErr     error
	createErr   error
	revokeErr   error
	now         time.Time
	lastRevoked time.Time
}

func newFakeStore(now time.Time) *fakeStore {
	return &fakeStore{
		hashes: make(map[uuid.UUID][]byte),
		now:    now,
	}
}

func (f *fakeStore) List(_ context.Context) ([]*apikeystore.APIKey, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.keys, nil
}

func (f *fakeStore) Create(_ context.Context, create *apikeystore.APIKeyCreate) (*apikeystore.APIKey, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	key := &apikeystore.APIKey{
		ID:        uuid.Must(uuid.NewV4()),
		Name:      create.Name,
		CreatedAt: f.now,
	}
	f.keys = append(f.keys, key)
	f.hashes[key.ID] = append([]byte(nil), create.KeyHash...)
	return key, nil
}

func (f *fakeStore) Revoke(_ context.Context, id uuid.UUID, revokedAt time.Time) error {
	if f.revokeErr != nil {
		return f.revokeErr
	}
	for _, k := range f.keys {
		if k.ID == id {
			if k.RevokedAt != nil {
				return ErrAlreadyRevoked
			}
			ts := revokedAt
			k.RevokedAt = &ts
			f.lastRevoked = revokedAt
			return nil
		}
	}
	return ErrNotFound
}

func TestService_CreateAPIKey_Success(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	store := newFakeStore(now)
	svc := &Service{
		Store: store,
		Now:   func() time.Time { return now },
	}

	res, err := svc.CreateAPIKey(context.Background(), &apikey.CreateAPIKeyRequest{
		Name: "  Test iPhone  ",
	})
	require.NoError(t, err)
	require.NotNil(t, res.GetApiKey())
	assert.Equal(t, "Test iPhone", res.GetApiKey().GetName())
	assert.Equal(t, now, res.GetApiKey().GetCreatedAt().AsTime())
	assert.Nil(t, res.GetApiKey().GetLastUsedAt())
	assert.Nil(t, res.GetApiKey().GetRevokedAt())
	assert.NotEmpty(t, res.GetToken())

	createdID, err := uuid.FromString(res.GetApiKey().GetId())
	require.NoError(t, err)
	assert.Equal(t, auth.HashKey(res.GetToken()), store.hashes[createdID])
}

func TestService_CreateAPIKey_ValidationErrors(t *testing.T) {
	svc := &Service{Store: newFakeStore(time.Now())}

	for _, tc := range []struct {
		name string
		req  *apikey.CreateAPIKeyRequest
	}{
		{name: "empty name", req: &apikey.CreateAPIKeyRequest{Name: ""}},
		{name: "whitespace name", req: &apikey.CreateAPIKeyRequest{Name: "   \t\n "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.CreateAPIKey(context.Background(), tc.req)
			require.Error(t, err)
			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		})
	}
}

func TestService_CreateAPIKey_GenerateKeyError(t *testing.T) {
	svc := &Service{
		Store: newFakeStore(time.Now()),
		GenerateKey: func() (string, []byte, error) {
			return "", nil, errors.New("entropy failed")
		},
	}

	_, err := svc.CreateAPIKey(context.Background(), &apikey.CreateAPIKeyRequest{Name: "Test iPhone"})
	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestService_CreateAPIKey_StoreErrorDoesNotLeakKeyMaterial(t *testing.T) {
	token, hash, err := auth.GenerateKey()
	require.NoError(t, err)

	store := newFakeStore(time.Now())
	store.createErr = errors.New("db error with key " + token + " " + hex.EncodeToString(hash))
	svc := &Service{
		Store: store,
		GenerateKey: func() (string, []byte, error) {
			return token, hash, nil
		},
	}

	_, err = svc.CreateAPIKey(context.Background(), &apikey.CreateAPIKeyRequest{Name: "Test iPhone"})
	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	assert.NotContains(t, err.Error(), token)
	assert.NotContains(t, err.Error(), hex.EncodeToString(hash))
	assert.NotContains(t, err.Error(), base64.RawURLEncoding.EncodeToString(hash))
}

func TestService_ListAPIKeys_Success(t *testing.T) {
	created := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	lastUsed := created.Add(2 * time.Hour)
	revoked := created.Add(4 * time.Hour)

	id1 := uuid.Must(uuid.NewV4())
	id2 := uuid.Must(uuid.NewV4())
	store := newFakeStore(created)
	store.keys = []*apikeystore.APIKey{
		{ID: id1, Name: "Active Phone", CreatedAt: created, LastUsedAt: &lastUsed},
		{ID: id2, Name: "Old Phone", CreatedAt: created, RevokedAt: &revoked},
	}
	svc := &Service{Store: store}

	res, err := svc.ListAPIKeys(context.Background(), &apikey.ListAPIKeysRequest{})
	require.NoError(t, err)
	require.Len(t, res.GetApiKeys(), 2)

	assert.Equal(t, id1.String(), res.GetApiKeys()[0].GetId())
	assert.Equal(t, "Active Phone", res.GetApiKeys()[0].GetName())
	assert.Equal(t, created, res.GetApiKeys()[0].GetCreatedAt().AsTime())
	require.NotNil(t, res.GetApiKeys()[0].GetLastUsedAt())
	assert.Equal(t, lastUsed, res.GetApiKeys()[0].GetLastUsedAt().AsTime())
	assert.Nil(t, res.GetApiKeys()[0].GetRevokedAt())

	assert.Equal(t, id2.String(), res.GetApiKeys()[1].GetId())
	assert.Equal(t, "Old Phone", res.GetApiKeys()[1].GetName())
	assert.Nil(t, res.GetApiKeys()[1].GetLastUsedAt())
	require.NotNil(t, res.GetApiKeys()[1].GetRevokedAt())
	assert.Equal(t, revoked, res.GetApiKeys()[1].GetRevokedAt().AsTime())
}

func TestService_ListAPIKeys_StoreError(t *testing.T) {
	store := newFakeStore(time.Now())
	store.listErr = errors.New("db down")
	svc := &Service{Store: store}

	_, err := svc.ListAPIKeys(context.Background(), &apikey.ListAPIKeysRequest{})
	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestService_RevokeAPIKey_Success(t *testing.T) {
	created := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	revokeAt := created.Add(time.Hour)
	id := uuid.Must(uuid.NewV4())

	store := newFakeStore(created)
	store.keys = []*apikeystore.APIKey{{ID: id, Name: "Test Phone", CreatedAt: created}}
	svc := &Service{
		Store: store,
		Now:   func() time.Time { return revokeAt },
	}

	_, err := svc.RevokeAPIKey(context.Background(), &apikey.RevokeAPIKeyRequest{Id: id.String()})
	require.NoError(t, err)
	assert.Equal(t, revokeAt, store.lastRevoked)
	require.NotNil(t, store.keys[0].RevokedAt)
	assert.Equal(t, revokeAt, *store.keys[0].RevokedAt)
}

func TestService_RevokeAPIKey_ValidationErrors(t *testing.T) {
	svc := &Service{Store: newFakeStore(time.Now())}

	for _, tc := range []struct {
		name string
		id   string
	}{
		{name: "empty id", id: ""},
		{name: "invalid uuid", id: "not-a-uuid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.RevokeAPIKey(context.Background(), &apikey.RevokeAPIKeyRequest{Id: tc.id})
			require.Error(t, err)
			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		})
	}
}

func TestService_RevokeAPIKey_NotFound(t *testing.T) {
	svc := &Service{Store: newFakeStore(time.Now())}
	_, err := svc.RevokeAPIKey(context.Background(), &apikey.RevokeAPIKeyRequest{
		Id: uuid.Must(uuid.NewV4()).String(),
	})
	require.Error(t, err)
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
}

func TestService_RevokeAPIKey_AlreadyRevoked(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	id := uuid.Must(uuid.NewV4())
	store := newFakeStore(now)
	store.keys = []*apikeystore.APIKey{{ID: id, Name: "Old Phone", CreatedAt: now, RevokedAt: &now}}
	svc := &Service{Store: store}

	_, err := svc.RevokeAPIKey(context.Background(), &apikey.RevokeAPIKeyRequest{Id: id.String()})
	require.Error(t, err)
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

func TestService_RevokeAPIKey_StoreError(t *testing.T) {
	store := newFakeStore(time.Now())
	store.revokeErr = errors.New("db down")
	svc := &Service{Store: store}

	_, err := svc.RevokeAPIKey(context.Background(), &apikey.RevokeAPIKeyRequest{
		Id: uuid.Must(uuid.NewV4()).String(),
	})
	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestService_RPC_RoundTrip(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	svc := &Service{
		Store: newFakeStore(now),
		Now:   func() time.Time { return now },
	}

	connectServer := connect.NewServer()
	apikey.RegisterAPIKeyServiceHandler(connectServer, svc)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, connectServer)
	server := httptest.NewServer(mux)
	defer server.Close()
	client := apikey.NewAPIKeyServiceClient(connect.NewClient(connecthttp.NewTransport(server.Client(), server.URL)))

	ctx := context.Background()
	createRes, err := client.CreateAPIKey(ctx, &apikey.CreateAPIKeyRequest{Name: "Test iPhone"})
	require.NoError(t, err)
	require.NotNil(t, createRes.GetApiKey())
	assert.Equal(t, "Test iPhone", createRes.GetApiKey().GetName())
	assert.NotEmpty(t, createRes.GetToken())

	listRes, err := client.ListAPIKeys(ctx, &apikey.ListAPIKeysRequest{})
	require.NoError(t, err)
	require.Len(t, listRes.GetApiKeys(), 1)
	assert.Equal(t, createRes.GetApiKey().GetId(), listRes.GetApiKeys()[0].GetId())
	assert.Nil(t, listRes.GetApiKeys()[0].GetRevokedAt())

	_, err = client.RevokeAPIKey(ctx, &apikey.RevokeAPIKeyRequest{Id: createRes.GetApiKey().GetId()})
	require.NoError(t, err)

	listRes, err = client.ListAPIKeys(ctx, &apikey.ListAPIKeysRequest{})
	require.NoError(t, err)
	require.Len(t, listRes.GetApiKeys(), 1)
	require.NotNil(t, listRes.GetApiKeys()[0].GetRevokedAt())
	assert.Equal(t, now, listRes.GetApiKeys()[0].GetRevokedAt().AsTime())
}
