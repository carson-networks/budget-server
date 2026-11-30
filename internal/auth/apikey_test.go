package auth

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
