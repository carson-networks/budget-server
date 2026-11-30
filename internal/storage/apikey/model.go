package apikey

import (
	"time"

	"github.com/gofrs/uuid/v5"
)

type APIKey struct {
	ID         uuid.UUID
	Name       string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	RevokedAt  *time.Time
}

type APIKeyCreate struct {
	Name    string
	KeyHash []byte
}
