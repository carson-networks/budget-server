package v1APIKey

import (
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

func TestBuildListAPIKeysResponse_Empty(t *testing.T) {
	res := buildListAPIKeysResponse(nil)
	require.NotNil(t, res)
	assert.Empty(t, res.GetApiKeys())
}

func TestBuildListAPIKeysResponse_MapsActiveUsedAndRevokedKeys(t *testing.T) {
	created := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	lastUsed := created.Add(2 * time.Hour)
	revoked := created.Add(4 * time.Hour)

	id1 := uuid.Must(uuid.NewV4())
	id2 := uuid.Must(uuid.NewV4())
	res := buildListAPIKeysResponse([]*apikeystore.APIKey{
		{ID: id1, Name: "Active Phone", CreatedAt: created, LastUsedAt: &lastUsed},
		{ID: id2, Name: "Old Phone", CreatedAt: created, RevokedAt: &revoked},
	})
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
