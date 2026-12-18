package settings

import (
	"time"

	"github.com/gofrs/uuid/v5"
)

// InstanceSetting is one namespace's settings document; Value is raw JSON that this package does not decode.
type InstanceSetting struct {
	Namespace string
	Value     []byte
	UpdatedAt time.Time
}

// UserSetting is one user's settings document for a namespace; Value is raw JSON that this package does not decode.
type UserSetting struct {
	UserID    uuid.UUID
	Namespace string
	Value     []byte
	UpdatedAt time.Time
}
