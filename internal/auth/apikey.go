package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"

	"github.com/gofrs/uuid/v5"
)

const keyByteLength = 32

type keyInfoContextKey struct{}

// KeyInfo identifies the authenticated API key on a request context.
type KeyInfo struct {
	ID   uuid.UUID
	Name string
}

// WithKeyInfo returns a context carrying info.
func WithKeyInfo(ctx context.Context, info KeyInfo) context.Context {
	return context.WithValue(ctx, keyInfoContextKey{}, info)
}

// KeyInfoFromContext returns the authenticated API key info from ctx, if present.
func KeyInfoFromContext(ctx context.Context) (KeyInfo, bool) {
	info, ok := ctx.Value(keyInfoContextKey{}).(KeyInfo)
	return info, ok
}

// GenerateKey generates 32 cryptographically random bytes encoded as unpadded base64url
// along with the SHA-256 hash of the encoded token.
func GenerateKey() (string, []byte, error) {
	raw := make([]byte, keyByteLength)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	return token, HashKey(token), nil
}

// HashKey returns the SHA-256 digest of a raw bearer token.
func HashKey(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
